//go:build windows

package ssdp

import (
	"net"
	"syscall"
)

// configureSocket sets the multicast socket options on Windows.
//
// Windows delivers a multicast datagram to every socket bound to the group
// and port on an interface, so SO_REUSEADDR is what allows a second listener
// to coexist with the first.
//
// This matters on Windows specifically because the OS ships an SSDP
// Discovery Service that binds UDP 1900 and drains the NOTIFY messages that
// Samsung TVs depend on. Setting SO_REUSEADDR lets StreamCast's own socket
// receive them too.
//
// The options must be set before bind, which the platforms require, so this
// runs against the raw descriptor.
func configureSocket(fd uintptr, localIP net.IP) error {
	handle := syscall.Handle(fd)
	return syscall.SetsockoptInt(handle, syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 1)
}
