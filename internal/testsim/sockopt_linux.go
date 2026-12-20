//go:build linux

package testsim

import (
	"fmt"
	"net"
	"syscall"
)

// soReusePort is SO_REUSEPORT. The standard library's syscall package does not
// export it for linux/amd64, so the constant is spelled out here (0xf on every
// Linux architecture). x/sys/unix would provide it, but this package is
// standard-library only.
const soReusePort = 0xf

// setReuseOptions lets the SSDP socket share UDP 1900 with the sender under
// test. On Linux only one socket per (group, port) receives a datagram unless
// SO_REUSEPORT is set, so without this a co-located listener would silently
// lose discovery traffic — see docs/PROTOCOLS.md §2.1.1.
func setReuseOptions(fd uintptr) error {
	if err := syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 1); err != nil {
		return fmt.Errorf("set SO_REUSEADDR: %w", err)
	}
	if err := syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, soReusePort, 1); err != nil {
		return fmt.Errorf("set SO_REUSEPORT: %w", err)
	}
	return nil
}

// joinMulticastGroup adds an IP_ADD_MEMBERSHIP for group on the interface
// address iface. The emulator needs this to see M-SEARCH datagrams that the
// sender sends to 239.255.255.250 rather than to a unicast address.
func joinMulticastGroup(fd uintptr, group, iface net.IP) error {
	group4 := group.To4()
	iface4 := iface.To4()
	if group4 == nil || iface4 == nil {
		return fmt.Errorf("multicast join requires IPv4 addresses, got group=%v iface=%v", group, iface)
	}
	mreq := &syscall.IPMreq{}
	copy(mreq.Multiaddr[:], group4)
	copy(mreq.Interface[:], iface4)
	if err := syscall.SetsockoptIPMreq(int(fd), syscall.IPPROTO_IP, syscall.IP_ADD_MEMBERSHIP, mreq); err != nil {
		return fmt.Errorf("join %s on %s: %w", group4, iface4, err)
	}
	return nil
}
