package peer

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"net"
	"net/netip"
	"sync"
	"syscall"
	"time"
)

// Only the desktop settings surface grants permission. Never read a router,
// external port, or consent bit from a signalling message.
var mapping struct {
	sync.Mutex
	allowed      bool
	initial      bool
	initialGrant uint64
	grant        uint64
	current      *portSession
	listeners    map[*tcpBackup]bool
}

type portSession struct {
	initial      bool
	initialGrant uint64
	grant        uint64
	ctx          context.Context
	cancel       context.CancelFunc
}

func SetMappingAllowed(on bool) {
	mapping.Lock()
	defer mapping.Unlock()
	if !on {
		for b := range mapping.listeners {
			b.stopListening()
		}
		mapping.grant++
		mapping.initial = false
	}
	mapping.allowed = on
	if !on && mapping.current != nil {
		mapping.current.cancel()
	}
}

// SetInitialMappingAllowed is a separate local setting, subordinate to sharing
// and the existing mapping grant. Never take consent from a remote offer.
func SetInitialMappingAllowed(on bool) {
	mapping.Lock()
	defer mapping.Unlock()
	mapping.initial = on && mapping.allowed
	if !mapping.initial {
		mapping.initialGrant++
		if s := mapping.current; s != nil && s.initial {
			s.cancel()
		}
	}
}

