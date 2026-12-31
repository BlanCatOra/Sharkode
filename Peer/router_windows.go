package peer

import (
	"encoding/binary"
	"golang.org/x/sys/windows"
	"net"
	"net/netip"
	"unsafe"
)

func defaultRouter(ip netip.Addr) netip.Addr {
	get := windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetBestRoute")
	if get.Find() != nil {
		return netip.Addr{}
	}
	var row [14]uint32 // MIB_IPFORWARDROW
	// Query the actual discovery destination, not 0.0.0.0. On
	// multi-homed machines only the owning NIC may claim the single lease.
	if !ip.Is4() {
		return netip.Addr{}
	}
	dst := netip.MustParseAddrPort(primaryIPv4).Addr().As4()
	result, _, _ := get.Call(uintptr(binary.LittleEndian.Uint32(dst[:])), 0, uintptr(unsafe.Pointer(&row)))
	if result != 0 || row[0] != 0 || row[1] != 0 {
		return netip.Addr{}
	}
	nic, e := net.InterfaceByIndex(int(row[2]))
	if e != nil || nic.Flags&net.FlagUp == 0 || nic.Flags&(net.FlagPointToPoint|net.FlagLoopback) != 0 {
		return netip.Addr{}
	}
	addresses, e := nic.Addrs()
	if e != nil || !ownsLocalAddress(addresses, ip) {
		return netip.Addr{}
	}
	var addr [4]byte
	binary.LittleEndian.PutUint32(addr[:], row[3])
	return netip.AddrFrom4(addr)
}
