//go:build android

package peer

import (
	"net"

	"github.com/wlynxg/anet"
	"tailscale.com/net/netmon"
)

// Android 11+ blocks the netlink dump used by Go's net.Interfaces for apps.
// tsnet's netmon supports a platform interface getter for this case; feed it
// through anet, the same path Pion's stdnet uses.
func init() {
	anet.SetAndroidVersion(11)
	netmon.RegisterInterfaceGetter(androidNetInterfaces)
}

func androidNetInterfaces() ([]netmon.Interface, error) {
	ifs, err := anet.Interfaces()
	if err != nil {
		return nil, err
	}
	out := make([]netmon.Interface, 0, len(ifs))
	for i := range ifs {
		iface := ifs[i]
		addrs, err := anet.InterfaceAddrsByInterface(&iface)
		if err != nil {
			return nil, err
		}
		alt := make([]net.Addr, 0, len(addrs))
		for _, addr := range addrs {
			if ipnet, ok := addr.(*net.IPNet); ok {
				alt = append(alt, ipnet)
			}
		}
		out = append(out, netmon.Interface{Interface: &iface, AltAddrs: alt})
	}
	return out, nil
}
