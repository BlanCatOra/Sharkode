package peer

import (
	"encoding/json"
	"net"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/pion/logging"
	"github.com/pion/transport/v5"
	"github.com/pion/transport/v5/vnet"
)

// tailnetBridge exposes one simulated in-process node address over a vnet router.
// The desktop side uses an ordinary "tailscale0" interface, matching a system
// Tailscale client, while the viewer side registers its embedded node through
// tailnetOverlay and the synthetic overlay interface built by networkForLink.
type tailnetBridge struct {
	ip  netip.Addr
	net *vnet.Net
}

func (b *tailnetBridge) addresses() []netip.Addr { return []netip.Addr{b.ip} }

func (b *tailnetBridge) listenUDP(network string, addr *net.UDPAddr) (transport.UDPConn, error) {
	return b.net.ListenUDP(network, addr)
}

func newTailnetRouter(t *testing.T) *vnet.Router {
	t.Helper()
	router, err := vnet.NewRouter(&vnet.RouterConfig{CIDR: "100.80.0.0/24", LoggerFactory: logging.NewDefaultLoggerFactory()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = router.Stop() })
	return router
}

func newTailnetVNet(t *testing.T, router *vnet.Router, ips ...string) *vnet.Net {
	t.Helper()
	n, err := vnet.NewNet(&vnet.NetConfig{StaticIPs: ips})
	if err != nil {
		t.Fatal(err)
	}
	if err = router.AddNet(n); err != nil {
		t.Fatal(err)
	}
	return n
}

func tailnetJSONRows(t *testing.T, link *Link) map[string]progressRow {
	t.Helper()
	var rows map[string]progressRow
	raw := link.ConnectionProgress()
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		t.Fatalf("progress json %q: %v", raw, err)
	}
	return rows
}

func TestTailnetDesktopMeshAndFallback(t *testing.T) {
	router := newTailnetRouter(t)
	var delays [2]atomic.Int64
	delays[0].Store(5)
	delays[1].Store(5)
	if err := router.Start(); err != nil {
		t.Fatal(err)
	}

	// Desktop side: an ordinary system tailscale0 interface whose sockets stay
	// on the OS/vnet stack, plus a LAN interface.
	desktopVNet := newTailnetVNet(t, router, "100.80.0.2", "100.80.0.102")
	desktopLab := pathLab{Net: desktopVNet, ifs: []*transport.Interface{
		labInterface("en0", "100.80.0.2"),
		labInterface("tailscale0", "100.80.0.102"),
	}, delays: &delays}

	// Build the desktop link before the embedded overlay exists, mirroring a
	// desktop host that only knows its system Tailscale interface.
	desktop, err := linkOnNetwork("", "", "auto", false, desktopLab)
	if err != nil {
		t.Fatal(err)
	}
	defer desktop.Close()
	if err = desktop.EnableVideoReceiver(); err != nil {
		t.Fatal(err)
	}

	// Android side: ordinary interface plus an embedded node address supplied
	// through the tailnet overlay hook.
	viewerVNet := newTailnetVNet(t, router, "100.80.0.1", "100.80.0.101")
	viewerLab := pathLab{Net: viewerVNet, ifs: []*transport.Interface{labInterface("en0", "100.80.0.1")}, delays: &delays}
	embeddedIP := netip.MustParseAddr("100.80.0.101")
	installFakeTailnet(t, &tailnetBridge{ip: embeddedIP, net: viewerVNet})
	viewer, err := linkOnNetwork("", "", "tailscale", false, viewerLab)
	if err != nil {
		t.Fatal(err)
	}
	defer viewer.Close()

	offer, err := viewer.Offer()
	if err != nil {
		t.Fatal(err)
	}
	answer, err := desktop.Answer(offer)
	if err != nil {
		t.Fatal(err)
	}
	if err = viewer.Accept(answer); err != nil || !viewer.Ready(8000) || !desktop.Ready(8000) {
		t.Fatalf("mesh handshake failed: %v", err)
	}
	if err = viewer.Send([]byte("mesh-ping")); err != nil {
		t.Fatal(err)
	}
	if data, readErr := desktop.Read(2000); readErr != nil || string(data) != "mesh-ping" {
		t.Fatalf("mesh data failed: %q %v", data, readErr)
	}
	rows := tailnetJSONRows(t, viewer)
	mesh, ok := rows["mesh"]
	if !ok || mesh.Phase != 4 {
		t.Fatalf("expected selected mesh path, got %+v", rows)
	}
	if selected(viewer) != embeddedIP.String() {
		t.Fatalf("selected local candidate %q, want embedded overlay", selected(viewer))
	}

	// Disabling the embedded node must remove the synthetic overlay and leave
	// ordinary LAN routing as the fallback path (no mesh row on a fresh link).
	tailnetOps.Lock()
	setCurrentTailnet(nil)
	tailnetOps.Unlock()
	viewer.Close()
	desktop.Close()

	fallbackDesktopVNet := newTailnetVNet(t, router, "100.80.0.3")
	fallbackDesktopLab := pathLab{Net: fallbackDesktopVNet, ifs: []*transport.Interface{labInterface("en0", "100.80.0.3")}, delays: &delays}
	fallbackDesktop, err := linkOnNetwork("", "", "auto", false, fallbackDesktopLab)
	if err != nil {
		t.Fatal(err)
	}
	defer fallbackDesktop.Close()
	if err = fallbackDesktop.EnableVideoReceiver(); err != nil {
		t.Fatal(err)
	}
	fallbackViewerVNet := newTailnetVNet(t, router, "100.80.0.4")
	fallbackViewerLab := pathLab{Net: fallbackViewerVNet, ifs: []*transport.Interface{labInterface("en0", "100.80.0.4")}, delays: &delays}
	fallbackViewer, err := linkOnNetwork("", "", "tailscale", false, fallbackViewerLab)
	if err != nil {
		t.Fatal(err)
	}
	defer fallbackViewer.Close()
	offer, err = fallbackViewer.Offer()
	if err != nil {
		t.Fatal(err)
	}
	answer, err = fallbackDesktop.Answer(offer)
	if err != nil {
		t.Fatal(err)
	}
	if err = fallbackViewer.Accept(answer); err != nil || !fallbackViewer.Ready(8000) || !fallbackDesktop.Ready(8000) {
		t.Fatalf("fallback handshake failed: %v", err)
	}
	if err = fallbackViewer.Send([]byte("lan-ping")); err != nil {
		t.Fatal(err)
	}
	if data, readErr := fallbackDesktop.Read(2000); readErr != nil || string(data) != "lan-ping" {
		t.Fatalf("fallback data failed: %q %v", data, readErr)
	}
	fallbackRows := tailnetJSONRows(t, fallbackViewer)
	if _, hasMesh := fallbackRows["mesh"]; hasMesh {
		t.Fatalf("mesh path remained after disabling embedded node: %+v", fallbackRows)
	}
	hasFallback := false
	for _, key := range []string{"lan", "v6", "v4"} {
		if row, ok := fallbackRows[key]; ok && row.Phase == 4 {
			hasFallback = true
		}
	}
	if !hasFallback {
		t.Fatalf("expected LAN or IP fallback path, got %+v", fallbackRows)
	}
	if strings.Contains(selected(fallbackViewer), "100.80.0.2") {
		t.Fatalf("unexpected desktop address selected: %q", selected(fallbackViewer))
	}
}
