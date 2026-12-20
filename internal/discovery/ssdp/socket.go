package ssdp

import (
	"net"
)

// joinGroup joins the SSDP multicast group on the interface that owns the
// given local address.
//
// On Windows, multicast datagrams are delivered to every socket bound to the
// group and port on an interface, so SO_REUSEADDR is what allows a second
// listener to coexist. On Linux and macOS only one socket per (group, port)
// receives each datagram, so SO_REUSEPORT is needed instead.
//
// The socket options are set before bind, which the platforms require.
func joinGroup(conn *net.UDPConn, localIP net.IP) error {
	// The group membership is joined on the interface whose address is
	// localIP. Using the interface address rather than a name keeps this
	// portable without a name lookup.
	return setMulticastInterface(conn, localIP)
}

// setMulticastInterface configures the socket for multicast reception.
//
// The implementation is deliberately minimal: it sets the reuse options
// before the socket is bound, which is what the platforms require for
// multiple listeners to coexist.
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
