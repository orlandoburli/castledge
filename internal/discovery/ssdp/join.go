package ssdp

import (
	"net"

	"golang.org/x/net/ipv4"
)

// joinGroup joins the SSDP multicast group on the interface that owns the
// given local address.
//
// The membership request must name the interface explicitly. Windows does
// not reliably infer it, and a multi-homed machine that joins on the wrong
// interface receives nothing.
//
// The reuse options are set before bind, which the platforms require, and
// the membership is joined afterwards, because the group request needs a
// bound socket.
func joinGroup(conn *net.UDPConn, localIP net.IP) error {
	if localIP == nil || localIP.IsLoopback() {
		// Loopback has no meaningful multicast membership.
		return nil
	}

	ifi, err := interfaceFor(localIP)
	if err != nil {
		return err
	}

	p := ipv4.NewPacketConn(conn)
	if err := p.JoinGroup(ifi, &net.UDPAddr{IP: net.IPv4(239, 255, 255, 250)}); err != nil {
		return err
	}
	// Leave the group when the connection is closed. The packet
	// connection is not closed separately, so this relies on the
	// underlying socket being closed.
	return nil
}

// setMulticastOutbound points outgoing multicast traffic at a specific
// interface.
//
// Without this, a multi-homed machine sends its M-SEARCH out of the default
// interface, which is often the wrong one — a VPN, a virtual adapter, or a
// Docker bridge. The TV never sees the probe.
func setMulticastOutbound(conn *net.UDPConn, localIP net.IP) error {
	if localIP == nil || localIP.IsLoopback() {
		return nil
	}

	ifi, err := interfaceFor(localIP)
	if err != nil {
		return err
	}

	p := ipv4.NewPacketConn(conn)
	if err := p.SetMulticastInterface(ifi); err != nil {
		return err
	}
	return p.SetMulticastTTL(2)
}

// interfaceFor returns the network interface that owns the given address.
func interfaceFor(localIP net.IP) (*net.Interface, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	for i := range ifaces {
		addrs, err := ifaces[i].Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipnet, ok := a.(*net.IPNet)
			if ok && ipnet.IP.Equal(localIP) {
				return &ifaces[i], nil
			}
		}
	}
	return nil, &net.AddrError{Err: "no interface for " + localIP.String(), Addr: localIP.String()}
}
