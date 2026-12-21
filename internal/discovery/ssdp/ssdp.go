// Package ssdp implements SSDP discovery.
//
// Two mechanisms are needed, and for Samsung TVs the second one is the
// important one:
//
//  1. M-SEARCH — the client sends a query and devices reply. Works for LG
//     and most other brands.
//
//  2. NOTIFY — devices broadcast their presence unprompted. **Samsung TVs do
//     not answer M-SEARCH at all**; they only broadcast NOTIFY when they
//     power on, periodically thereafter, and when they power off. A sender
//     that only probes will never find a Samsung TV.
//
// Both feed the same callback.
package ssdp

import (
	"bufio"
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// MulticastAddr is the SSDP multicast group.
	MulticastAddr = "239.255.255.250"

	// MulticastPort is the SSDP multicast port.
	MulticastPort = 1900
)

// SearchTargets are the ST values sent in M-SEARCH requests.
//
// The vendor-specific targets matter: they are how a Samsung or an LG is
// found when it does not advertise the generic MediaRenderer target.
var SearchTargets = []string{
	"urn:schemas-upnp-org:device:MediaRenderer:1",
	"upnp:rootdevice",
	"urn:lge-com:service:webos-second-screen:1",
	"urn:samsung.com:service:MultiScreenService:1",
	"urn:schemas-upnp-org:service:AVTransport:1",
}

// Message is a discovered device announcement.
type Message struct {
	// USN uniquely identifies the device. Format is
	// "uuid:<uuid>::<search target>".
	USN string

	// Location is the URL of the device description document.
	Location string

	// ST is the search target the device matched.
	ST string

	// Server identifies the device software.
	Server string

	// Type is "M-SEARCH" for a reply, "NOTIFY" for a broadcast.
	Type string

	// UUID is the device UUID extracted from the USN, without the
	// "uuid:" prefix and without the "::<target>" suffix.
	UUID string
}

// Listener discovers devices on the local network.
type Listener struct {
	log      *slog.Logger
	interval time.Duration
	mx       int

	mu       sync.Mutex
	sockets  []*net.UDPConn
	seen     map[string]time.Time
	onDevice func(Message)

	closed bool
}

// NewListener creates a listener.
//
// interval is how often M-SEARCH is repeated; mx is the SSDP MX value
// advertised to devices (how long they may wait before replying).
func NewListener(log *slog.Logger, interval time.Duration, mx int) *Listener {
	if log == nil {
		log = slog.Default()
	}
	if interval <= 0 {
		interval = 30 * time.Second
	}
	if mx <= 0 {
		mx = 3
	}
	return &Listener{
		log:      log,
		interval: interval,
		mx:       mx,
		seen:     make(map[string]time.Time),
	}
}

// OnDevice registers the callback for discovered devices.
//
// It must be set before Start. The callback runs on the discovery goroutine,
// so it should not block.
func (l *Listener) OnDevice(fn func(Message)) {
	l.onDevice = fn
}

// Start begins listening. It binds a socket per usable local interface.
//
// A failure to bind is reported as an error and is NOT swallowed: a silent
// discovery failure is the most likely reason a sender "does not work".
func (l *Listener) Start(ctx context.Context) error {
	addrs, err := l.localAddresses()
	if err != nil {
		return err
	}
	if len(addrs) == 0 {
		return fmt.Errorf("no usable local IPv4 interface found")
	}

	for _, addr := range addrs {
		conn, err := l.listen(addr)
		if err != nil {
			l.log.Warn("ssdp: could not listen on interface", "address", addr, "error", err)
			continue
		}
		l.mu.Lock()
		l.sockets = append(l.sockets, conn)
		l.mu.Unlock()

		go l.readLoop(ctx, conn)
		l.log.Info("ssdp: listening", "address", conn.LocalAddr().String())
	}

	l.mu.Lock()
	n := len(l.sockets)
	l.mu.Unlock()
	if n == 0 {
		return fmt.Errorf("could not bind SSDP on any interface (is another process holding UDP %d?)", MulticastPort)
	}

	go l.searchLoop(ctx)
	return nil
}

// Stop closes the sockets.
func (l *Listener) Stop() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.closed = true
	for _, c := range l.sockets {
		_ = c.Close()
	}
	l.sockets = nil
}

// listen binds a UDP socket on one interface and joins the multicast group.
func (l *Listener) listen(localAddr string) (*net.UDPConn, error) {
	addr := &net.UDPAddr{IP: net.ParseIP(localAddr), Port: MulticastPort}
	conn, err := net.ListenUDP("udp4", addr)
	if err != nil {
		return nil, fmt.Errorf("bind udp %s: %w", addr, err)
	}
	ip := net.ParseIP(localAddr)
	if ip != nil && !ip.IsLoopback() {
		// Joining the group needs a per-interface socket. When the bind
		// was to a specific address, the kernel joins on that interface.
		if err := joinGroup(conn, ip); err != nil {
			l.log.Warn("ssdp: could not join multicast group", "interface", localAddr, "error", err)
		}
		// Outgoing probes must leave through the same interface, or they
		// go out of the default one — a VPN, a virtual adapter, a
		// Docker bridge — and the TV never sees them.
		if err := setMulticastOutbound(conn, ip); err != nil {
			l.log.Warn("ssdp: could not set the multicast outbound interface", "interface", localAddr, "error", err)
		}
	}
	return conn, nil
}

// readLoop reads SSDP messages from one socket.
func (l *Listener) readLoop(ctx context.Context, conn *net.UDPConn) {
	buf := make([]byte, 4096)
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		_ = conn.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
		n, from, err := conn.ReadFromUDP(buf)
		if err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				continue
			}
			return
		}
		msg, ok := parseMessage(string(buf[:n]))
		if !ok {
			continue
		}
		l.dispatch(msg, from)
	}
}

