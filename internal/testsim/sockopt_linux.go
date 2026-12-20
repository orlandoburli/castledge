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

// setMulticastInterface selects the outgoing interface for multicast sends.
// The net package no longer exposes this on UDPConn, so the socket option is
// set directly.
func setMulticastInterface(fd uintptr, ip net.IP) error {
	ip4 := ip.To4()
	if ip4 == nil {
		return fmt.Errorf("multicast interface requires an IPv4 address, got %v", ip)
	}
	var addr [4]byte
	copy(addr[:], ip4)
	if err := syscall.SetsockoptInet4Addr(int(fd), syscall.IPPROTO_IP, syscall.IP_MULTICAST_IF, addr); err != nil {
		return fmt.Errorf("set IP_MULTICAST_IF to %s: %w", ip4, err)
	}
	return nil
}

// setMulticastTTL sets the multicast hop limit.
func setMulticastTTL(fd uintptr, ttl int) error {
	if err := syscall.SetsockoptInt(int(fd), syscall.IPPROTO_IP, syscall.IP_MULTICAST_TTL, ttl); err != nil {
		return fmt.Errorf("set IP_MULTICAST_TTL to %d: %w", ttl, err)
	}
	return nil
}

// setMulticastLoopback controls whether multicast the emulator sends is
// delivered back to local sockets. It must stay enabled: the sender under
// test runs on the same host.
func setMulticastLoopback(fd uintptr, enabled bool) error {
	value := 0
	if enabled {
		value = 1
	}
	if err := syscall.SetsockoptInt(int(fd), syscall.IPPROTO_IP, syscall.IP_MULTICAST_LOOP, value); err != nil {
		return fmt.Errorf("set IP_MULTICAST_LOOP to %d: %w", value, err)
	}
	return nil
}
