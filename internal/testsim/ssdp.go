package testsim

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"syscall"
	"time"
)

const (
	// ssdpMulticastGroup is the SSDP group every UPnP device uses.
	ssdpMulticastGroup = "239.255.255.250"

	// ssdpPort is the fixed SSDP port.
	ssdpPort = 1900

	// ssdpDefaultTarget is where NOTIFY advertisements are sent by default.
	ssdpDefaultTarget = "239.255.255.250:1900"

	// samsungServerHeader is the SERVER header Samsung firmware sends. Senders
	// fingerprint devices on it, so the emulator must not advertise something
	// generic (docs/PROTOCOLS.md §2.1).
	samsungServerHeader = "SHP, UPnP/1.0, Samsung UPnP SDK/1.0"

	ssdpCacheControl = "max-age=1800"
	ssdpBootID       = "1"
	ssdpConfigID     = "1"

	// ssdpTTL is the multicast TTL UPnP recommends for SSDP.
	ssdpTTL = 4

	// upnpRootDevice is the root-device search target.
	upnpRootDevice = "upnp:rootdevice"
)

// errUnsupportedPlatform is returned by the socket-option helpers on
// platforms where they are not implemented. The emulator degrades to a
// unicast-only SSDP responder plus a NOTIFY broadcaster, and the condition is
// reported through Warnings() rather than swallowed — a silent socket-setup
// failure is the classic "discovery just doesn't work" bug
// (docs/PROTOCOLS.md §2.1.4).
var errUnsupportedPlatform = errors.New("testsim: socket options are not implemented on this platform")

// ssdpTarget is one advertised notification type and its matching USN.
type ssdpTarget struct {
	NT  string
	USN string
}

// ssdpMessage is a decoded SSDP datagram. SSDP is HTTP-shaped but not HTTP:
// header names are case-insensitive and the body is always empty.
type ssdpMessage struct {
	StartLine string
	Headers   map[string]string
}

// parseSSDPMessage decodes an SSDP datagram.
func parseSSDPMessage(b []byte) (ssdpMessage, error) {
	msg := ssdpMessage{Headers: make(map[string]string)}

	text := strings.ReplaceAll(string(b), "\r\n", "\n")
	lines := strings.Split(text, "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) == "" {
		return msg, fmt.Errorf("empty SSDP datagram")
	}
	msg.StartLine = strings.TrimSpace(lines[0])

	for _, line := range lines[1:] {
		if strings.TrimSpace(line) == "" {
			break // end of headers
		}
		idx := strings.Index(line, ":")
		if idx < 0 {
			continue
		}
		key := strings.ToUpper(strings.TrimSpace(line[:idx]))
		msg.Headers[key] = strings.TrimSpace(line[idx+1:])
	}
	return msg, nil
}

// isMSearch reports whether the datagram is an M-SEARCH request.
func (m ssdpMessage) isMSearch() bool {
	return strings.HasPrefix(strings.ToUpper(m.StartLine), "M-SEARCH ")
}

// startSSDP binds the SSDP socket, joins the multicast group and starts the
// read and advertise loops.
func (e *Emulator) startSSDP() error {
	lc := net.ListenConfig{
		Control: func(network, address string, rc syscall.RawConn) error {
			err := applySocketOption(rc, setReuseOptions)
			if err == nil {
				return nil
			}
			if errors.Is(err, errUnsupportedPlatform) {
				// Keep going: the socket still works, it just cannot share
				// the port with a co-located listener.
				e.addWarning("ssdp: " + err.Error())
				return nil
			}
			return err
		},
	}

	pc, err := lc.ListenPacket(e.ctx, "udp4", e.cfg.SSDPAddress)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", e.cfg.SSDPAddress, err)
	}
	conn, ok := pc.(*net.UDPConn)
	if !ok {
		_ = pc.Close()
		return fmt.Errorf("ssdp: unexpected socket type %T", pc)
	}

	e.mu.Lock()
	e.ssdpConn = conn
	e.ssdpAddr = conn.LocalAddr().String()
	e.mu.Unlock()

	e.joinSSDPGroups(conn)

	e.wg.Add(2)
	go func() {
		defer e.wg.Done()
		e.ssdpReadLoop(conn)
	}()
	go func() {
		defer e.wg.Done()
		e.ssdpNotifyLoop()
	}()

	// A TV announces itself when it powers on; the sender's primary
	// discovery path for Samsung is exactly this NOTIFY
	// (docs/PROTOCOLS.md §2.1.1).
	if err := e.sendNotify(ntsAlive); err != nil {
		e.addWarning("ssdp: initial NOTIFY failed: " + err.Error())
	}

	return nil
}

