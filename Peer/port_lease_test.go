package peer

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"net/netip"
	"testing"
	"testing/synctest"
	"time"
)

func TestLocalOnlyGrant(t *testing.T) {
	SetMappingAllowed(false)
	if newPortSession(false) != nil {
		t.Fatal("default grant")
	}
	SetMappingAllowed(true)
	defer SetMappingAllowed(false)
	one, two := newPortSession(false), newPortSession(false)
	defer one.release()
	if !one.reserve() || two.reserve() {
		t.Fatal("only one port may be mapped")
	}
	SetMappingAllowed(false)
	one.release()
	SetMappingAllowed(true)
	if two.reserve() {
		t.Fatal("re-enabled an expired grant")
	}
	if one.ctx.Err() == nil {
		t.Fatal("did not revoke")
	}
}

// No packets leave the test. The pipe's other end represents the local router.
func TestShortPortLease(t *testing.T) {
	for _, mode := range []string{"revoke", "wrong-nonce", "double-nat", "lifetime", "private", "closed"} {
		t.Run(mode, func(t *testing.T) {
			client, router := net.Pipe()
			defer router.Close()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			lease := &portSession{ctx: ctx, cancel: cancel}
			m := mappingRequest{local: netip.MustParseAddrPort("192.168.1.20:54321"), nonce: [12]byte{43, 18}}
			got := make(chan []byte, 1)
			go func() {
				router.SetDeadline(time.Now().Add(2 * time.Second))
				b := make([]byte, 60)
				if _, e := io.ReadFull(router, b); e != nil || b[36] != 17 || binary.BigEndian.Uint32(b[4:]) != 90 || binary.BigEndian.Uint16(b[40:]) != 54321 {
					got <- nil
					return
				}
				b[1] = 129
				ip := netip.MustParseAddr("198.51.100.1").As16()
				if mode == "private" {
					ip = netip.MustParseAddr("10.0.0.2").As16()
				}
				if mode == "wrong-nonce" {
					b[24]++
				}
				if mode == "lifetime" {
					binary.BigEndian.PutUint32(b[4:], 3600)
				}
				copy(b[44:], ip[:])
				binary.BigEndian.PutUint16(b[42:], 41782)
				router.Write(b)
				if _, e := io.ReadFull(router, b); e != nil {
					got <- nil
					return
				}
				got <- b
			}()
			if mode == "closed" {
				cancel()
			}
			verify := lease.begin(m, client)
			if mode == "revoke" || mode == "double-nat" {
				if verify == nil {
					t.Fatal("valid mapping refused")
				}
				port := 41782
				if mode == "double-nat" {
					port++
				}
				verify(&net.UDPAddr{IP: net.ParseIP("198.51.100.1"), Port: port}, nil)
				if mode == "revoke" {
					cancel()
				}
			} else if verify != nil {
				t.Fatal("unverified mapping")
			}
			b := <-got
			if mode == "closed" {
				if b != nil {
					t.Fatal("unexpected mapping after cancellation")
				}
				return
			}
			if len(b) != 60 || binary.BigEndian.Uint32(b[4:]) != 0 || b[24] != 43 || binary.BigEndian.Uint16(b[40:]) != 54321 {
				t.Fatal("missing targeted delete")
			}
		})
	}
}

// Virtual time exercises renewal, a reboot, a changed mapping and a socket
// closing mid-lease without touching a physical router or waiting 45 seconds.
func TestMappingLifecycle(t *testing.T) {
	for _, mode := range []string{"socket", "failure", "reboot", "remap", "normal", "lost-renewal"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				lease := &portSession{ctx: ctx, cancel: cancel}
				m := mappingRequest{local: netip.MustParseAddrPort("192.168.1.5:50001"), nonce: [12]byte{11}}
				c, r := net.Pipe()
				defer r.Close()
				closed := make(chan struct{})
				go func() {
					verify := lease.begin(m, c)
					if verify == nil {
						t.Error("grant failed")
						return
					}
					if mode == "failure" {
						verify(nil, nil)
						return
					}
					verify(&net.UDPAddr{IP: net.ParseIP("198.51.100.4"), Port: 40000}, closed)
					if mode == "socket" {
						close(closed)
					}
				}()
				r.SetDeadline(time.Now().Add(100 * time.Second))
				for i := 0; i < 3; i++ {
					var buf [60]byte
					b := buf[:]
					if _, e := io.ReadFull(r, b); e != nil {
						t.Fatal(e)
					}
					port := 40000
					if mode == "remap" && i > 0 {
						port++
					}
					if binary.BigEndian.Uint32(b[4:]) == 0 {
						want := 2
						if mode == "failure" || mode == "socket" {
							want = 1
						}
						if want != i || int(binary.BigEndian.Uint16(b[42:])) != port {
							t.Fatalf("unexpected deletion %d %x", i, b)
						}
						return
					}
					if mode == "lost-renewal" && i == 1 {
						var retry [60]byte
						if _, err := io.ReadFull(r, retry[:]); err != nil || retry != buf {
							t.Fatalf("bad renewal retry %x %v", retry, err)
						}
					}
					b[1] = 129
					epoch := 500 + 45*i
					if mode == "reboot" && i == 1 {
						epoch = 3
					}
					binary.BigEndian.PutUint32(b[8:], uint32(epoch))
					ip := netip.MustParseAddr("198.51.100.4").As16()
					copy(b[44:], ip[:])
					binary.BigEndian.PutUint16(b[42:], uint16(port))
					if _, e := r.Write(b); e != nil {
						t.Fatal(e)
					}
					if i == 1 && (mode == "normal" || mode == "lost-renewal") {
						synctest.Wait()
						cancel()
					}
				}
				t.Fatal("lease renewed unexpectedly")
			})
		})
	}
}

func TestFirstMappingGrant(t *testing.T) {
	SetMappingAllowed(false)
	defer SetMappingAllowed(false)
	SetInitialMappingAllowed(true)
	SetMappingAllowed(true)
	if newPortSession(true) != nil {
		t.Fatal("implicit first mapping")
	}
	SetInitialMappingAllowed(true)
	first, stale := newPortSession(true), newPortSession(true)
	defer stale.cancel()
	if first == nil || !first.reserve() {
		t.Fatal("missing first lease")
	}
	defer first.release()
	SetInitialMappingAllowed(false)
	if first.ctx.Err() == nil {
		t.Fatal("first lease retained")
	}
	first.release()
	SetInitialMappingAllowed(true)
	if stale.reserve() {
		t.Fatal("stale first grant")
	}
	SetInitialMappingAllowed(false)
	retry := newPortSession(false)
	if retry == nil || !retry.reserve() {
		t.Fatal("lost retry permission")
	}
	defer retry.release()
	defer retry.cancel()
}

func TestHostFirstLeaseSelection(t *testing.T) {
	SetMappingAllowed(false)
	defer SetMappingAllowed(false)
	SetMappingAllowed(true)
	const primary = "stun:gateway.example.invalid:443"
	hint := "\r\n" + trickleAttribute
	check := func(server, offer string, want bool) {
		t.Helper()
		link, err := NewAnswerLink(server, offer)
		if err != nil {
			t.Fatal(err)
		}
		defer link.Close()
		if (link.network.lease != nil) != want {
			t.Fatal("unexpected mapping permission", server, offer)
		}
	}
	check(primary, hint, false)
	check(primary, hint+retryAttribute, true)
	SetInitialMappingAllowed(true)
	check(primary, hint, true)
	check(primary, "", false)
	check("stun:custom.example:443", hint, false)
	SetMappingAllowed(false)
	check(primary, hint, false)
}
