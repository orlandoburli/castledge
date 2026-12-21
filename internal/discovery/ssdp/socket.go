package ssdp

import (
	"net"
)

// setMulticastInterface configures the socket for multicast reception.
//
// The reuse options must be set before the socket is bound, which the
// platforms require for multiple listeners to coexist.
func setMulticastInterface(conn *net.UDPConn, localIP net.IP) error {
	raw, err := conn.SyscallConn()
	if err != nil {
		return err
	}
	var serr error
	err = raw.Control(func(fd uintptr) {
		serr = configureSocket(fd, localIP)
	})
	if err != nil {
		return err
	}
	return serr
}
