package peer

import (
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pion/transport/v5"
	"github.com/pion/transport/v5/stdnet"
	w "github.com/pion/webrtc/v4"
	"tailscale.com/ipn/ipnstate"
)

type fakeTailnet struct {
	ips     []netip.Addr
	mu      sync.Mutex
	calls   int
	network string
	addr    net.UDPAddr
	conn    transport.UDPConn
	err     error
}

func (f *fakeTailnet) addresses() []netip.Addr { return f.ips }

func (f *fakeTailnet) listenUDP(network string, addr *net.UDPAddr) (transport.UDPConn, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.network = network
	if addr != nil {
		f.addr = *addr
	}
	if f.err != nil {
		return nil, f.err
	}
	if f.conn == nil {
		f.conn = &fakeTailnetUDP{}
	}
	return f.conn, nil
}

type fakeTailnetUDP struct {
	transport.UDPConn
	mu     sync.Mutex
	writes []string
	closed bool
}

func (c *fakeTailnetUDP) WriteTo(p []byte, addr net.Addr) (int, error) {
	c.mu.Lock()
	c.writes = append(c.writes, addr.String())
	c.mu.Unlock()
	return len(p), nil
}

func (c *fakeTailnetUDP) Close() error {
	c.closed = true
	return nil
}

func installFakeTailnet(t *testing.T, overlay tailnetOverlay) {
	t.Helper()
	tailnetOps.Lock()
	previous := currentTailnet()
	setCurrentTailnet(overlay)
	tailnetOps.Unlock()
	t.Cleanup(func() {
		tailnetOps.Lock()
		setCurrentTailnet(previous)
		tailnetOps.Unlock()
	})
}

func TestTailnetOverlayInterfaceAndPathKind(t *testing.T) {
	ip4 := netip.MustParseAddr("100.101.102.103")
	ip6 := netip.MustParseAddr("fd7a:115c:a1e0::103")
	fake := &fakeTailnet{ips: []netip.Addr{ip4, ip6}}
	installFakeTailnet(t, fake)

	base := pathLab{ifs: []*transport.Interface{labInterface("en0", "192.0.2.10")}}
	network, err := networkForLink(base, "", newPathPlanner())
	if err != nil {
		t.Fatal(err)
	}
	if len(network.interfaces) != 2 || len(network.overlay) != 2 {
		t.Fatalf("overlay interface missing: %+v", network)
	}
	if !network.overlay[ip4] || !network.overlay[ip6] {
		t.Fatal("tailnet addresses not registered as overlay")
	}
	var synthetic *transport.Interface
	for _, iface := range network.interfaces {
		if iface.Name == tailnetInterfaceName {
			synthetic = iface
		}
	}
	if synthetic == nil || synthetic.Flags&net.FlagUp == 0 {
		t.Fatal("synthetic interface missing or down")
	}
	addrs, _ := synthetic.Addrs()
	if len(addrs) != 2 {
		t.Fatalf("synthetic addresses %v", addrs)
	}
	for _, addr := range addrs {
		if got := interfaceIP(addr); got != ip4 && got != ip6 {
			t.Fatalf("non-overlay address leaked: %v", got)
		}
	}

	network.preference = "tailscale"
	if network.pathKind(w.ICECandidateStats{IP: ip4.String(), CandidateType: w.ICECandidateTypeHost},
		w.ICECandidateStats{IP: "100.101.102.200", CandidateType: w.ICECandidateTypeHost}) != "mesh" {
		t.Fatal("tailnet host pair not classified as mesh")
	}
	if !network.PreferredICE(ip4.String(), "100.101.102.200") {
		t.Fatal("tailnet preference did not prefer overlay")
	}
	if network.PreferredICE("192.0.2.10", "100.101.102.200") {
		t.Fatal("non-overlay local address preferred for tailscale")
	}
	network.preference = "native"
	if network.PreferredICE(ip4.String(), "100.101.102.200") {
		t.Fatal("overlay preferred for native")
	}
}

