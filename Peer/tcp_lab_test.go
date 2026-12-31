//go:build natlab

package peer

import (
	"github.com/pion/transport/v5/stdnet"
	"net"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	w "github.com/pion/webrtc/v4"
)

// Passive listener is loopback-only and exists only in this experiment.
// A passing test says nothing about reachability through a public firewall.
func TestLoopbackICETCP(t *testing.T) {
	testTCPVideo(t, false)
}

func TestMixedICEWithoutReachableUDP(t *testing.T) {
	testTCPVideo(t, true)
}

func testTCPVideo(t *testing.T, mixed bool) {
	SetMappingAllowed(true)
	defer SetMappingAllowed(false)
	base, e := stdnet.NewNet()
	if e != nil {
		t.Fatal(e)
	}
	var backup *tcpBackup
	defer func() {
		if backup != nil {
			_ = backup.Close()
		}
	}()
	makePC := func(passive bool) *w.PeerConnection {
		var s w.SettingEngine
		types := []w.NetworkType{w.NetworkTypeTCP4}
		if mixed {
			types = append(types, w.NetworkTypeUDP4)
		}
		s.SetNetworkTypes(types)
		s.SetIncludeLoopbackCandidate(true)
		s.SetIPFilter(func(ip net.IP) bool { return ip.IsLoopback() })
		role := viewerTCP
		if passive {
			role = desktopTCP
		}
		r := &routeNet{Net: base, pathPlanner: newPathPlanner()}
		r.interfaces, _ = base.Interfaces()
		ip := netip.MustParseAddr("127.0.0.1")
		scope := &tcpScope{local: map[netip.Addr]netip.Prefix{ip: netip.PrefixFrom(ip, 32)}, role: role, confirmed: !passive}
		b := r.configureTCP(&s, scope)
		if passive {
			if b == nil {
				t.Fatal("missing temporary listener")
			}
			backup = b
		}
		s.SetNet(r)
		s.SetNetworkTypes(types)
		p, err := w.NewAPI(w.WithSettingEngine(s)).NewPeerConnection(w.Configuration{})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	phone, desktop := makePC(false), makePC(true)
	defer phone.Close()
	defer desktop.Close()
	viewer := &Link{pc: phone, done: make(chan struct{}), planner: newPathPlanner()}
	viewer.vid.packets = make(chan receivedVideo, videoQueueSize)
	viewer.wire.origin = time.Now()
	defer close(viewer.done)
	phone.OnTrack(viewer.receiveVideo)
	if err := viewer.EnableVideoReceiver(); err != nil {
		t.Fatal(err)
	}
	source := &Link{pc: desktop}
	got := make(chan string, 1)
	desktop.OnDataChannel(func(d *w.DataChannel) { d.OnMessage(func(m w.DataChannelMessage) { got <- string(m.Data) }) })
	d, err := phone.CreateDataChannel(label, nil)
	if err != nil {
		t.Fatal(err)
	}
	d.OnOpen(func() { _ = d.SendText("test") })
	exchange := func(src, dst *w.PeerConnection, desc w.SessionDescription, err error) {
		if err != nil {
			t.Fatal(err)
		}
		ready := w.GatheringCompletePromise(src)
		if err = src.SetLocalDescription(desc); err != nil {
			t.Fatal(err)
		}
		select {
		case <-ready:
		case <-time.After(2 * time.Second):
			t.Fatal("gather timeout")
		}
		desc = *src.LocalDescription()
		if mixed {
			// Exercise the real dual-protocol gatherer with UDP unavailable to both peers.
			lines := strings.Split(desc.SDP, "\r\n")
			before := len(lines)
			lines = slices.DeleteFunc(lines, func(line string) bool {
				return strings.HasPrefix(line, "a=candidate:") && strings.Contains(strings.ToLower(line), " udp ")
			})
			if len(lines) == before {
				t.Fatal("no UDP candidate gathered")
			}
			desc.SDP = strings.Join(lines, "\r\n")
		}
		if strings.Contains(strings.ToLower(desc.SDP), " udp ") {
			t.Fatal("unexpected UDP candidate")
		}
		if err = dst.SetRemoteDescription(desc); err != nil {
			t.Fatal(err)
		}
	}
	o, e := phone.CreateOffer(nil)
	exchange(phone, desktop, o, e)
	if err := source.enableSender(); err != nil {
		t.Fatal(err)
	}
	a, e := desktop.CreateAnswer(nil)
	exchange(desktop, phone, a, e)
	select {
	case s := <-got:
		if s != "test" {
			t.Fatal("unexpected payload")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no inbound TCP path")
	}

	pair, err := phone.SCTP().Transport().ICETransport().GetSelectedCandidatePair()
	if err != nil || pair == nil || !strings.HasSuffix(viewer.Route(), "/tcp") || pair.Local.Protocol != w.ICEProtocolTCP || pair.Remote.Protocol != w.ICEProtocolTCP {
		t.Fatal("expected verified TCP path", err)
	}
	for seq := byte(1); seq <= 3; seq++ {
		data := []byte{0, 0, 0, 3, 0x65, seq, 0x80}
		if e = source.WriteVideo([]byte{seq}, data, int64(seq)*3000); e != nil {
			t.Fatal(e)
		}
		frame, err := viewer.ReadVideo(1000)
		if err != nil || !slices.Equal(frame, append([]byte{0, 0, 0, 1, seq}, data...)) {
			t.Fatalf("ICE-TCP video mismatch %x %v", frame, err)
		}
	}
}

func TestRevokeTCPListener(t *testing.T) {
	var s w.SettingEngine
	r := &routeNet{}
	ip := netip.MustParseAddr("127.0.0.1")
	scope := &tcpScope{local: map[netip.Addr]netip.Prefix{ip: netip.PrefixFrom(ip, 32)}, role: desktopTCP}
	SetMappingAllowed(false)
	if b := r.configureTCP(&s, scope); b != nil {
		b.Close()
		t.Fatal("listener without permission")
	}
	SetMappingAllowed(true)
	defer SetMappingAllowed(false)
	b := r.configureTCP(&s, scope)
	if b == nil {
		t.Fatal("no listener")
	}
	defer b.Close()
	addr := b.listeners[0].Addr().String()
	SetMappingAllowed(false)
	if c, err := net.DialTimeout("tcp4", addr, time.Second); err == nil {
		c.Close()
		t.Fatal("listener survived revocation")
	}
}
