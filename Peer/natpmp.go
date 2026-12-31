package peer

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"net/netip"
	"time"
)

func (m mappingRequest) pmpPacket(seconds uint32) []byte {
	b := make([]byte, 12)
	b[1] = 1 // UDP only
	binary.BigEndian.PutUint16(b[4:], m.local.Port())
	if seconds != 0 && m.remote.IsValid() {
		binary.BigEndian.PutUint16(b[6:], m.remote.Port())
	}
	binary.BigEndian.PutUint32(b[8:], seconds)
	return b
}

// Both exchanges use the connected default-gateway socket and share PCP's
// deadline. NAT-PMP reports the WAN address separately from the port.
func (m *mappingRequest) requestPMP(ctx context.Context, c net.Conn, deadline time.Time) (netip.AddrPort, uint32, error) {
	var zero netip.AddrPort
	bad := errors.New("no verified NAT-PMP mapping")
	if m.local.Port() < 1024 {
		return zero, 0, bad
	}
	// One retry per lost UDP reply, within the original shared deadline.
	// A refusal or malformed response is final. Reuse the exact same tuple.
	if end, ok := ctx.Deadline(); ok && end.Before(deadline) {
		deadline = end
	}
	var b [64]byte
	var wan netip.Addr
	retriedWAN := false
	exchange := func(packet []byte, size int) error {
		for attempt := 0; attempt < 2; attempt++ {
			if err := ctx.Err(); err != nil {
				return err
			}
			now := time.Now()
			if !now.Before(deadline) {
				return context.DeadlineExceeded
			}
			until := deadline
			if attempt == 0 && deadline.Sub(now) > 40*time.Millisecond {
				until = now.Add(min(85*time.Millisecond, deadline.Sub(now)/2))
			}
			if err := c.SetDeadline(until); err != nil {
				return err
			}
			if _, err := c.Write(packet); err != nil {
				return err
			}
			if packet[1] == 1 {
				m.pmpSent = true
			}
			n, err := c.Read(b[:])
			// A delayed identical WAN answer may follow the retry into the port exchange.
			if err == nil && packet[1] == 1 && retriedWAN && n == 12 && b[0] == 0 && b[1] == 128 && binary.BigEndian.Uint16(b[2:]) == 0 && netip.AddrFrom4([4]byte(b[8:12])) == wan {
				retriedWAN = false
				n, err = c.Read(b[:])
			}
			if err != nil {
				var timeout net.Error
				if attempt == 0 && until.Before(deadline) && errors.As(err, &timeout) && timeout.Timeout() {
					if packet[1] == 0 {
						retriedWAN = true
					}
					continue
				}
				return err
			}
			if n != size || b[0] != 0 || b[1] != 128+packet[1] || binary.BigEndian.Uint16(b[2:]) != 0 {
				return bad
			}
			return nil
		}
		return context.DeadlineExceeded
	}
	if err := exchange([]byte{0, 0}, 12); err != nil {
		return zero, 0, err
	}
	wan = netip.AddrFrom4([4]byte(b[8:12]))
	if !publicMapping(wan) {
		return zero, 0, bad
	}
	if err := exchange(m.pmpPacket(leaseSeconds), 16); err != nil {
		return zero, 0, err
	}
	port := binary.BigEndian.Uint16(b[10:])
	if binary.BigEndian.Uint16(b[8:]) != m.local.Port() || port == 0 {
		return zero, 0, bad
	}
	return m.acceptLease(netip.AddrPortFrom(wan, port), binary.BigEndian.Uint32(b[12:]), binary.BigEndian.Uint32(b[4:]))
}