func TestTailnetInterfaceRespectsPrefixAndOff(t *testing.T) {
	ip4 := netip.MustParseAddr("100.101.102.103")
	base := pathLab{ifs: []*transport.Interface{labInterface("en0", "192.0.2.10")}}

	network, err := networkForLink(base, "", newPathPlanner())
	if err != nil || len(network.interfaces) != 1 || len(network.overlay) != 0 {
		t.Fatalf("tailnet leaked while off: %+v %v", network, err)
	}

	installFakeTailnet(t, &fakeTailnet{ips: []netip.Addr{ip4}})
	network, err = networkForLink(base, "en", newPathPlanner())
	if err != nil || len(network.interfaces) != 1 || len(network.overlay) != 0 {
		t.Fatal("explicit interface binding included tailnet")
	}
	network, err = networkForLink(base, "", newPathPlanner())
	if err != nil || len(network.interfaces) != 2 || !network.overlay[ip4] {
		t.Fatal("prefix binding missed tailnet")
	}

	tailnetOps.Lock()
	setCurrentTailnet(&fakeTailnet{})
	tailnetOps.Unlock()
	network, err = networkForLink(base, "", newPathPlanner())
	if err != nil || len(network.interfaces) != 1 || len(network.overlay) != 0 {
		t.Fatal("not-ready tailnet exposed an interface")
	}
}