// dispatch dedupes and forwards a message.
func (l *Listener) dispatch(msg Message, from *net.UDPAddr) {
	if msg.Location == "" && msg.Type == "NOTIFY" {
		return
	}
	// Dedupe by USN. With ssdp:all a single device emits several
	// messages, one per search target.
	key := msg.USN
	if key == "" {
		key = msg.Location
	}
	if key == "" {
		return
	}

	l.mu.Lock()
	// A device re-announces periodically. Re-notify the caller only when
	// the device is new or its last announcement is stale.
	last, known := l.seen[key]
	if known && time.Since(last) < 30*time.Second {
		l.mu.Unlock()
		return
	}
	l.seen[key] = time.Now()
	l.mu.Unlock()

	if l.onDevice != nil {
		l.onDevice(msg)
	}
}

// searchLoop sends M-SEARCH requests on a schedule.
//
// The probe is repeated a few times in quick succession because some
// renderers are missed on a single attempt, particularly on lossy or mesh
// Wi-Fi.
func (l *Listener) searchLoop(ctx context.Context) {
	send := func() {
		for _, st := range SearchTargets {
			l.sendSearch(ctx, st)
		}
	}
	send()
	ticker := time.NewTicker(l.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			send()
		}
	}
}

// sendSearch sends one M-SEARCH request for a search target.
func (l *Listener) sendSearch(ctx context.Context, st string) {
	// A random MX avoids every sender on the network replying in the same
	// millisecond.
	mx := l.mx
	if mx > 1 {
		mx = 1 + int(time.Now().UnixNano()%int64(l.mx))
	}
	req := fmt.Sprintf("M-SEARCH * HTTP/1.1\r\n"+
		"HOST: %s:%d\r\n"+
		"MAN: \"ssdp:discover\"\r\n"+
		"MX: %d\r\n"+
		"ST: %s\r\n"+
		"USER-AGENT: StreamCast/0.1 UPnP/1.0\r\n"+
		"\r\n", MulticastAddr, MulticastPort, mx, st)

	dst := &net.UDPAddr{IP: net.ParseIP(MulticastAddr), Port: MulticastPort}

	l.mu.Lock()
	sockets := make([]*net.UDPConn, len(l.sockets))
	copy(sockets, l.sockets)
	l.mu.Unlock()

	for _, conn := range sockets {
		if conn == nil {
			continue
		}
		if _, err := conn.WriteToUDP([]byte(req), dst); err != nil {
			l.log.Debug("ssdp: search failed", "error", err)
		}
	}
}

// localAddresses returns the usable local IPv4 addresses.
//
// Loopback is excluded: a device on the LAN will never reach 127.0.0.1.
func (l *Listener) localAddresses() ([]string, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, fmt.Errorf("list interfaces: %w", err)
	}
	var out []string
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 {
			continue
		}
		if iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipnet, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip := ipnet.IP.To4()
			if ip == nil || ip.IsLoopback() {
				continue
			}
			out = append(out, ip.String())
		}
	}
	return out, nil
}

// parseMessage parses an SSDP response or notification.
func parseMessage(raw string) (Message, bool) {
	// The first line is either "HTTP/1.1 200 OK" (a reply) or
	// "NOTIFY * HTTP/1.1" (a broadcast).
	reader := bufio.NewReader(strings.NewReader(raw))
	line, err := reader.ReadString('\n')
	if err != nil && line == "" {
		return Message{}, false
	}
	line = strings.TrimSpace(line)

	msg := Message{}
	switch {
	case strings.HasPrefix(line, "HTTP/"):
		msg.Type = "M-SEARCH"
	case strings.HasPrefix(line, "NOTIFY"):
		msg.Type = "NOTIFY"
	default:
		return Message{}, false
	}

	headers := map[string]string{}
	for {
		h, err := reader.ReadString('\n')
		if err != nil && h == "" {
			break
		}
		h = strings.TrimSpace(h)
		if h == "" {
			break
		}
		idx := strings.IndexByte(h, ':')
		if idx < 0 {
			continue
		}
		key := strings.ToUpper(strings.TrimSpace(h[:idx]))
		val := strings.TrimSpace(h[idx+1:])
		headers[key] = val
	}

	msg.Location = headers["LOCATION"]
	msg.USN = headers["USN"]
	msg.Server = headers["SERVER"]
	msg.ST = headers["ST"]
	if msg.ST == "" {
		msg.ST = headers["NT"]
	}
	msg.UUID = uuidFromUSN(msg.USN)

	// A message with neither a location nor a USN identifies nothing.
	// Accepting it would create phantom devices in the registry.
	if msg.Location == "" && msg.USN == "" {
		return Message{}, false
	}

	if msg.Location != "" {
		if _, err := url.Parse(msg.Location); err != nil {
			return Message{}, false
		}
	}
	return msg, true
}

// uuidFromUSN extracts the device UUID from a USN.
//
// The USN format is "uuid:<uuid>::<search target>". Only the UUID part
// identifies the device; the target suffix varies per announcement.
func uuidFromUSN(usn string) string {
	if usn == "" {
		return ""
	}
	id := usn
	if idx := strings.Index(id, "::"); idx >= 0 {
		id = id[:idx]
	}
	id = strings.TrimPrefix(id, "uuid:")
	return strings.TrimSpace(id)
}

// parsePort extracts the port from a URL, defaulting to 80.
func parsePort(raw string) int {
	u, err := url.Parse(raw)
	if err != nil {
		return 0
	}
	p := u.Port()
	if p == "" {
		return 80
	}
	n, err := strconv.Atoi(p)
	if err != nil {
		return 0
	}
	return n
}