func newPortSession(initial bool) *portSession {
	mapping.Lock()
	defer mapping.Unlock()
	if !mapping.allowed || initial && !mapping.initial {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &portSession{initial: initial, initialGrant: mapping.initialGrant, grant: mapping.grant, ctx: ctx, cancel: cancel}
}
func (s *portSession) reserve() bool {
	mapping.Lock()
	defer mapping.Unlock()
	if s.initial && (!mapping.initial || s.initialGrant != mapping.initialGrant) {
		return false
	}
	if !mapping.allowed || s.grant != mapping.grant || mapping.current != nil || s.ctx.Err() != nil {
		return false
	}
	mapping.current = s
	return true
}
func (s *portSession) release() {
	mapping.Lock()
	if mapping.current == s {
		mapping.current = nil
	}
	mapping.Unlock()
}

const leaseSeconds = 90

type mappingRequest struct {
	pmp, pmpSent bool
	igd          *igdGateway
	ssdp         netip.AddrPort
	local        netip.AddrPort
	remote       netip.AddrPort
	nonce        [12]byte
	checked      time.Time
	epoch        uint32
}

func (m mappingRequest) packet(seconds uint32) []byte {
	b := make([]byte, 60)
	b[0], b[1], b[36] = 2, 1, 17
	binary.BigEndian.PutUint32(b[4:], seconds)
	ip := m.local.Addr().As16()
	copy(b[8:], ip[:])
	copy(b[24:], m.nonce[:])
	binary.BigEndian.PutUint16(b[40:], m.local.Port())
	if m.remote.IsValid() {
		binary.BigEndian.PutUint16(b[42:], m.remote.Port())
		external := m.remote.Addr().As16()
		copy(b[44:], external[:])
	}
	return b
}
func (m mappingRequest) parse(b []byte) (netip.AddrPort, uint32, error) {
	bad := errors.New("no verified PCP mapping")
	if len(b) < 60 || b[0] != 2 || b[1] != 129 || b[3] != 0 || b[36] != 17 || !bytes.Equal(b[24:36], m.nonce[:]) || binary.BigEndian.Uint16(b[40:]) != m.local.Port() {
		return netip.AddrPort{}, 0, bad
	}
	addr := netip.AddrFrom16([16]byte(b[44:60])).Unmap()
	port := binary.BigEndian.Uint16(b[42:])
	if !addr.Is4() || !publicMapping(addr) || port == 0 {
		return netip.AddrPort{}, 0, bad
	}
	return netip.AddrPortFrom(addr, port), binary.BigEndian.Uint32(b[4:]), nil
}
func ownsLocalAddress(addresses []net.Addr, ip netip.Addr) bool {
	for _, a := range addresses {
		if interfaceIP(a) == ip {
			return true
		}
	}
	return false
}
func routerLocal(ip, router netip.Addr) bool {
	if !ip.Is4() || !ip.IsPrivate() || !router.Is4() || !router.IsPrivate() || ip == router {
		return false
	}
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		subnet, ok := a.(*net.IPNet)
		if ok && interfaceIP(a) == ip && subnet.Contains(net.IP(router.AsSlice())) {
			return true
		}
	}
	return false
}
func (m *mappingRequest) request(ctx context.Context, c net.Conn) (netip.AddrPort, uint32, error) {
	if m.igd != nil {
		ctx, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
		defer cancel()
		return m.requestIGD(ctx)
	}
	if m.pmp {
		return m.requestPMP(ctx, c, time.Now().Add(230*time.Millisecond))
	}
	// A dropped home-router datagram must not cost the entire opportunity.
	// Reuse the same nonce, socket and port within the original 230 ms budget.
	start := time.Now()
	packet := m.packet(leaseSeconds)
	var buf [1100]byte
	var n int
	for i, limit := range []time.Duration{110 * time.Millisecond, 230 * time.Millisecond} {
		deadline := start.Add(limit)
		if ctx.Err() != nil || !time.Now().Before(deadline) {
			return netip.AddrPort{}, 0, context.Canceled
		}
		if err := c.SetDeadline(deadline); err != nil {
			return netip.AddrPort{}, 0, err
		}
		if _, err := c.Write(packet); err != nil {
			return netip.AddrPort{}, 0, err
		}
		var err error
		n, err = c.Read(buf[:])
		if err == nil {
			break
		}
		var timeout net.Error
		if i > 0 || !errors.As(err, &timeout) || !timeout.Timeout() {
			return netip.AddrPort{}, 0, err
		}
	}
	// RFC 6886 unsupported version. Never downgrade on timeout or denial.
	if m.checked.IsZero() && n == 8 && buf[0] == 0 && buf[1] == 129 && binary.BigEndian.Uint16(buf[2:]) == 1 {
		m.pmp = true
		return m.requestPMP(ctx, c, start.Add(230*time.Millisecond))
	}
	address, ttl, err := m.parse(buf[:n])
	if err != nil {
		return address, ttl, err
	}
	return m.acceptLease(address, ttl, binary.BigEndian.Uint32(buf[8:]))
}
func (m *mappingRequest) acceptLease(address netip.AddrPort, ttl, epoch uint32) (netip.AddrPort, uint32, error) {
	// Keep the returned endpoint for targeted deletion even if renewal
	// replaces the port or the router lost state. Never silently migrate.
	m.remote = address
	now := time.Now()
	if !m.checked.IsZero() {
		// RFC 6887 §8.5. We relinquish a suspect lease and require a new
		// STUN check on the next session rather than reopening it blindly.
		client := int64(now.Sub(m.checked) / time.Second)
		server := int64(epoch) - int64(m.epoch)
		if server < -2 || client+2 < server-server/16 || server+2 < client-client/16 {
			return address, 0, errors.New("mapping gateway epoch changed")
		}
	}
	m.epoch, m.checked = epoch, now
	return address, ttl, nil
}
func (m mappingRequest) remove(c net.Conn) {
	c.SetWriteDeadline(time.Now().Add(120 * time.Millisecond))
	if m.igd != nil {
		_ = c.Close()
		m.removeIGD()
		return
	}
	if !m.pmp {
		_, _ = c.Write(m.packet(0))
	} else if m.pmpSent && m.local.Port() >= 1024 {
		_, _ = c.Write(m.pmpPacket(0))
	}
	_ = c.Close()
}

