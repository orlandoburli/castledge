//go:build windows

package testsim

import (
	"fmt"
	"net"
	"syscall"
)

// setReuseOptions lets the SSDP socket share UDP 1900 with the sender under
// test. Windows has no SO_REUSEPORT; SO_REUSEADDR is the equivalent there, and
// it is what allows a second listener on the same group and port to coexist —
// see docs/PROTOCOLS.md §2.1.1.
func setReuseOptions(fd uintptr) error {
	if err := syscall.SetsockoptInt(syscall.Handle(fd), syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 1); err != nil {
		return fmt.Errorf("set SO_REUSEADDR: %w", err)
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
	if err := syscall.SetsockoptIPMreq(syscall.Handle(fd), syscall.IPPROTO_IP, syscall.IP_ADD_MEMBERSHIP, mreq); err != nil {
		return fmt.Errorf("join %s on %s: %w", group4, iface4, err)
	}
	return nil
}
