package peer

import (
	"context"
	"encoding/binary"
	"net"
	"net/netip"
	"testing"
	"time"
)

func TestPMPGateway(t *testing.T) {
	for _, mode := range []string{"renew", "denied", "private", "wrong-port", "wrong-op", "truncated", "epoch"} {
		t.Run(mode, func(t *testing.T) {
			c, g := net.Pipe()
			defer g.Close()
			g.SetDeadline(time.Now().Add(time.Second))
			m := mappingRequest{local: netip.MustParseAddrPort("10.0.0.2:40000")}
			done := make(chan bool, 1)
			go func() {
				defer c.Close()
				a, ttl, err := m.request(context.Background(), c)
				ok := err == nil && a.String() == "198.51.100.2:42100" && ttl == 90
				if mode == "renew" || mode == "epoch" {
					_, _, err = m.request(context.Background(), c)
					ok = ok && ((err == nil) == (mode == "renew"))
				} else {
					ok = err != nil
				}
				m.remove(c)
				done <- ok
			}()
			read := func(size int) []byte {
				var b [128]byte
				n, err := g.Read(b[:])
				if err != nil || n != size {
					t.Fatal(n, err)
				}
				return b[:n]
			}
			read(60)
			if mode == "denied" {
				g.Write([]byte{2, 129, 0, 2, 0, 0, 0, 0})
				if read(60)[0] != 2 {
					t.Fatal("downgrade after denial")
				}
			} else {
				g.Write([]byte{0, 129, 0, 1, 0, 0, 0, 1})
				for i := 0; i < 2; i++ {
					if binary.BigEndian.Uint16(read(2)) != 0 {
						t.Fatal("expected WAN address query")
					}
					ip := []byte{0, 128, 0, 0, 0, 0, 0, 100, 198, 51, 100, 2}
					if mode == "private" {
						ip[8] = 10
						g.Write(ip)
						break
					}
					g.Write(ip)
					b := read(12)
					if b[1] != 1 || binary.BigEndian.Uint16(b[4:]) != 40000 || int(binary.BigEndian.Uint16(b[6:])) != i*42100 || binary.BigEndian.Uint32(b[8:]) != 90 {
						t.Fatal(b)
					}
					reply := []byte{0, 129, 0, 0, 0, 0, 0, 100, 156, 64, 164, 116, 0, 0, 0, 90}
					switch mode {
					case "wrong-port":
						reply[8]++
					case "wrong-op":
						reply[1] = 128
					case "truncated":
						reply = reply[:15]
					case "epoch":
						if i == 1 {
							reply[7] = 1
						}
					}
					g.Write(reply)
					if mode != "renew" && mode != "epoch" {
						break
					}
				}
				if mode != "private" {
					b := read(12)
					if b[1] != 1 || binary.BigEndian.Uint16(b[4:]) != 40000 || binary.BigEndian.Uint16(b[6:]) != 0 || binary.BigEndian.Uint32(b[8:]) != 0 {
						t.Fatal("invalid deletion", b)
					}
				}
			}
			if !<-done {
				t.Fatal("unexpected lease result")
			}
		})
	}
}
