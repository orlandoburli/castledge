//go:build linux || darwin

package ssdp

import (
	"net"
	"syscall"
)

// configureSocket sets the multicast socket options on Linux and macOS.
//
// SO_REUSEPORT is required, not merely SO_REUSEADDR: only one socket per
// (group, port) receives a given datagram, so without it a second listener
// would never see the NOTIFY broadcasts.
//
// This matters in practice. The CLI's control commands start their own
// instance, and a second instance cannot bind UDP 1900 unless the first
// one's socket is shared. With SO_REUSEPORT both instances receive every
// datagram.
//
// The failure here is not fatal: if the option is unavailable the listener
// still works, it just cannot coexist with another instance.
func configureSocket(fd uintptr, localIP net.IP) error {
	if err := syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 1); err != nil {
		return err
	}
	// SO_REUSEPORT is not available on every macOS version; a failure here
	// is not fatal because the primary listener usually binds first.
	_ = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, unixReusePort, 1)
	return nil
}