// The candidate socket remains owned by ICE. Use a separate PCP control
// socket, and verify the lease against STUN on the actual candidate port.
func (r *routeNet) BeginMapping(local, server *net.UDPAddr) func(*net.UDPAddr, <-chan struct{}) {
	s := r.lease
	if s == nil || server == nil || local == nil || server.Port != 443 || server.IP.String() != "192.0.2.45" {
		return nil
	}
	ip := local.AddrPort().Addr().Unmap()
	if local.Port < 1024 || !ip.IsPrivate() || !ip.Is4() {
		return nil
	}
	router := defaultRouter(ip)
	if !routerLocal(ip, router) {
		return nil
	}
	// reserve serializes setup and the entire lease. Every failed setup
	// releases the slot so a later candidate can retry on this same session.
	return s.startMapping(netip.AddrPortFrom(ip, uint16(local.Port)), router, net.DialUDP)
}
func (s *portSession) startMapping(local netip.AddrPort, router netip.Addr, dial func(string, *net.UDPAddr, *net.UDPAddr) (*net.UDPConn, error)) func(*net.UDPAddr, <-chan struct{}) {
	ip := local.Addr()
	if !s.reserve() {
		return nil
	}
	m := mappingRequest{local: local}
	if _, e := rand.Read(m.nonce[:]); e != nil {
		s.release()
		return nil
	}
	c, e := dial("udp4", &net.UDPAddr{IP: ip.AsSlice()}, &net.UDPAddr{IP: router.AsSlice(), Port: 5351})
	if e != nil {
		s.release()
		return nil
	}
	if !s.initial {
		m.ssdp = netip.AddrPortFrom(router, 1900)
	}
	return s.begin(m, c)
}
func (s *portSession) begin(m mappingRequest, c net.Conn) func(*net.UDPAddr, <-chan struct{}) {
	if s.ctx.Err() != nil {
		_ = c.Close()
		s.release()
		return nil
	}
	mapped, ttl, e := m.request(s.ctx, c)
	// Only retry an unreachable gateway protocol, never a refusal, malformed
	// response, NAT-PMP failure, or a renewal. Keep first attempts unchanged.
	if !s.initial && !m.pmp && m.ssdp.IsValid() && s.ctx.Err() == nil && unavailablePCP(e) {
		m.remove(c)
		ctx, cancel := context.WithTimeout(s.ctx, 300*time.Millisecond)
		gateway, err := discoverIGD(ctx, m.local.Addr(), m.ssdp)
		if err == nil {
			m.igd = gateway
			mapped, ttl, e = m.requestIGD(ctx)
		}
		cancel()
	}
	if e != nil || ttl < 30 || ttl > 120 || s.ctx.Err() != nil {
		m.remove(c)
		s.release()
		return nil
	}
	type verification struct {
		ok     bool
		closed <-chan struct{}
	}
	result := make(chan verification, 1)
	go func() {
		defer s.release()
		defer func() { m.remove(c) }()
		var closed <-chan struct{}
		select {
		case <-s.ctx.Done():
			return
		case <-time.After(2 * time.Second):
			return
		case v := <-result:
			closed = v.closed
			if !v.ok {
				return
			}
		}
		for {
			select {
			case <-s.ctx.Done():
				return
			case <-closed:
				return
			case <-time.After(time.Duration(ttl) * time.Second / 2):
				if s.ctx.Err() != nil || time.Since(m.checked) >= time.Duration(ttl)*time.Second {
					return
				}
				select {
				case <-closed:
					return
				default:
				}
				next, life, err := m.request(s.ctx, c)
				if err != nil || next != mapped || life < 30 || life > 120 {
					return
				}
				ttl = life
			}
		}
	}()
	return func(observed *net.UDPAddr, closed <-chan struct{}) {
		ok := observed != nil && observed.AddrPort().Addr().Unmap() == mapped.Addr() && observed.Port == int(mapped.Port())
		select {
		case result <- verification{ok, closed}:
		default:
		}
	}
}

func unavailablePCP(err error) bool {
	var ne net.Error
	return errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ECONNRESET) || errors.As(err, &ne) && ne.Timeout()
}
