//go:build linux || darwin

package ssdp

import (
	"net"
	"syscall"
)

// configureSocket sets the multicast socket options on Linux and macOS.
//
// SO_REUSEPORT is required here: only one socket per (group, port) receives
// a given datagram, so without it a second listener would never see the
// NOTIFY broadcasts.
func configureSocket(fd uintptr, localIP net.IP) error {
	if err := syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 1); err != nil {
		return err
	}
	// SO_REUSEPORT is not available on every macOS version; a failure here
	// is not fatal because the primary listener usually binds first.
	_ = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, unixReusePort, 1)
	return nil
}
