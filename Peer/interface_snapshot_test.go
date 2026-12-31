package peer

import (
	"testing"

	"github.com/pion/transport/v5"
)

func TestRepeatedInterfaceSnapshot(t *testing.T) {
	for _, name := range []string{"en0", "Ethernet", "rmnet_data1", "pdp_ip0"} {
		t.Run(name, func(t *testing.T) {
			a := labInterface(name, "192.168.1.2", "192.168.1.2")
			b := labInterface(name, "192.168.1.2", "2001:db8::1", "2001:db8::2")
			c := labInterface(name+"1", "192.168.1.2")
			base := pathLab{ifs: []*transport.Interface{a, b, c}}
			for _, prefix := range []string{"", "=" + name} {
				n, e := networkForLink(base, prefix, newPathPlanner())
				if e != nil {
					t.Fatal(e)
				}
				want := 2
				if prefix != "" {
					want = 1
				}
				if len(n.interfaces) != want {
					t.Fatalf("scope %q: got %d adapters, want %d", prefix, len(n.interfaces), want)
				}
				addrs, _ := n.interfaces[0].Addrs()
				if len(addrs) != 3 || interfaceIP(addrs[0]).String() != "192.168.1.2" || interfaceIP(addrs[1]).String() != "2001:db8::1" || interfaceIP(addrs[2]).String() != "2001:db8::2" {
					t.Fatal(addrs)
				}
				if original, _ := a.Addrs(); len(original) != 2 {
					t.Fatal("mutated system snapshot")
				}
			}
		})
	}
}

func TestSplitTunnelSnapshot(t *testing.T) {
	base := pathLab{ifs: []*transport.Interface{
		labInterface("utun2", "100.66.1.1", "10.1.1.1"),
		labInterface("utun2", "fd7a:115c:a1e0::1"),
	}}
	n, e := networkForLink(base, "", newPathPlanner())
	if e != nil || len(n.overlay) != 2 || len(n.interfaces) != 1 {
		t.Fatal("split mesh addresses", e, len(n.overlay))
	}
	a, _ := n.interfaces[0].Addrs()
	if len(a) != 2 {
		t.Fatal(a)
	}
}
