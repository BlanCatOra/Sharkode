package peer

import (
	"context"
	"github.com/pion/ice/v4"
	"github.com/pion/stun/v4"
	"github.com/pion/transport/v5"
	"github.com/pion/transport/v5/stdnet"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestRecoveryScope(t *testing.T) {
	if !matchesInterface("rmnet_data1", "=rmnet_data1") || matchesInterface("rmnet_data10", "=rmnet_data1") {
		t.Fatal("wrong cellular interface")
	}
	ip := netip.MustParseAddr("192.168.0.41")
	if !ownsLocalAddress([]net.Addr{&net.IPNet{IP: ip.AsSlice()}}, ip) || ownsLocalAddress([]net.Addr{&net.IPAddr{IP: net.IPv4(192, 168, 0, 42)}}, ip) {
		t.Fatal("wrong adapter")
	}
	r := &routeNet{tcp: &tcpScope{role: viewerTCP, local: map[netip.Addr]netip.Prefix{ip: netip.MustParsePrefix("192.168.0.0/24")}}}
	target := netip.MustParseAddr("192.168.0.23")
	if r.AllowDirectTCP(ip, target, 54250) {
		t.Fatal("unconfirmed")
	}
	r.tcp.confirmed = true
	if r.AllowDirectTCP(ip, target, 443) || r.AllowDirectTCP(ip, netip.MustParseAddr("192.168.1.23"), 50320) || r.AllowDirectTCP(ip, netip.MustParseAddr("127.0.0.1"), 50320) {
		t.Fatal("unsafe dial")
	}
	for i := 0; i < 9; i++ {
		if r.AllowDirectTCP(ip, target, 54250) != (i < 8) {
			t.Fatal("dial limit")
		}
	}
	if !tcpPeers(netip.MustParsePrefix("2001:db8::/64"), netip.MustParseAddr("2408::1")) || tcpPeers(netip.MustParsePrefix("2408::/64"), netip.MustParseAddr("64:ff9b::7f00:1")) {
		t.Fatal("IPv6 range")
	}
	legacy := "v=0\r\n" + trickleAttribute + retryAttribute
	if answerTCP(legacy, true) != noTCP || answerTCP(legacy+tcpAttribute, false) != noTCP || answerTCP(legacy+tcpAttribute, true) != desktopTCP {
		t.Fatal("fallback negotiation")
	}
	s := "a=candidate:1 1 tcp 12 192.168.0.42 55222 typ host tcptype passive\r\na=candidate:2 1 tcp 12 192.168.0.42 9 typ host tcptype active\r\n"
	if lines := snapshotLines(s, nil, true); len(lines) != 1 || !strings.Contains(lines[0], "passive") {
		t.Fatal(lines)
	}
}

type delayedDNS struct {
	transport.Net
	wait chan struct{}
}

func (d delayedDNS) ResolveUDPAddr(network, name string) (*net.UDPAddr, error) {
	if name == primaryDNS {
		<-d.wait
		return &net.UDPAddr{IP: net.IPv4(10, 5, 3, 2), Port: 443}, nil
	}
	return net.ResolveUDPAddr(network, name)
}
func TestMobileAndHostDiscovery(t *testing.T) {
	wait := make(chan struct{})
	r := &routeNet{Net: delayedDNS{wait: wait}, cellular: true, primary: "stun:" + primaryDNS}
	start := time.Now()
	a, e := r.ResolveUDPAddr("udp4", primaryDNS)
	close(wait)
	if e != nil || a.String() != primaryIPv4 || time.Since(start) > 330*time.Millisecond {
		t.Fatal(a, e, time.Since(start))
	}
	host := &routeNet{Net: delayedDNS{wait: wait}, fullHost: true, primary: "stun:" + primaryDNS}
	if a, e := host.ResolveUDPAddr("udp4", primaryDNS); e != nil || a.String() != primaryIPv4 {
		t.Fatal(a, e)
	}
	if host.MappingWitness() != nil {
		t.Fatal("missing grant")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	host.lease = &portSession{ctx: ctx}
	if host.MappingWitness() != nil {
		t.Fatal("expired lease")
	}
}

// A local STUN responder on a second port verifies that a granted mapping
// survives a silent primary, without moving verification to a different socket.
type witnessNet struct {
	transport.Net
	alt      *net.UDPAddr
	observed chan int
}

func (n witnessNet) ShortSTUNRetry(string) bool   { return true }
func (n witnessNet) MappingWitness() *net.UDPAddr { return n.alt }
func (n witnessNet) BeginMapping(local, server *net.UDPAddr) func(*net.UDPAddr, <-chan struct{}) {
	return func(mapped *net.UDPAddr, _ <-chan struct{}) {
		if mapped != nil && mapped.Port == 41855 && mapped.IP.Equal(net.IPv4(192, 0, 2, 27)) {
			n.observed <- local.Port
		} else {
			n.observed <- 0
		}
	}
}
func TestVerifyLeaseOnAlternateServer(t *testing.T) {
	t.Run("alternate", func(t *testing.T) { verifyDiscovery(t, false) })
	t.Run("late-primary", func(t *testing.T) { verifyDiscovery(t, true) })
}
func verifyDiscovery(t *testing.T, late bool) {
	local := func() *net.UDPConn {
		c, e := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { c.Close() })
		return c
	}
	primary, alt := local(), local()
	base, e := stdnet.NewNet()
	if e != nil {
		t.Fatal(e)
	}
	n := witnessNet{base, alt.LocalAddr().(*net.UDPAddr), make(chan int, 1)}
	u, e := stun.ParseURI("stun:" + primary.LocalAddr().String())
	if e != nil {
		t.Fatal(e)
	}
	budget := 2100 * time.Millisecond
	agent, e := ice.NewAgent(&ice.AgentConfig{Net: n, Urls: []*stun.URI{u}, NetworkTypes: []ice.NetworkType{ice.NetworkTypeUDP4}, CandidateTypes: []ice.CandidateType{ice.CandidateTypeServerReflexive}, IPFilter: func(ip net.IP) bool { return ip.Equal(net.IPv4(127, 0, 0, 1)) }, IncludeLoopback: true, STUNGatherTimeout: &budget})
	if e != nil {
		t.Fatal(e)
	}
	defer agent.Close()
	if e = agent.OnCandidate(func(ice.Candidate) {}); e != nil {
		t.Fatal(e)
	}
	if e = agent.GatherCandidates(); e != nil {
		t.Fatal(e)
	}
	var b [1500]byte
	until := time.Now().Add(3 * time.Second)
	primary.SetReadDeadline(until)
	alt.SetReadDeadline(until)
	size, p, e := primary.ReadFromUDP(b[:])
	if e != nil {
		t.Fatal(e)
	}
	first := stun.Message{Raw: b[:size]}
	if e = first.Decode(); e != nil {
		t.Fatal(e)
	}
	size, a, e := alt.ReadFromUDP(b[:])
	if e != nil || a.Port != p.Port {
		t.Fatal(e, p, a)
	}
	req := stun.Message{Raw: b[:size]}
	if e = req.Decode(); e != nil {
		t.Fatal(e)
	}
	if first.TransactionID == req.TransactionID {
		t.Fatal("reused transaction")
	}
	dst := alt
	id := req.TransactionID
	if late {
		dst = primary
		id = first.TransactionID
	}
	reply, e := stun.Build(stun.NewTransactionIDSetter(id), stun.BindingSuccess, &stun.XORMappedAddress{IP: net.IPv4(192, 0, 2, 27), Port: 41855})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = dst.WriteToUDP(reply.Raw, a); e != nil {
		t.Fatal(e)
	}
	select {
	case v := <-n.observed:
		if v != p.Port {
			t.Fatal(v)
		}
	case <-time.After(time.Second):
		t.Fatal("lease not verified")
	}
}