// applySocketOption runs fn against the raw socket descriptor.
func applySocketOption(rc syscall.RawConn, fn func(fd uintptr) error) error {
	var sockErr error
	if err := rc.Control(func(fd uintptr) { sockErr = fn(fd) }); err != nil {
		return err
	}
	return sockErr
}

// multicastCandidates lists the IPv4 addresses worth joining or sending on.
//
// Loopback is always included even when it does not advertise FlagMulticast:
// macOS's lo0 does not, and a localhost-only test would otherwise never see a
// multicast M-SEARCH.
func multicastCandidates() []net.IP {
	var out []net.IP

	ifaces, err := net.Interfaces()
	if err != nil {
		return []net.IP{net.IPv4(127, 0, 0, 1)}
	}

	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 {
			continue
		}
		if iface.Flags&net.FlagMulticast == 0 && iface.Flags&net.FlagLoopback == 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ipNet, ok := addr.(*net.IPNet)
			if !ok {
				continue
			}
			if ip4 := ipNet.IP.To4(); ip4 != nil {
				out = append(out, ip4)
			}
		}
	}

	hasLoopback := false
	for _, ip := range out {
		if ip.IsLoopback() {
			hasLoopback = true
			break
		}
	}
	if !hasLoopback {
		out = append(out, net.IPv4(127, 0, 0, 1))
	}

	return out
}

// joinSSDPGroups joins 239.255.255.250 on every candidate interface.
//
// Failures are recorded rather than swallowed: a silent discovery failure is
// the single most likely "it just doesn't work" bug
// (docs/PROTOCOLS.md §2.1.4). The emulator still answers unicast M-SEARCH on
// the bound address even if no join succeeds.
func (e *Emulator) joinSSDPGroups(conn *net.UDPConn) {
	group := net.ParseIP(ssdpMulticastGroup)
	rc, err := conn.SyscallConn()
	if err != nil {
		e.addWarning("ssdp: cannot access raw socket for multicast join: " + err.Error())
		return
	}

	joined := 0
	for _, ip := range multicastCandidates() {
		addr := ip
		err := applySocketOption(rc, func(fd uintptr) error {
			return joinMulticastGroup(fd, group, addr)
		})
		if err != nil {
			e.addWarning(fmt.Sprintf("ssdp: join %s on %s: %v", group, ip, err))
			continue
		}
		joined++
	}

	if joined == 0 {
		e.addWarning("ssdp: no multicast group joined; only unicast M-SEARCH on " +
			e.ssdpAddr + " will be answered")
	}
}

// ssdpReadLoop answers M-SEARCH datagrams until the socket is closed.
func (e *Emulator) ssdpReadLoop(conn *net.UDPConn) {
	buf := make([]byte, 2048)
	for {
		n, from, err := conn.ReadFromUDP(buf)
		if err != nil {
			if e.isStopped() {
				return
			}
			// A read error on an open socket is not recoverable in a useful
			// way for a fixture; stop listening and say so.
			e.addWarning("ssdp: read failed: " + err.Error())
			return
		}

		msg, parseErr := parseSSDPMessage(buf[:n])
		if parseErr != nil {
			continue
		}
		if !msg.isMSearch() {
			// NOTIFY traffic from other devices is irrelevant to a renderer.
			continue
		}
		e.handleMSearch(msg, from)
	}
}