func TestTailnetListenUDPStaysInOverlay(t *testing.T) {
	ip4 := netip.MustParseAddr("100.101.102.103")
	fake := &fakeTailnet{ips: []netip.Addr{ip4}}
	installFakeTailnet(t, fake)

	base, err := stdnet.NewNet()
	if err != nil {
		t.Fatal(err)
	}
	r := &routeNet{Net: base, overlay: map[netip.Addr]bool{ip4: true}, embedded: map[netip.Addr]bool{ip4: true}}
	c, err := r.ListenUDP("udp4", &net.UDPAddr{IP: net.IP(ip4.AsSlice()), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	socket, ok := c.(meshSocket)
	if !ok {
		t.Fatalf("overlay socket not wrapped: %T", c)
	}
	if fake.calls != 1 || fake.network != "udp4" || fake.addr.String() != ip4.String()+":0" {
		t.Fatalf("unexpected provider call %+v", fake)
	}
	if _, err = socket.WriteTo([]byte("probe"), &net.UDPAddr{IP: net.ParseIP("203.0.113.9"), Port: 443}); !errors.Is(err, errNonMeshDestination) {
		t.Fatalf("public destination allowed: %v", err)
	}
	if _, err = socket.WriteTo([]byte("probe"), &net.UDPAddr{IP: net.IP(ip4.AsSlice()), Port: 41641}); err != nil {
		t.Fatalf("overlay destination rejected: %v", err)
	}
	if len(fake.conn.(*fakeTailnetUDP).writes) != 1 {
		t.Fatal("overlay packet did not reach provider")
	}

	// A non-overlay bind still uses the underlying OS transport.
	local := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0}
	plain, err := r.ListenUDP("udp4", local)
	if err != nil {
		t.Fatal(err)
	}
	_ = plain.Close()
	if fake.calls != 1 {
		t.Fatal("OS socket was routed into tailnet")
	}

	// An overlay address without an active node must fail, never fall back.
	setCurrentTailnet(nil)
	if _, err = r.ListenUDP("udp4", &net.UDPAddr{IP: net.IP(ip4.AsSlice()), Port: 0}); !errors.Is(err, errTailnetUnavailable) {
		t.Fatalf("offline overlay bind: %v", err)
	}
}

// A system Tailscale interface and the embedded node can be up together.
// Only the embedded node's own addresses may enter the in-process packet path.
func TestTailnetCoexistsWithSystemOverlay(t *testing.T) {
	embeddedIP := netip.MustParseAddr("100.101.102.103")
	systemIP := netip.MustParseAddr("100.101.102.203")
	fake := &fakeTailnet{ips: []netip.Addr{embeddedIP}}
	installFakeTailnet(t, fake)

	base := pathLab{ifs: []*transport.Interface{
		labInterface("en0", "192.0.2.10"),
		labInterface("tailscale0", systemIP.String()),
	}}
	network, err := networkForLink(base, "", newPathPlanner())
	if err != nil {
		t.Fatal(err)
	}
	if !network.overlay[embeddedIP] || !network.overlay[systemIP] {
		t.Fatalf("overlay addresses %+v", network.overlay)
	}
	if !network.embedded[embeddedIP] || network.embedded[systemIP] {
		t.Fatalf("embedded ownership %+v", network.embedded)
	}

	// A system overlay bind must use the OS socket, not the embedded node.
	// Use loopback as an OS-owned address present in the overlay set, since a
	// fake 100.x address may not exist on the test host.
	network.Net, _ = stdnet.NewNet()
	loopback := netip.MustParseAddr("127.0.0.1")
	network.overlay[loopback] = true
	plain, err := network.ListenUDP("udp4", &net.UDPAddr{IP: net.IP(loopback.AsSlice()), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	_ = plain.Close()
	if fake.calls != 0 {
		t.Fatal("system overlay socket was routed into the embedded node")
	}
	c, err := network.ListenUDP("udp4", &net.UDPAddr{IP: net.IP(embeddedIP.AsSlice()), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := c.(meshSocket); !ok || fake.calls != 1 {
		t.Fatalf("embedded overlay socket not routed to tsnet: %T calls=%d", c, fake.calls)
	}
	_ = c.Close()
}

func TestTailnetNodeListenUDPValidation(t *testing.T) {
	ip4 := netip.MustParseAddr("100.101.102.103")
	ip6 := netip.MustParseAddr("fd7a:115c:a1e0::103")
	node := &tailnetNode{state: "Running", ip4: ip4, ip6: ip6}
	if got := node.addresses(); len(got) != 2 {
		t.Fatalf("addresses %v", got)
	}
	if _, err := node.listenUDP("udp", nil); !errors.Is(err, errTailnetUnavailable) {
		t.Fatal("nil address accepted")
	}
	public, _ := netip.ParseAddrPort("203.0.113.9:41641")
	if _, err := node.listenUDP("udp4", net.UDPAddrFromAddrPort(public)); !errors.Is(err, errTailnetUnavailable) {
		t.Fatal("foreign address accepted")
	}
	if _, err := node.listenUDP("udp6", net.UDPAddrFromAddrPort(netip.MustParseAddrPort(ip4.String()+":0"))); err == nil {
		t.Fatal("family mismatch accepted")
	}
	if _, err := node.listenUDP("tcp", net.UDPAddrFromAddrPort(netip.MustParseAddrPort(ip4.String()+":0"))); err == nil {
		t.Fatal("unsupported network accepted")
	}
	// Not running = no synthetic interface addresses.
	node.state = "NeedsLogin"
	if got := node.addresses(); len(got) != 0 {
		t.Fatalf("not-ready node exposed %v", got)
	}
}

func TestTailnetStatusUsesRegisteredHostAndClearsStaleState(t *testing.T) {
	ip4 := netip.MustParseAddr("100.101.102.103")
	ip6 := netip.MustParseAddr("fd7a:115c:a1e0::103")
	expiry := time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)
	node := &tailnetNode{hostname: "configured-name", state: "Starting"}
	installFakeTailnet(t, node)

	node.apply(&ipnstate.Status{
		BackendState: "Running",
		TailscaleIPs: []netip.Addr{ip4, ip6},
		AuthURL:      "https://login.example.invalid/a",
		Self: &ipnstate.PeerStatus{
			HostName:  "sharkode-pixel",
			DNSName:   "sharkode-pixel.tail.example.ts.net.",
			KeyExpiry: &expiry,
			Expired:   true,
		},
		CurrentTailnet: &ipnstate.TailnetStatus{Name: "example-tailnet"},
		Health:         []string{"example warning"},
	})
	var on tailnetStatus
	if err := json.Unmarshal([]byte(TailnetStatus()), &on); err != nil {
		t.Fatal(err)
	}
	if on.Hostname != "sharkode-pixel" || on.DNSName != "sharkode-pixel.tail.example.ts.net" {
		t.Fatalf("registered host not exposed: %+v", on)
	}
	if on.IP4 != ip4.String() || on.IP6 != ip6.String() || on.Tailnet != "example-tailnet" {
		t.Fatalf("running status fields: %+v", on)
	}
	if on.KeyExpiry != expiry.Format(time.RFC3339) || !on.Expired || len(on.Health) != 1 {
		t.Fatalf("expiry or health missing: %+v", on)
	}

	node.apply(&ipnstate.Status{BackendState: "NeedsLogin"})
	var off tailnetStatus
	if err := json.Unmarshal([]byte(TailnetStatus()), &off); err != nil {
		t.Fatal(err)
	}
	if off.State != "NeedsLogin" || off.IP4 != "" || off.IP6 != "" || off.DNSName != "" ||
		off.Tailnet != "" || off.KeyExpiry != "" || off.Expired || len(off.Health) != 0 ||
		off.Hostname != "configured-name" {
		t.Fatalf("stale fields survived state change: %+v", off)
	}
}

type testAddr string

func (a testAddr) Network() string { return "udp" }
func (a testAddr) String() string  { return string(a) }

type fakePacketConn struct {
	local   net.Addr
	source  net.Addr
	payload []byte
	written net.Addr
}

func (p *fakePacketConn) ReadFrom(b []byte) (int, net.Addr, error) {
	n := copy(b, p.payload)
	return n, p.source, nil
}
func (p *fakePacketConn) WriteTo(b []byte, addr net.Addr) (int, error) {
	p.written = addr
	return len(b), nil
}
func (p *fakePacketConn) Close() error                     { return nil }
func (p *fakePacketConn) LocalAddr() net.Addr              { return p.local }
func (p *fakePacketConn) SetDeadline(time.Time) error      { return nil }
func (p *fakePacketConn) SetReadDeadline(time.Time) error  { return nil }
func (p *fakePacketConn) SetWriteDeadline(time.Time) error { return nil }

func TestTailnetUDPAdapter(t *testing.T) {
	packet := &fakePacketConn{
		local:   testAddr("100.101.102.103:41641"),
		source:  testAddr("100.101.102.104:51820"),
		payload: []byte("hello"),
	}
	conn := &tailnetUDP{PacketConn: packet, local: &net.UDPAddr{IP: net.ParseIP("100.101.102.103"), Port: 41641}}
	if _, ok := conn.LocalAddr().(*net.UDPAddr); !ok {
		t.Fatal("LocalAddr is not *net.UDPAddr")
	}
	buf := make([]byte, 16)
	n, addr, err := conn.ReadFrom(buf)
	if err != nil || string(buf[:n]) != "hello" {
		t.Fatalf("read %q %v", buf[:n], err)
	}
	udp, ok := addr.(*net.UDPAddr)
	if !ok || udp.String() != "100.101.102.104:51820" {
		t.Fatalf("packet source not normalized: %T %v", addr, addr)
	}
	n, _, _, udp, err = conn.ReadMsgUDP(buf, nil)
	if err != nil || n != 5 || udp == nil || udp.Port != 51820 {
		t.Fatalf("ReadMsgUDP %d %v %v", n, udp, err)
	}
	dst := testAddr("100.101.102.105:41641")
	if _, err = conn.WriteTo(buf[:n], dst); err != nil {
		t.Fatal(err)
	}
	if packet.written == nil || packet.written.String() != dst.String() {
		t.Fatalf("write target %v", packet.written)
	}
	if _, err = conn.WriteTo(buf[:n], testAddr("not-an-address")); !errors.Is(err, transport.ErrNotUDPAddress) {
		t.Fatalf("invalid address accepted: %v", err)
	}
	if _, err = conn.Write([]byte("x")); !errors.Is(err, transport.ErrNotSupported) {
		t.Fatal("connected write should be rejected")
	}
	if conn.RemoteAddr() != nil {
		t.Fatal("unconnected socket reported a remote address")
	}
}

func TestTailnetStatusJSON(t *testing.T) {
	installFakeTailnet(t, nil)
	var off tailnetStatus
	raw := TailnetStatus()
	if json.Unmarshal([]byte(raw), &off) != nil || off.Enabled || off.State != "Off" {
		t.Fatalf("off status %s", raw)
	}
	if err := StopTailnet(); err != nil {
		t.Fatal(err)
	}

	expiry := time.Date(2027, 3, 1, 8, 30, 0, 0, time.UTC)
	node := &tailnetNode{hostname: "sharkode-pixel", state: "Starting"}
	setCurrentTailnet(node)
	t.Cleanup(func() { setCurrentTailnet(nil) })
	node.apply(&ipnstate.Status{
		BackendState: "Running",
		TailscaleIPs: []netip.Addr{netip.MustParseAddr("100.101.102.103"), netip.MustParseAddr("fd7a:115c:a1e0::103")},
		AuthURL:      "",
		CurrentTailnet: &ipnstate.TailnetStatus{
			Name: "example.org",
		},
		Self: &ipnstate.PeerStatus{
			HostName:  "sharkode-pixel",
			DNSName:   "sharkode-pixel.example.ts.net.",
			KeyExpiry: &expiry,
			Expired:   false,
		},
		Health: []string{},
	})
	var on tailnetStatus
	raw = TailnetStatus()
	if err := json.Unmarshal([]byte(raw), &on); err != nil {
		t.Fatal(raw)
	}
	if !on.Enabled || on.State != "Running" || on.IP4 != "100.101.102.103" || on.IP6 != "fd7a:115c:a1e0::103" ||
		on.Hostname != "sharkode-pixel" || on.DNSName != "sharkode-pixel.example.ts.net" || on.Tailnet != "example.org" ||
		on.KeyExpiry != "2027-03-01T08:30:00Z" || on.Expired {
		t.Fatalf("running status %s", raw)
	}
	if len(node.addresses()) != 2 {
		t.Fatal("running node should expose both addresses")
	}

	node.apply(&ipnstate.Status{BackendState: "NeedsLogin", AuthURL: "https://login.tailscale.com/a/test", Self: &ipnstate.PeerStatus{Expired: true}})
	var login tailnetStatus
	raw = TailnetStatus()
	if err := json.Unmarshal([]byte(raw), &login); err != nil {
		t.Fatal(raw)
	}
	if login.State != "NeedsLogin" || login.LoginURL == "" || !login.Expired {
		t.Fatalf("login status %s", raw)
	}
	if len(node.addresses()) != 0 {
		t.Fatal("login state must not expose an overlay interface")
	}
	for _, secret := range []string{"tskey-", "authKey", "AuthKey"} {
		if strings.Contains(raw, secret) {
			t.Fatalf("status leaked %q: %s", secret, raw)
		}
	}
}

func TestTailnetHostnameAndStartValidation(t *testing.T) {
	cases := map[string]string{
		"":                      tailnetDefaultHostname,
		"   ":                   tailnetDefaultHostname,
		"Pixel 9 Pro":           "pixel-9-pro",
		"SHARKODE_Android":      "sharkode-android",
		"---":                   tailnetDefaultHostname,
		"测试手机":                  tailnetDefaultHostname,
		"my--device!!":          "my-device",
		strings.Repeat("a", 70): strings.Repeat("a", 63),
	}
	for input, want := range cases {
		if got := tailnetHostname(input); got != want {
			t.Fatalf("hostname(%q) = %q, want %q", input, got, want)
		}
	}
	if err := StartTailnet("", "host", "", ""); err == nil {
		t.Fatal("empty directory accepted")
	}
	if currentTailnet() != nil {
		t.Fatal("failed start changed active node")
	}
}
