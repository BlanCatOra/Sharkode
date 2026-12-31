package peer

import (
	"io"
	"net"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/pion/ice/v4"
	w "github.com/pion/webrtc/v4"
)

// Only a paired full-retry offer advertises this transport. The desktop
// never dials a viewer-supplied TCP endpoint or forwards a router port.
const tcpAttribute = "a=x-sharkode-ice-tcp:1\r\n"

type tcpRole uint8

const (
	noTCP tcpRole = iota
	viewerTCP
	desktopTCP
)

func answerTCP(offer string, full bool) tcpRole {
	if full && strings.Contains(offer, "\r\n"+tcpAttribute) && strings.Contains(offer, "\r\n"+trickleAttribute) {
		return desktopTCP
	}
	return noTCP
}

type tcpScope struct {
	role      tcpRole
	local     map[netip.Addr]netip.Prefix
	mu        sync.Mutex
	attempts  int
	confirmed bool
}

func (r *routeNet) tcpScopeFor(role tcpRole) *tcpScope {
	if role == noTCP {
		return nil
	}
	s := &tcpScope{role: role, local: make(map[netip.Addr]netip.Prefix)}
	for _, iface := range r.interfaces {
		if iface.Flags&net.FlagLoopback != 0 || iface.Flags&net.FlagPointToPoint != 0 && role == desktopTCP {
			continue
		}
		addrs, _ := iface.Addrs()
		for _, a := range addrs {
			ip := interfaceIP(a)
			if !ip.IsGlobalUnicast() || r.overlay[ip] || synthetic4.Contains(ip) || overlayAddress(ip) {
				continue
			}
			p, e := netip.ParsePrefix(a.String())
			if e != nil || p.Bits() <= 0 || p.Addr() != ip {
				continue
			}
			// Public IPv4 has no need for a new inbound listener here.
			if ip.Is4() && !ip.IsPrivate() {
				continue
			}
			s.local[ip] = p.Masked()
		}
	}
	return s
}

// Checked before the pinned ICE library creates an active socket, for
// both SDP and trickled candidates. No DNS, privileged ports or cross-LAN dials.
func (r *routeNet) AllowDirectTCP(local, remote netip.Addr, port int) bool {
	s := r.tcp
	if s == nil || s.role != viewerTCP || port < 1024 || port > 65535 || remote.BitLen() != local.BitLen() || (remote == local && !local.IsLoopback()) {
		return false
	}
	subnet, ok := s.local[local]
	if !ok || !tcpPeers(subnet, remote) {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.confirmed || s.attempts >= 8 {
		return false
	}
	s.attempts++
	return true
}
func tcpPeers(subnet netip.Prefix, remote netip.Addr) bool {
	// A loopback-only scope can be constructed by the in-process lab.
	// tcpScopeFor never selects a loopback interface in the application.
	if subnet.Addr().IsLoopback() {
		return remote.IsLoopback() && subnet.Contains(remote)
	}
	if !remote.IsGlobalUnicast() {
		return false
	}
	if remote.Is4() || remote.IsPrivate() {
		return remote.IsPrivate() && subnet.Contains(remote)
	}
	return remote.Is6() && !remote.Is4In6() && remote.As16()[0]&0xe0 == 0x20 && subnet.Addr().Is6() && subnet.Addr().As16()[0]&0xe0 == 0x20
}

type boundedListener struct {
	*net.TCPListener
	subnet netip.Prefix
	left   int
}

func (l *boundedListener) Accept() (net.Conn, error) {
	for l.left > 0 {
		c, e := l.AcceptTCP()
		if e != nil {
			return nil, e
		}
		l.left--
		if tcpPeers(l.subnet, c.RemoteAddr().(*net.TCPAddr).AddrPort().Addr().Unmap()) {
			return c, nil
		}
		_ = c.Close()
	}
	_ = l.Close()
	return nil, io.EOF
}

type tcpBackup struct {
	muxes     map[netip.Addr]*ice.TCPMuxDefault
	listeners []*boundedListener
	stop      sync.Once
}

func (b *tcpBackup) stopListening() {
	b.stop.Do(func() {
		for _, l := range b.listeners {
			_ = l.Close()
		}
	})
}
func (b *tcpBackup) Close() error {
	b.stopListening()
	mapping.Lock()
	delete(mapping.listeners, b)
	mapping.Unlock()
	for _, m := range b.muxes {
		_ = m.Close()
	}
	return nil
}
func (b *tcpBackup) RemoveConnByUfrag(u string) {
	for _, m := range b.muxes {
		m.RemoveConnByUfrag(u)
	}
}
func (b *tcpBackup) GetConnByUfrag(u string, v6 bool, ip net.IP) (net.PacketConn, error) {
	a, _ := netip.AddrFromSlice(ip)
	if m := b.muxes[a.Unmap()]; m != nil {
		return m.GetConnByUfrag(u, v6, ip)
	}
	return nil, net.ErrClosed
}
func (r *routeNet) configureTCP(s *w.SettingEngine, scope *tcpScope) *tcpBackup {
	types := []w.NetworkType{w.NetworkTypeUDP4, w.NetworkTypeUDP6}
	defer func() { s.SetNetworkTypes(types) }()
	if scope == nil || scope.role == noTCP {
		return nil
	}
	r.tcp = scope
	if scope.role == desktopTCP {
		s.DisableActiveTCP(true)
		mapping.Lock()
		defer mapping.Unlock()
		if !mapping.allowed {
			return nil
		}
		b := &tcpBackup{muxes: make(map[netip.Addr]*ice.TCPMuxDefault)}
		counts := map[bool]int{}
		for ip, subnet := range r.tcp.local {
			if counts[ip.Is6()] >= 2 {
				continue
			}
			network := "tcp4"
			if ip.Is6() {
				network = "tcp6"
			}
			ln, err := net.ListenTCP(network, &net.TCPAddr{IP: ip.AsSlice()})
			if err != nil {
				continue
			}
			l := &boundedListener{ln, subnet, 8}
			b.listeners = append(b.listeners, l)
			counts[ip.Is6()]++
			b.muxes[ip] = ice.NewTCPMuxDefault(ice.TCPMuxParams{Listener: l, ReadBufferSize: 16384, WriteBufferSize: 256 << 10, FirstStunBindTimeout: 2 * time.Second, RequireRegistration: true})
		}
		if len(b.listeners) == 0 {
			return nil
		}
		if mapping.listeners == nil {
			mapping.listeners = make(map[*tcpBackup]bool)
		}
		mapping.listeners[b] = true
		time.AfterFunc(10*time.Second, b.stopListening)
		s.SetICETCPMux(b)
		types = append(types, w.NetworkTypeTCP4, w.NetworkTypeTCP6)
		return b
	}
	types = append(types, w.NetworkTypeTCP4, w.NetworkTypeTCP6)
	return nil
}