// handleMSearch answers an M-SEARCH, unless the emulator is in Samsung mode.
func (e *Emulator) handleMSearch(msg ssdpMessage, from *net.UDPAddr) {
	if e.cfg.IgnoreMSearch {
		// Real Samsung TVs do not answer discovery probes at all
		// (docs/PROTOCOLS.md §2.1.1). Counting them lets a test prove the
		// sender's NOTIFY path is the one being exercised.
		e.mu.Lock()
		e.ignoredMSearches++
		e.mu.Unlock()
		e.log.Debug("ignoring M-SEARCH (Samsung mode)", "from", from.String(), "st", msg.Headers["ST"])
		return
	}

	if !strings.Contains(strings.ToLower(msg.Headers["MAN"]), "ssdp:discover") {
		return
	}
	st := msg.Headers["ST"]
	if st == "" {
		return
	}

	// A response is sent immediately rather than spread across MX: on
	// loopback there is no flood to avoid, and a deterministic reply keeps
	// tests fast. Anything inside the MX window is legal.
	for _, target := range e.searchTargetsFor(st) {
		payload := buildMSearchResponse(target.NT, target.USN, e.DescriptionURL())
		if err := e.sendSSDP(payload, from); err != nil {
			e.addWarning("ssdp: M-SEARCH response failed: " + err.Error())
		}
	}
}

// advertisedTargets is everything the device announces, in the order a real
// device sends them.
func (e *Emulator) advertisedTargets() []ssdpTarget {
	udn := e.cfg.UDN
	targets := []ssdpTarget{
		{NT: upnpRootDevice, USN: udn + "::" + upnpRootDevice},
		{NT: deviceTypeMediaRenderer, USN: udn + "::" + deviceTypeMediaRenderer},
	}
	for _, svc := range serviceDefs {
		targets = append(targets, ssdpTarget{NT: svc.ServiceType, USN: udn + "::" + svc.ServiceType})
	}
	return targets
}

// searchTargetsFor returns the targets that answer a given ST value.
func (e *Emulator) searchTargetsFor(st string) []ssdpTarget {
	if strings.EqualFold(st, "ssdp:all") {
		return e.advertisedTargets()
	}

	var out []ssdpTarget
	for _, target := range e.advertisedTargets() {
		if strings.EqualFold(target.NT, st) {
			out = append(out, target)
		}
	}
	if strings.EqualFold(st, e.cfg.UDN) {
		// A device also answers a search for its own UDN.
		out = append(out, ssdpTarget{NT: e.cfg.UDN, USN: e.cfg.UDN})
	}
	return out
}

// ssdpNotifyLoop broadcasts ssdp:alive on a timer, the way a TV re-announces
// itself every few minutes.
func (e *Emulator) ssdpNotifyLoop() {
	ticker := time.NewTicker(e.cfg.NotifyInterval)
	defer ticker.Stop()

	for {
		select {
		case <-e.ctx.Done():
			return
		case <-ticker.C:
			if err := e.sendNotify(ntsAlive); err != nil {
				e.addWarning("ssdp: periodic NOTIFY failed: " + err.Error())
			}
		}
	}
}

// NOTIFY subtypes.
const (
	ntsAlive  = "ssdp:alive"
	ntsByeBye = "ssdp:byebye"
)

// sendNotify broadcasts one NOTIFY per advertised target.
func (e *Emulator) sendNotify(nts string) error {
	target := e.ssdpTarget
	if target == nil {
		return errors.New("testsim: SSDP target is not configured")
	}

	var firstErr error
	for _, advertised := range e.advertisedTargets() {
		payload := buildNotify(advertised.NT, advertised.USN, nts, e.DescriptionURL(), target)
		if err := e.sendSSDP(payload, target); err != nil && firstErr == nil {
			firstErr = err
		}
		e.mu.Lock()
		e.notifyCount++
		e.mu.Unlock()
	}
	return firstErr
}

