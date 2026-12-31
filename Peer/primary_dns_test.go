package peer

import (
	"github.com/pion/transport/v5"
	"net"
	"testing"
)

type discoveryResolver struct {
	transport.Net
	err       error
	calls     []string
	synthetic bool
}

func (r *discoveryResolver) ResolveUDPAddr(network, addr string) (*net.UDPAddr, error) {
	r.calls = append(r.calls, network+"/"+addr)
	if addr == primaryIPv4 {
		return &net.UDPAddr{IP: net.ParseIP("192.0.2.4"), Port: 443}, nil
	}
	if r.synthetic {
		return &net.UDPAddr{IP: net.ParseIP("198.18.1.10"), Port: 443}, nil
	}
	if r.err != nil {
		return nil, r.err
	}
	return &net.UDPAddr{IP: net.ParseIP("192.0.2.9"), Port: 443}, nil
}
func TestDiscoveryDNSFallback(t *testing.T) {
	transient := &net.DNSError{IsTemporary: true}
	for _, c := range []struct {
		family, addr string
		err          error
		fallback     bool
	}{
		{"udp4", primaryDNS, nil, false},
		{"udp4", primaryDNS, transient, true},

		{"udp4", primaryDNS, &net.DNSError{IsNotFound: true, IsTemporary: true}, false},
		{"udp6", primaryDNS, transient, false},
		{"udp4", "custom.example:443", transient, false},
		{"udp4", "gateway.example.invalid:3478", transient, false},
	} {
		base := &discoveryResolver{err: c.err}
		n := routeNet{Net: base, primary: "stun:" + primaryDNS}
		addr, err := n.ResolveUDPAddr(c.family, c.addr)
		if c.fallback {
			if err != nil || addr.String() != "192.0.2.4:443" || len(base.calls) != 2 || base.calls[1] != "udp4/"+primaryIPv4 {
				t.Fatal(c, base.calls, err)
			}
		} else if len(base.calls) != 1 || err != c.err {
			t.Fatal(c, base.calls, err)
		}
	}
}

func TestDiscoveryPerLinkOnly(t *testing.T) {
	base := &discoveryResolver{}
	for range 2 {
		n := &routeNet{Net: base, primary: "stun:" + primaryDNS}
		for range 6 {
			a, err := n.ResolveUDPAddr("udp4", primaryDNS)
			if err != nil || a.String() != "192.0.2.9:443" {
				t.Fatal(a, err)
			}
			a.IP[15] = 8
		}
	}
	if len(base.calls) != 2 {
		t.Fatal(base.calls)
	}
}

func TestSyntheticDiscoveryAddress(t *testing.T) {
	for _, name := range []string{primaryDNS, "custom.example:443"} {
		base := &discoveryResolver{synthetic: true}
		r := routeNet{Net: base, primary: "stun:" + primaryDNS}
		addr, err := r.ResolveUDPAddr("udp4", name)
		if err != nil || (addr.String() == "192.0.2.4:443") != (name == primaryDNS) {
			t.Fatal(name, addr, err)
		}
	}
}
