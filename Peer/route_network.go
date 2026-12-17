package peer

import (
	"errors"
	"net"
	"net/netip"
	"strings"

	"github.com/pion/transport/v5"
)

var (
	errNonMeshDestination = errors.New("not a mesh destination")
	tail6                 = netip.MustParsePrefix("fd7a:115c:a1e0::/48")
	shared4               = netip.MustParsePrefix("100.64.0.0/10")
	service4              = netip.MustParseAddr("100.100.100.100")
	service6              = netip.MustParseAddr("fd7a:115c:a1e0::53")
)

func overlayAddress(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip != service4 && ip != service6 && (tail6.Contains(ip) || shared4.Contains(ip))
}

func interfaceIP(addr net.Addr) netip.Addr {
	var ip net.IP
	switch a := addr.(type) {
	case *net.IPNet:
		ip = a.IP
	case *net.IPAddr:
		ip = a.IP
	}
	v, _ := netip.AddrFromSlice(ip)
	return v.Unmap()
}

// Use the same interface snapshot Pion uses (including anet on Android).
// A carrier's 100.64/10 address alone is not proof of a private mesh.
type routeNet struct {
	lease *portSession
	transport.Net
	*pathPlanner
	interfaces     []*transport.Interface
	overlay        map[netip.Addr]bool
	embedded       map[netip.Addr]bool
	preference     string
	initialPrimary string
}

// Only the locally configured primary may use the shorter retransmit interval.
// Never opt in secondary STUN servers, custom endpoints or full discovery.
func (r *routeNet) ShortSTUNRetry(uri string) bool {
	return r.initialPrimary != "" && uri == r.initialPrimary
}

// Keep family filters for a full retry, but a specific cellular context
// must not accidentally enable contexts 10 through 19 when selecting 1.
func matchesInterface(name, prefix string) bool {
	if strings.HasPrefix(prefix, "pdp_ip") && len(prefix) > len("pdp_ip") {
		return name == prefix
	}
	return strings.HasPrefix(name, prefix)
}

func networkForLink(base transport.Net, prefix string, policy *pathPlanner) (*routeNet, error) {
	all, err := base.Interfaces()
	if err != nil {
		return nil, err
	}
	// The embedded node presents itself as a regular overlay interface.
	extra := tailnetInterface()
	if extra != nil {
		all = append(all, extra)
	}
	r := &routeNet{Net: base, pathPlanner: policy, overlay: make(map[netip.Addr]bool), embedded: make(map[netip.Addr]bool)}
	for _, iface := range all {
		if iface.Flags&net.FlagUp == 0 || !matchesInterface(iface.Name, prefix) {
			continue
		}
		name := strings.ToLower(iface.Name)
		if strings.HasPrefix(name, "awdl") || strings.HasPrefix(name, "llw") {
			continue
		}
		named := name == "tailscale" || name == "tailscale0"
		appleTunnel := strings.HasPrefix(name, "utun")
		if !named && !appleTunnel && !strings.HasPrefix(name, "tun") {
			r.interfaces = append(r.interfaces, iface)
			continue
		}
		addrs, _ := iface.Addrs()
		mesh := named
		for _, addr := range addrs {
			ip := interfaceIP(addr)
			if tail6.Contains(ip) && overlayAddress(ip) {
				mesh = true
			}
		}
		if !mesh {
			// Preserve existing Android VPN and explicit diagnostic bindings.
			if !appleTunnel || prefix != "" {
				r.interfaces = append(r.interfaces, iface)
			}
			continue
		}
		filtered := transport.NewInterface(iface.Interface)
		for _, addr := range addrs {
			ip := interfaceIP(addr)
			if overlayAddress(ip) {
				filtered.AddAddress(addr)
				if iface == extra {
					// Only these addresses belong to the in-process tsnet node.
					// A system Tailscale interface keeps its own OS socket.
					r.embedded[ip] = true
				}
				r.overlay[ip] = true
			}
		}
		if addresses, _ := filtered.Addrs(); len(addresses) > 0 {
			r.interfaces = append(r.interfaces, filtered)
		}
	}
	return r, nil
}

func (r *routeNet) Interfaces() ([]*transport.Interface, error) { return r.interfaces, nil }

// Do not send public STUN discovery or ordinary LAN probes from a mesh address,
// unless the embedded node has an accepted subnet route or an exit node for it.
type meshSocket struct {
	transport.UDPConn
	node *tailnetNode
}

func (c meshSocket) WriteTo(b []byte, dst net.Addr) (int, error) {
	u, ok := dst.(*net.UDPAddr)
	if !ok {
		return 0, errNonMeshDestination
	}
	ip := u.AddrPort().Addr()
	if !overlayAddress(ip) && (c.node == nil || !c.node.allowsDestination(ip)) {
		return 0, errNonMeshDestination
	}
	return c.UDPConn.WriteTo(b, dst)
}

func (r *routeNet) ListenUDP(network string, addr *net.UDPAddr) (transport.UDPConn, error) {
	var embedded bool
	if addr != nil {
		if ip, ok := netip.AddrFromSlice(addr.IP); ok {
			embedded = r.embedded[ip.Unmap()]
		}
	}
	if embedded {
		// Never fall back to an OS socket for a synthetic overlay address.
		node := currentTailnet()
		if node == nil {
			return nil, errTailnetUnavailable
		}
		c, e := node.listenUDP(network, addr)
		if e != nil {
			return nil, e
		}
		embeddedNode, _ := node.(*tailnetNode)
		return meshSocket{UDPConn: c, node: embeddedNode}, nil
	}
	// System Tailscale, managed VPNs and ordinary interfaces stay on OS sockets.
	c, e := r.Net.ListenUDP(network, addr)
	return c, e
}

// Classify only from interfaces we discovered locally. A remote address in
// carrier space cannot turn an ordinary connection into a Tailscale path.
func (r *routeNet) PreferredICE(local, remote string) bool {
	if len(r.overlay) == 0 || (r.preference != "native" && r.preference != "tailscale") {
		return false
	}
	ip, err := netip.ParseAddr(local)
	if err != nil {
		return false
	}
	if !r.overlay[ip.Unmap()] {
		return r.preference == "native"
	}
	dst, err := netip.ParseAddr(remote)
	if err != nil || r.preference != "tailscale" {
		return false
	}
	if overlayAddress(dst) {
		return true
	}
	if node, ok := currentTailnet().(*tailnetNode); ok && node != nil && node.allowsDestination(dst) {
		return true
	}
	return false
}