// sendSSDP writes one datagram to target, using multicast when target is a
// group address.
func (e *Emulator) sendSSDP(payload string, target *net.UDPAddr) error {
	e.mu.Lock()
	conn := e.ssdpConn
	e.mu.Unlock()

	if conn == nil {
		return errors.New("testsim: SSDP socket is not open")
	}

	e.ssdpSendMu.Lock()
	defer e.ssdpSendMu.Unlock()

	data := []byte(payload)
	if !target.IP.IsMulticast() {
		if _, err := conn.WriteToUDP(data, target); err != nil {
			return fmt.Errorf("send to %s: %w", target, err)
		}
		return nil
	}

	var lastErr error
	sent := 0
	rc, rcErr := conn.SyscallConn()
	if rcErr != nil {
		return fmt.Errorf("multicast NOTIFY to %s: %w", target, rcErr)
	}

	for _, cand := range multicastCandidates() {
		ip := cand
		err := applySocketOption(rc, func(fd uintptr) error {
			if err := setMulticastInterface(fd, ip); err != nil {
				return err
			}
			if err := setMulticastTTL(fd, ssdpTTL); err != nil {
				return err
			}
			return setMulticastLoopback(fd, true)
		})
		if err != nil {
			lastErr = err
			continue
		}
		if _, err := conn.WriteToUDP(data, target); err != nil {
			lastErr = err
			continue
		}
		sent++
	}

	if sent == 0 {
		if lastErr == nil {
			lastErr = errors.New("no usable multicast interface")
		}
		return fmt.Errorf("multicast NOTIFY to %s: %w", target, lastErr)
	}

	// Loopback fallback. A sender that bound 127.0.0.1:1900 without joining
	// the group never sees the multicast copy, and NOTIFY is the only
	// discovery signal a Samsung TV gives. Receivers deduplicate by USN, so
	// the duplicate is harmless.
	if e.cfg.LoopbackUnicastNotify && target.Port == ssdpPort {
		loopback := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: ssdpPort}
		if _, err := conn.WriteToUDP(data, loopback); err != nil {
			e.addWarning("ssdp: loopback NOTIFY copy failed: " + err.Error())
		}
	}

	return nil
}

// buildMSearchResponse renders a unicast M-SEARCH response.
func buildMSearchResponse(st, usn, location string) string {
	var b strings.Builder
	b.WriteString("HTTP/1.1 200 OK\r\n")
	b.WriteString("CACHE-CONTROL: " + ssdpCacheControl + "\r\n")
	b.WriteString("DATE: " + time.Now().UTC().Format(http.TimeFormat) + "\r\n")
	b.WriteString("EXT:\r\n")
	b.WriteString("LOCATION: " + location + "\r\n")
	b.WriteString("SERVER: " + samsungServerHeader + "\r\n")
	b.WriteString("ST: " + st + "\r\n")
	b.WriteString("USN: " + usn + "\r\n")
	b.WriteString("BOOTID.UPNP.ORG: " + ssdpBootID + "\r\n")
	b.WriteString("CONFIGID.UPNP.ORG: " + ssdpConfigID + "\r\n")
	b.WriteString("\r\n")
	return b.String()
}

// buildNotify renders a NOTIFY advertisement.
func buildNotify(nt, usn, nts, location string, target *net.UDPAddr) string {
	var b strings.Builder
	b.WriteString("NOTIFY * HTTP/1.1\r\n")
	b.WriteString("HOST: " + target.String() + "\r\n")
	if nts == ntsAlive {
		b.WriteString("CACHE-CONTROL: " + ssdpCacheControl + "\r\n")
		b.WriteString("LOCATION: " + location + "\r\n")
	}
	b.WriteString("NT: " + nt + "\r\n")
	b.WriteString("NTS: " + nts + "\r\n")
	b.WriteString("SERVER: " + samsungServerHeader + "\r\n")
	b.WriteString("USN: " + usn + "\r\n")
	b.WriteString("BOOTID.UPNP.ORG: " + ssdpBootID + "\r\n")
	b.WriteString("CONFIGID.UPNP.ORG: " + ssdpConfigID + "\r\n")
	b.WriteString("\r\n")
	return b.String()
}
