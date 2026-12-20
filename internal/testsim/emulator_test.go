package testsim

import (
	"bufio"
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

// newTestEmulator builds and starts an emulator wired for hermetic tests: an
// ephemeral HTTP port, an ephemeral SSDP port, and NOTIFY pointed at a socket
// that simply absorbs the datagrams.
func newTestEmulator(t *testing.T, mutate func(*Config)) *Emulator {
	t.Helper()

	sink := newUDPSink(t)

	cfg := DefaultConfig()
	cfg.Address = "127.0.0.1:0"
	cfg.SSDPAddress = "127.0.0.1:0"
	cfg.SSDPTarget = sink.LocalAddr().String()
	cfg.NotifyInterval = time.Hour // tests trigger NOTIFY explicitly
	cfg.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))

	if mutate != nil {
		mutate(&cfg)
	}

	e, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := e.Start(t.Context()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = e.Stop() })

	return e
}

// newUDPSink binds a UDP socket that absorbs datagrams, so a test that is not
// about SSDP does not spray NOTIFY onto the network.
func newUDPSink(t *testing.T) *net.UDPConn {
	t.Helper()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatalf("bind UDP sink: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

// controlURL is the emulator's AVTransport control endpoint.
func controlURL(e *Emulator) string {
	return "http://" + e.Address() + e.cfg.ControlPath
}

// waitFor polls cond until it holds or the deadline passes.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// soapResult is a decoded SOAP response.
type soapResult struct {
	status      int
	args        map[string]string
	faultCode   int
	faultDetail string
}

// soapCall performs one AVTransport SOAP action against the emulator.
func soapCall(t *testing.T, url, action string, args map[string]string) soapResult {
	t.Helper()

	var body bytes.Buffer
	body.WriteString(`<?xml version="1.0"?>`)
	body.WriteString(`<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" ` +
		`s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body>`)
	fmt.Fprintf(&body, `<u:%s xmlns:u="%s">`, action, avTransportServiceURN)
	body.WriteString("<InstanceID>0</InstanceID>")
	for name, value := range args {
		body.WriteString("<" + name + ">")
		if err := xml.EscapeText(&body, []byte(value)); err != nil {
			t.Fatalf("escape arg %s: %v", name, err)
		}
		body.WriteString("</" + name + ">")
	}
	fmt.Fprintf(&body, `</u:%s></s:Body></s:Envelope>`, action)

	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, url, &body)
	if err != nil {
		t.Fatalf("build SOAP request: %v", err)
	}
	req.Header.Set("Content-Type", `text/xml; charset="utf-8"`)
	req.Header.Set("SOAPAction", fmt.Sprintf(`"%s#%s"`, avTransportServiceURN, action))

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("SOAP %s: %v", action, err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read SOAP response: %v", err)
	}

	fields := decodeSOAPFields(t, string(raw))
	result := soapResult{status: resp.StatusCode, args: fields}
	if code, ok := fields["errorCode"]; ok {
		result.faultCode, _ = strconv.Atoi(strings.TrimSpace(code))
		result.faultDetail = fields["errorDescription"]
	}
	return result
}

// decodeSOAPFields flattens a SOAP response into element-name → text. It is
// deliberately simple: the emulator's responses are flat, and DIDL metadata
// is escaped so it arrives as character data rather than markup.
func decodeSOAPFields(t *testing.T, body string) map[string]string {
	t.Helper()

	fields := make(map[string]string)
	dec := xml.NewDecoder(strings.NewReader(body))

	var names []string
	var values []strings.Builder

	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch node := tok.(type) {
		case xml.StartElement:
			names = append(names, node.Name.Local)
			values = append(values, strings.Builder{})
		case xml.CharData:
			if len(values) > 0 {
				values[len(values)-1].Write(node)
			}
		case xml.EndElement:
			if len(names) == 0 {
				continue
			}
			name := names[len(names)-1]
			text := values[len(values)-1].String()
			names = names[:len(names)-1]
			values = values[:len(values)-1]
			fields[name] = text
		}
	}
	return fields
}

// requireNoFault fails the test when a SOAP call returned a UPnP fault.
func requireNoFault(t *testing.T, res soapResult, action string) {
	t.Helper()
	if res.faultCode != 0 {
		t.Fatalf("%s returned UPnP fault %d (%s)", action, res.faultCode, res.faultDetail)
	}
	if res.status != http.StatusOK {
		t.Fatalf("%s returned HTTP %d, want 200", action, res.status)
	}
}

// requireFault fails the test unless the call faulted with the given code.
func requireFault(t *testing.T, res soapResult, action string, code int) {
	t.Helper()
	if res.faultCode != code {
		t.Fatalf("%s returned fault %d (%s), want %d", action, res.faultCode, res.faultDetail, code)
	}
	if res.status != http.StatusInternalServerError {
		t.Fatalf("%s returned HTTP %d, want 500 for a UPnP fault", action, res.status)
	}
}

// postControl hits one of the emulator's /control endpoints.
func postControl(t *testing.T, e *Emulator, path string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://"+e.Address()+path, nil)
	if err != nil {
		t.Fatalf("build control request: %v", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST %s: %v", path, err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST %s returned %d, want 200", path, resp.StatusCode)
	}
}

// httpGet performs a plain GET with an optional User-Agent.
func httpGet(t *testing.T, url, userAgent string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
	if err != nil {
		t.Fatalf("build GET %s: %v", url, err)
	}
	if userAgent != "" {
		req.Header.Set("User-Agent", userAgent)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read GET %s: %v", url, err)
	}
	return resp.StatusCode, string(body)
}

// msearch sends an M-SEARCH and returns the raw datagram reply, or "" when
// nothing arrived before the deadline.
func msearch(t *testing.T, to *net.UDPAddr, st string, timeout time.Duration) string {
	t.Helper()

	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatalf("bind M-SEARCH socket: %v", err)
	}
	defer conn.Close()

	msg := "M-SEARCH * HTTP/1.1\r\n" +
		"HOST: 239.255.255.250:1900\r\n" +
		"MAN: \"ssdp:discover\"\r\n" +
		"MX: 1\r\n" +
		"ST: " + st + "\r\n\r\n"
	if _, err := conn.WriteToUDP([]byte(msg), to); err != nil {
		t.Fatalf("send M-SEARCH: %v", err)
	}

	if err := conn.SetReadDeadline(time.Now().Add(timeout)); err != nil {
		t.Fatalf("set read deadline: %v", err)
	}
	buf := make([]byte, 2048)
	n, _, err := conn.ReadFromUDP(buf)
	if err != nil {
		return ""
	}
	return string(buf[:n])
}

// ---------------------------------------------------------------------------
// raw media server
// ---------------------------------------------------------------------------

// headMode selects how the fake media server answers HEAD.
type headMode int

const (
	headOK headMode = iota
	headChunked
	headZeroLength
	headNoLength
)

// recordedRequest is one request the fake media server saw.
type recordedRequest struct {
	Method string
	Range  string
}

// rawMediaServer is a hand-rolled HTTP server. It exists because the HEAD
// probe is judged on exact wire bytes — a chunked response, a zero
// Content-Length, or no Content-Length at all — and net/http would paper over
// some of those.
type rawMediaServer struct {
	ln   net.Listener
	mode headMode
	size int

	mu       sync.Mutex
	requests []recordedRequest
}

func newRawMediaServer(t *testing.T, mode headMode, size int) *rawMediaServer {
	t.Helper()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("bind media server: %v", err)
	}
	s := &rawMediaServer{ln: ln, mode: mode, size: size}
	go s.serve()
	t.Cleanup(func() { _ = ln.Close() })
	return s
}

// URL is the media URL the emulator should be given.
func (s *rawMediaServer) URL() string { return "http://" + s.ln.Addr().String() + "/media.mp4" }

func (s *rawMediaServer) serve() {
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return
		}
		go s.handle(conn)
	}
}

func (s *rawMediaServer) handle(conn net.Conn) {
	defer conn.Close()

	req, err := http.ReadRequest(bufio.NewReader(conn))
	if err != nil {
		return
	}

	s.mu.Lock()
	s.requests = append(s.requests, recordedRequest{Method: req.Method, Range: req.Header.Get("Range")})
	s.mu.Unlock()

	var b strings.Builder
	const contentType = "Content-Type: video/mp4\r\nAccept-Ranges: bytes\r\n"

	switch s.mode {
	case headChunked:
		b.WriteString("HTTP/1.1 200 OK\r\n" + contentType + "Transfer-Encoding: chunked\r\nConnection: close\r\n\r\n")
		if req.Method == http.MethodGet {
			b.WriteString(fmt.Sprintf("%x\r\n", s.size))
			b.Write(bytes.Repeat([]byte{'x'}, s.size))
			b.WriteString("\r\n0\r\n\r\n")
		}
	case headZeroLength:
		b.WriteString("HTTP/1.1 200 OK\r\n" + contentType + "Content-Length: 0\r\nConnection: close\r\n\r\n")
	case headNoLength:
		// No Content-Length and no chunked coding: the body is delimited by
		// closing the connection, which is exactly what Samsung rejects.
		b.WriteString("HTTP/1.1 200 OK\r\n" + contentType + "Connection: close\r\n\r\n")
		if req.Method == http.MethodGet {
			b.Write(bytes.Repeat([]byte{'x'}, s.size))
		}
	default:
		s.writeRangeResponse(&b, req, contentType)
	}

	if _, err := io.WriteString(conn, b.String()); err != nil {
		return
	}
}

// writeRangeResponse answers the well-behaved case, honouring Range.
func (s *rawMediaServer) writeRangeResponse(b *strings.Builder, req *http.Request, contentType string) {
	rangeHeader := req.Header.Get("Range")
	if rangeHeader == "" {
		fmt.Fprintf(b, "HTTP/1.1 200 OK\r\n%sContent-Length: %d\r\nConnection: close\r\n\r\n", contentType, s.size)
		if req.Method == http.MethodGet {
			b.Write(bytes.Repeat([]byte{'x'}, s.size))
		}
		return
	}

	start, end, ok := parseSimpleRange(rangeHeader, s.size)
	if !ok {
		fmt.Fprintf(b, "HTTP/1.1 416 Range Not Satisfiable\r\n%sContent-Range: bytes */%d\r\nConnection: close\r\n\r\n",
			contentType, s.size)
		return
	}

	length := end - start + 1
	fmt.Fprintf(b, "HTTP/1.1 206 Partial Content\r\n%sContent-Range: bytes %d-%d/%d\r\nContent-Length: %d\r\nConnection: close\r\n\r\n",
		contentType, start, end, s.size, length)
	if req.Method == http.MethodGet {
		b.Write(bytes.Repeat([]byte{'x'}, length))
	}
}

// parseSimpleRange understands "bytes=a-b" and "bytes=a-".
func parseSimpleRange(header string, size int) (start, end int, ok bool) {
	if !strings.HasPrefix(header, "bytes=") {
		return 0, 0, false
	}
	spec := strings.TrimPrefix(header, "bytes=")
	parts := strings.SplitN(spec, "-", 2)
	if len(parts) != 2 {
		return 0, 0, false
	}
	start, err := strconv.Atoi(strings.TrimSpace(parts[0]))
	if err != nil || start < 0 || start >= size {
		return 0, 0, false
	}
	end = size - 1
	if trimmed := strings.TrimSpace(parts[1]); trimmed != "" {
		end, err = strconv.Atoi(trimmed)
		if err != nil || end < start || end >= size {
			return 0, 0, false
		}
	}
	return start, end, true
}

// seen returns the requests the server has handled so far.
func (s *rawMediaServer) seen() []recordedRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]recordedRequest(nil), s.requests...)
}

// getCount counts the GET requests the server has handled.
func (s *rawMediaServer) getCount() int {
	n := 0
	for _, req := range s.seen() {
		if req.Method == http.MethodGet {
			n++
		}
	}
	return n
}

// didlWithDuration builds metadata carrying a duration and a size, so the
// emulator can map a time seek onto a byte offset. The duration is in the
// DIDL form H:MM:SS.mmm — ten minutes here.
func didlWithDuration(url string, size int) string {
	return fmt.Sprintf(`<DIDL-Lite xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/" `+
		`xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/">`+
		`<item id="0" parentID="0" restricted="1"><dc:title>Test</dc:title>`+
		`<upnp:class>object.item.videoItem.movie</upnp:class>`+
		`<res protocolInfo="http-get:*:video/mp4:*" duration="0:10:00.000" size="%d">%s</res>`+
		`</item></DIDL-Lite>`, size, url)
}

// ---------------------------------------------------------------------------
// SSDP
// ---------------------------------------------------------------------------

// TestMSearchGetsResponseWithLocation proves the emulator answers a unicast
// M-SEARCH with a usable LOCATION, which is the whole point of discovery for
// brands that do respond (docs/PROTOCOLS.md §2.1).
func TestMSearchGetsResponseWithLocation(t *testing.T) {
	e := newTestEmulator(t, nil)

	addr, err := net.ResolveUDPAddr("udp4", e.SSDPAddress())
	if err != nil {
		t.Fatalf("resolve SSDP address: %v", err)
	}

	reply := msearch(t, addr, deviceTypeMediaRenderer, 2*time.Second)
	if reply == "" {
		t.Fatal("no M-SEARCH response")
	}

	msg, err := parseSSDPMessage([]byte(reply))
	if err != nil {
		t.Fatalf("parse response: %v", err)
	}

	if msg.StartLine != "HTTP/1.1 200 OK" {
		t.Errorf("start line = %q, want %q", msg.StartLine, "HTTP/1.1 200 OK")
	}
	if got, want := msg.Headers["LOCATION"], e.DescriptionURL(); got != want {
		t.Errorf("LOCATION = %q, want %q", got, want)
	}
	if got, want := msg.Headers["ST"], deviceTypeMediaRenderer; got != want {
		t.Errorf("ST = %q, want %q", got, want)
	}
	if got := msg.Headers["USN"]; !strings.Contains(got, e.UDN()) {
		t.Errorf("USN = %q, want it to contain %q", got, e.UDN())
	}
	if got, want := msg.Headers["SERVER"], samsungServerHeader; got != want {
		t.Errorf("SERVER = %q, want %q", got, want)
	}
}

// TestNotifyModeStillAdvertises proves the Samsung mode: M-SEARCH is ignored
// entirely, yet the device announces itself with ssdp:alive NOTIFY — the only
// discovery signal a real Samsung TV gives (docs/PROTOCOLS.md §2.1.1).
func TestNotifyModeStillAdvertises(t *testing.T) {
	listener := newUDPSink(t)

	e := newTestEmulator(t, func(c *Config) {
		c.IgnoreMSearch = true
		c.SSDPTarget = listener.LocalAddr().String()
	})

	if err := listener.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatalf("set read deadline: %v", err)
	}
	buf := make([]byte, 2048)
	n, _, err := listener.ReadFromUDP(buf)
	if err != nil {
		t.Fatalf("read NOTIFY: %v", err)
	}

	msg, err := parseSSDPMessage(buf[:n])
	if err != nil {
		t.Fatalf("parse NOTIFY: %v", err)
	}
	if !strings.HasPrefix(msg.StartLine, "NOTIFY ") {
		t.Errorf("start line = %q, want a NOTIFY", msg.StartLine)
	}
	if got, want := msg.Headers["NTS"], ntsAlive; got != want {
		t.Errorf("NTS = %q, want %q", got, want)
	}
	if got, want := msg.Headers["LOCATION"], e.DescriptionURL(); got != want {
		t.Errorf("LOCATION = %q, want %q", got, want)
	}
	if msg.Headers["NT"] == "" || msg.Headers["USN"] == "" {
		t.Errorf("NOTIFY is missing NT/USN: %+v", msg.Headers)
	}

	// The M-SEARCH must go unanswered.
	addr, err := net.ResolveUDPAddr("udp4", e.SSDPAddress())
	if err != nil {
		t.Fatalf("resolve SSDP address: %v", err)
	}
	if reply := msearch(t, addr, "ssdp:all", 300*time.Millisecond); reply != "" {
		t.Errorf("Samsung mode answered an M-SEARCH: %q", reply)
	}
	waitFor(t, "the ignored M-SEARCH to be counted", func() bool {
		return e.IgnoredMSearches() >= 1
	})
}

// TestNotifyOnRequestAndOnStop proves the two non-periodic advertisements: an
// explicit trigger (POST /control/notify, or SendNotify) and the ssdp:byebye
// a TV sends when it powers off (docs/PROTOCOLS.md §2.1).
func TestNotifyOnRequestAndOnStop(t *testing.T) {
	listener := newUDPSink(t)
	e := newTestEmulator(t, func(c *Config) {
		c.SSDPTarget = listener.LocalAddr().String()
	})

	before := e.NotifyCount()
	postControl(t, e, "/control/notify")
	if e.NotifyCount() <= before {
		t.Fatalf("NotifyCount = %d after an explicit trigger, want more than %d", e.NotifyCount(), before)
	}

	if err := e.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}

	if err := listener.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatalf("set read deadline: %v", err)
	}
	buf := make([]byte, 2048)
	for {
		n, _, err := listener.ReadFromUDP(buf)
		if err != nil {
			t.Fatalf("read NOTIFY stream looking for byebye: %v", err)
		}
		msg, parseErr := parseSSDPMessage(buf[:n])
		if parseErr != nil {
			continue
		}
		if msg.Headers["NTS"] == ntsByeBye {
			if msg.Headers["USN"] == "" || msg.Headers["NT"] == "" {
				t.Errorf("byebye NOTIFY is missing NT/USN: %+v", msg.Headers)
			}
			return
		}
	}
}

// TestDefaultSSDPPortAnswers exercises the real configuration: bound to UDP
// 1900 and answering a unicast M-SEARCH there.
//
// It skips when the port cannot be bound, or when another process on the host
// swallows the unicast datagram — the situation StreamCast reports through
// `streamcast doctor` (docs/PROTOCOLS.md §2.1.1).
func TestDefaultSSDPPortAnswers(t *testing.T) {
	sink := newUDPSink(t)
	cfg := DefaultConfig()
	cfg.SSDPTarget = sink.LocalAddr().String()
	cfg.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))

	e, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := e.Start(t.Context()); err != nil {
		t.Skipf("emulator could not bind UDP 1900 in this environment: %v", err)
	}
	t.Cleanup(func() { _ = e.Stop() })

	if got := e.SSDPAddress(); !strings.HasSuffix(got, ":1900") {
		t.Fatalf("SSDP address = %q, want port 1900", got)
	}

	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatalf("bind M-SEARCH socket: %v", err)
	}
	defer conn.Close()

	probe := "M-SEARCH * HTTP/1.1\r\nHOST: 239.255.255.250:1900\r\n" +
		"MAN: \"ssdp:discover\"\r\nMX: 1\r\nST: " + deviceTypeMediaRenderer + "\r\n\r\n"
	if _, err := conn.WriteToUDP([]byte(probe), &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: ssdpPort}); err != nil {
		t.Fatalf("send M-SEARCH: %v", err)
	}
	if err := conn.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatalf("set read deadline: %v", err)
	}

	// Other processes on this host may also be listening on UDP 1900 and may
	// answer first, so look for a reply that names this emulator.
	buf := make([]byte, 2048)
	for {
		n, _, err := conn.ReadFromUDP(buf)
		if err != nil {
			break
		}
		msg, parseErr := parseSSDPMessage(buf[:n])
		if parseErr != nil {
			continue
		}
		if msg.Headers["LOCATION"] == e.DescriptionURL() {
			return
		}
	}
	t.Skip("no M-SEARCH reply from this emulator on UDP 1900; another process on this host is answering")
}

// ---------------------------------------------------------------------------
// device description
// ---------------------------------------------------------------------------

// descriptionDoc mirrors the parts of the UPnP description the tests assert
// on.
type descriptionDoc struct {
	Device struct {
		DeviceType       string `xml:"deviceType"`
		FriendlyName     string `xml:"friendlyName"`
		Manufacturer     string `xml:"manufacturer"`
		ModelName        string `xml:"modelName"`
		ModelDescription string `xml:"modelDescription"`
		UDN              string `xml:"UDN"`
		DLNADoc          string `xml:"X_DLNADOC"`
		ServiceList      struct {
			Service []struct {
				ServiceType string `xml:"serviceType"`
				ServiceID   string `xml:"serviceId"`
				ControlURL  string `xml:"controlURL"`
				EventSubURL string `xml:"eventSubURL"`
			} `xml:"service"`
		} `xml:"serviceList"`
	} `xml:"device"`
}

// TestDescriptionXMLParses proves the description is well-formed, Samsung
// shaped, and points at control URLs the emulator actually serves.
func TestDescriptionXMLParses(t *testing.T) {
	e := newTestEmulator(t, nil)

	status, body := httpGet(t, e.DescriptionURL(), "")
	if status != http.StatusOK {
		t.Fatalf("description returned %d, want 200", status)
	}

	var doc descriptionDoc
	if err := xml.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatalf("parse description: %v\n%s", err, body)
	}

	device := doc.Device
	if device.DeviceType != deviceTypeMediaRenderer {
		t.Errorf("deviceType = %q, want %q", device.DeviceType, deviceTypeMediaRenderer)
	}
	if device.FriendlyName != "[TV] Living Room" {
		t.Errorf("friendlyName = %q, want %q", device.FriendlyName, "[TV] Living Room")
	}
	if device.Manufacturer != "Samsung Electronics" {
		t.Errorf("manufacturer = %q, want Samsung Electronics", device.Manufacturer)
	}
	if device.ModelName != "QN90B" {
		t.Errorf("modelName = %q, want QN90B", device.ModelName)
	}
	if device.ModelDescription != "Samsung TV DMR" {
		t.Errorf("modelDescription = %q, want Samsung TV DMR", device.ModelDescription)
	}
	if device.DLNADoc != "DMR-1.50" {
		t.Errorf("dlna:X_DLNADOC = %q, want DMR-1.50", device.DLNADoc)
	}
	if device.UDN != e.UDN() {
		t.Errorf("UDN = %q, want %q", device.UDN, e.UDN())
	}
	if !strings.HasPrefix(device.UDN, "uuid:") {
		t.Errorf("UDN = %q, want a uuid: prefix", device.UDN)
	}

	wantServices := map[string]struct{ control, event string }{
		avTransportServiceURN:      {"/dmr/AVTransport/control", "/dmr/AVTransport/event"},
		renderingControlServiceURN: {"/dmr/RenderingControl/control", "/dmr/RenderingControl/event"},
		connectionManagerURN:       {"/dmr/ConnectionManager/control", "/dmr/ConnectionManager/event"},
	}
	if len(device.ServiceList.Service) != len(wantServices) {
		t.Fatalf("serviceList has %d services, want %d", len(device.ServiceList.Service), len(wantServices))
	}
	for _, svc := range device.ServiceList.Service {
		want, ok := wantServices[svc.ServiceType]
		if !ok {
			t.Errorf("unexpected service %q", svc.ServiceType)
			continue
		}
		if svc.ControlURL != want.control {
			t.Errorf("%s controlURL = %q, want %q", svc.ServiceType, svc.ControlURL, want.control)
		}
		if svc.EventSubURL != want.event {
			t.Errorf("%s eventSubURL = %q, want %q", svc.ServiceType, svc.EventSubURL, want.event)
		}
		if svc.ServiceID == "" {
			t.Errorf("%s has no serviceId", svc.ServiceType)
		}
	}
}

// ---------------------------------------------------------------------------
// AVTransport
// ---------------------------------------------------------------------------

// TestSetAVTransportURIThenPlayReachesPlaying is the happy path: a media
// server that answers HEAD correctly gets a real GET and the transport ends
// up PLAYING.
func TestSetAVTransportURIThenPlayReachesPlaying(t *testing.T) {
	media := newRawMediaServer(t, headOK, 64*1024)
	e := newTestEmulator(t, nil)

	res := soapCall(t, controlURL(e), "SetAVTransportURI", map[string]string{
		"CurrentURI":         media.URL(),
		"CurrentURIMetaData": didlWithDuration(media.URL(), 64*1024),
	})
	requireNoFault(t, res, "SetAVTransportURI")

	if got := e.State(); got != StateStopped {
		t.Fatalf("state after SetAVTransportURI = %q, want %q", got, StateStopped)
	}
	if probe, ok := e.LastHeadProbe(); !ok || !probe.OK {
		t.Fatalf("HEAD probe = %+v, want a passing probe", probe)
	}

	res = soapCall(t, controlURL(e), "Play", nil)
	requireNoFault(t, res, "Play")

	if got := e.State(); got != StatePlaying {
		t.Fatalf("state after Play = %q, want %q", got, StatePlaying)
	}
	if got := e.LastPlayRefusal(); got != "" {
		t.Fatalf("LastPlayRefusal = %q, want empty", got)
	}

	waitFor(t, "the emulator to fetch the media", func() bool { return media.getCount() > 0 })
	if got := e.RequestedRanges(); len(got) == 0 || got[0] != "" {
		t.Fatalf("RequestedRanges = %#v, want the first request to be a full GET", got)
	}
}

// TestSetAVTransportURIWhilePlayingIsLocked proves the 705 lock and that a
// prior Stop clears it — the rule a sender must follow
// (docs/PROTOCOLS.md §2.7.1).
func TestSetAVTransportURIWhilePlayingIsLocked(t *testing.T) {
	media := newRawMediaServer(t, headOK, 64*1024)
	e := newTestEmulator(t, nil)

	requireNoFault(t, soapCall(t, controlURL(e), "SetAVTransportURI", map[string]string{
		"CurrentURI": media.URL(),
	}), "SetAVTransportURI")
	requireNoFault(t, soapCall(t, controlURL(e), "Play", nil), "Play")

	res := soapCall(t, controlURL(e), "SetAVTransportURI", map[string]string{"CurrentURI": media.URL()})
	requireFault(t, res, "SetAVTransportURI while PLAYING", errCodeTransportLocked)
	if got := res.faultDetail; got != "Transport is locked" {
		t.Errorf("fault description = %q, want %q", got, "Transport is locked")
	}

	requireNoFault(t, soapCall(t, controlURL(e), "Stop", nil), "Stop")
	if got := e.State(); got != StateStopped {
		t.Fatalf("state after Stop = %q, want %q", got, StateStopped)
	}

	res = soapCall(t, controlURL(e), "SetAVTransportURI", map[string]string{"CurrentURI": media.URL()})
	requireNoFault(t, res, "SetAVTransportURI after Stop")
}

// TestSetStateSimulatesRemoteStop covers the failure that produces a
// permanent lock in the field: the user stops playback with the TV remote, the
// renderer keeps reporting PLAYING, and every later cast fails until a Stop
// (docs/PROTOCOLS.md §2.7.1).
func TestSetStateSimulatesRemoteStop(t *testing.T) {
	media := newRawMediaServer(t, headOK, 64*1024)
	e := newTestEmulator(t, nil)

	e.SetState(StatePlaying)

	res := soapCall(t, controlURL(e), "SetAVTransportURI", map[string]string{"CurrentURI": media.URL()})
	requireFault(t, res, "SetAVTransportURI with a locked transport", errCodeTransportLocked)

	requireNoFault(t, soapCall(t, controlURL(e), "Stop", nil), "Stop")

	res = soapCall(t, controlURL(e), "SetAVTransportURI", map[string]string{"CurrentURI": media.URL()})
	requireNoFault(t, res, "SetAVTransportURI after Stop")
}

// TestHeadProbeGatesPlayback proves the quirk that decides whether a Samsung
// TV plays at all: a HEAD response with no Content-Length, a zero
// Content-Length, or chunked coding makes the TV refuse to play
// (docs/DEVICE-COMPATIBILITY.md §2.4).
func TestHeadProbeGatesPlayback(t *testing.T) {
	cases := []struct {
		name string
		mode headMode
		ok   bool
	}{
		{name: "definite length", mode: headOK, ok: true},
		{name: "chunked", mode: headChunked},
		{name: "zero content length", mode: headZeroLength},
		{name: "no content length", mode: headNoLength},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			media := newRawMediaServer(t, tc.mode, 32*1024)
			e := newTestEmulator(t, nil)

			// The TV accepts the URI either way; only playback is refused.
			requireNoFault(t, soapCall(t, controlURL(e), "SetAVTransportURI", map[string]string{
				"CurrentURI": media.URL(),
			}), "SetAVTransportURI")

			probe, ok := e.LastHeadProbe()
			if !ok {
				t.Fatal("no HEAD probe was recorded")
			}
			if probe.OK != tc.ok {
				t.Fatalf("probe OK = %v, want %v (reason %q)", probe.OK, tc.ok, probe.Reason)
			}

			res := soapCall(t, controlURL(e), "Play", nil)
			if tc.ok {
				requireNoFault(t, res, "Play")
				if got := e.State(); got != StatePlaying {
					t.Fatalf("state = %q, want %q", got, StatePlaying)
				}
				return
			}

			requireFault(t, res, "Play after a failed HEAD probe", errCodeResourceNotFound)
			if got := e.State(); got != StateStopped {
				t.Fatalf("state = %q, want it to stay %q", got, StateStopped)
			}
			if reason := e.LastPlayRefusal(); !strings.Contains(reason, "HEAD") {
				t.Errorf("LastPlayRefusal = %q, want it to mention the HEAD probe", reason)
			}
			if probe.Reason == "" {
				t.Error("a rejected probe must record why")
			}
			if n := media.getCount(); n != 0 {
				t.Errorf("emulator issued %d GETs after a rejected probe, want 0", n)
			}
		})
	}
}

// TestApprovalPromptGatesPlayback proves the allow-connection prompt: the
// transport waits, Play is accepted and discarded, and nothing is fetched
// until the user approves (docs/PROTOCOLS.md §2.10).
func TestApprovalPromptGatesPlayback(t *testing.T) {
	t.Run("approve", func(t *testing.T) {
		media := newRawMediaServer(t, headOK, 32*1024)
		e := newTestEmulator(t, func(c *Config) { c.AutoApprove = false })

		requireNoFault(t, soapCall(t, controlURL(e), "SetAVTransportURI", map[string]string{
			"CurrentURI": media.URL(),
		}), "SetAVTransportURI")

		if !e.WaitingForApproval() {
			t.Fatal("emulator is not waiting for approval")
		}
		if got := e.State(); got != StateStopped {
			t.Fatalf("state while waiting = %q, want %q", got, StateStopped)
		}

		// Play is accepted and discarded.
		requireNoFault(t, soapCall(t, controlURL(e), "Play", nil), "Play while waiting")
		if got := e.State(); got != StateStopped {
			t.Fatalf("state after a discarded Play = %q, want %q", got, StateStopped)
		}
		if e.LastPlayRefusal() == "" {
			t.Error("a discarded Play must record why")
		}
		if n := media.getCount(); n != 0 {
			t.Errorf("emulator fetched %d times while waiting, want 0", n)
		}

		postControl(t, e, "/control/approve")

		requireNoFault(t, soapCall(t, controlURL(e), "Play", nil), "Play after approval")
		if got := e.State(); got != StatePlaying {
			t.Fatalf("state after approval = %q, want %q", got, StatePlaying)
		}
		waitFor(t, "the emulator to fetch the media", func() bool { return media.getCount() > 0 })
	})

	t.Run("deny", func(t *testing.T) {
		media := newRawMediaServer(t, headOK, 32*1024)
		e := newTestEmulator(t, func(c *Config) { c.AutoApprove = false })

		requireNoFault(t, soapCall(t, controlURL(e), "SetAVTransportURI", map[string]string{
			"CurrentURI": media.URL(),
		}), "SetAVTransportURI")

		postControl(t, e, "/control/deny")
		if !e.Denied() {
			t.Fatal("emulator did not record the denial")
		}

		requireNoFault(t, soapCall(t, controlURL(e), "Play", nil), "Play after a denial")
		if got := e.State(); got != StateStopped {
			t.Fatalf("state after a denied Play = %q, want %q", got, StateStopped)
		}
		if n := media.getCount(); n != 0 {
			t.Errorf("emulator fetched %d times after a denial, want 0", n)
		}
	})
}

// TestSeekIssuesRangeRequest proves a seek produces a real ranged GET, which
// is what exercises the sender's Range implementation.
func TestSeekIssuesRangeRequest(t *testing.T) {
	const size = 1 << 20
	media := newRawMediaServer(t, headOK, size)
	e := newTestEmulator(t, nil)

	requireNoFault(t, soapCall(t, controlURL(e), "SetAVTransportURI", map[string]string{
		"CurrentURI":         media.URL(),
		"CurrentURIMetaData": didlWithDuration(media.URL(), size),
	}), "SetAVTransportURI")
	requireNoFault(t, soapCall(t, controlURL(e), "Play", nil), "Play")

	// Halfway through a ten-minute track.
	requireNoFault(t, soapCall(t, controlURL(e), "Seek", map[string]string{
		"Unit":   "REL_TIME",
		"Target": "0:05:00",
	}), "Seek")

	want := "bytes=524288-"
	waitFor(t, "the ranged GET", func() bool {
		for _, r := range e.RequestedRanges() {
			if r == want {
				return true
			}
		}
		return false
	})

	found := false
	for _, req := range media.seen() {
		if req.Method == http.MethodGet && req.Range == want {
			found = true
		}
	}
	if !found {
		t.Errorf("media server never saw a GET with Range %q: %+v", want, media.seen())
	}

	// A seek while not playing is refused with 701.
	requireNoFault(t, soapCall(t, controlURL(e), "Stop", nil), "Stop")
	res := soapCall(t, controlURL(e), "Seek", map[string]string{"Unit": "REL_TIME", "Target": "0:01:00"})
	requireFault(t, res, "Seek while STOPPED", errCodeTransitionNotAvail)
}

// TestTransportGetters covers the read-only actions a sender polls.
func TestTransportGetters(t *testing.T) {
	media := newRawMediaServer(t, headOK, 32*1024)
	e := newTestEmulator(t, nil)

	res := soapCall(t, controlURL(e), "GetTransportInfo", nil)
	requireNoFault(t, res, "GetTransportInfo")
	if got := res.args["CurrentTransportState"]; got != StateNoMediaPresent {
		t.Errorf("initial CurrentTransportState = %q, want %q", got, StateNoMediaPresent)
	}

	requireNoFault(t, soapCall(t, controlURL(e), "SetAVTransportURI", map[string]string{
		"CurrentURI":         media.URL(),
		"CurrentURIMetaData": didlWithDuration(media.URL(), 32*1024),
	}), "SetAVTransportURI")

	res = soapCall(t, controlURL(e), "GetTransportInfo", nil)
	requireNoFault(t, res, "GetTransportInfo")
	if got := res.args["CurrentTransportState"]; got != StateStopped {
		t.Errorf("CurrentTransportState after SetAVTransportURI = %q, want %q", got, StateStopped)
	}

	res = soapCall(t, controlURL(e), "GetPositionInfo", nil)
	requireNoFault(t, res, "GetPositionInfo")
	for _, name := range []string{"RelTime", "AbsTime", "TrackDuration"} {
		if res.args[name] == "" {
			t.Errorf("GetPositionInfo did not return %s", name)
		}
	}
	if got, want := res.args["TrackDuration"], "0:10:00.000"; got != want {
		t.Errorf("TrackDuration = %q, want %q", got, want)
	}

	res = soapCall(t, controlURL(e), "GetCurrentTransportActions", nil)
	requireNoFault(t, res, "GetCurrentTransportActions")
	if got, want := res.args["Actions"], "Play,Pause,Stop,Seek"; got != want {
		t.Errorf("Actions = %q, want %q", got, want)
	}

	res = soapCall(t, controlURL(e), "GetProtocolInfo", nil)
	requireNoFault(t, res, "GetProtocolInfo")
	for _, list := range []string{"Source", "Sink"} {
		for _, profile := range []string{
			"http-get:*:video/mp4:*",
			"http-get:*:video/x-matroska:*",
			"http-get:*:audio/mpeg:*",
		} {
			if !strings.Contains(res.args[list], profile) {
				t.Errorf("%s = %q, want it to include %q", list, res.args[list], profile)
			}
		}
	}

	// Pause and Stop move the transport the way a sender expects.
	requireNoFault(t, soapCall(t, controlURL(e), "Play", nil), "Play")
	requireNoFault(t, soapCall(t, controlURL(e), "Pause", nil), "Pause")
	if got := e.State(); got != StatePaused {
		t.Errorf("state after Pause = %q, want %q", got, StatePaused)
	}
	requireNoFault(t, soapCall(t, controlURL(e), "Stop", nil), "Stop")
	if got := e.State(); got != StateStopped {
		t.Errorf("state after Stop = %q, want %q", got, StateStopped)
	}
}

// TestUnknownActionAndInstance checks the standard UPnP faults.
func TestUnknownActionAndInstance(t *testing.T) {
	e := newTestEmulator(t, nil)

	res := soapCall(t, controlURL(e), "NoSuchAction", nil)
	requireFault(t, res, "unknown action", errCodeInvalidAction)

	res = soapCall(t, controlURL(e), "GetTransportInfo", map[string]string{"InstanceID": "7"})
	requireFault(t, res, "GetTransportInfo on instance 7", errCodeInvalidInstanceID)

	// Play with nothing loaded has no contents to play.
	res = soapCall(t, controlURL(e), "Play", nil)
	requireFault(t, res, "Play with no URI", errCodeNoContents)
}

// ---------------------------------------------------------------------------
// subtitles
// ---------------------------------------------------------------------------

// TestSubtitleRequiresSECUserAgent proves the gate described in
// docs/SUBTITLES.md §3.4: a subtitle request without a SEC_ User-Agent is
// refused, and one with it is served.
func TestSubtitleRequiresSECUserAgent(t *testing.T) {
	e := newTestEmulator(t, nil)

	url := "http://" + e.Address() + "/subtitle/english.srt"

	status, body := httpGet(t, url, "")
	if status != http.StatusForbidden {
		t.Fatalf("subtitle without a SEC_ User-Agent returned %d, want 403", status)
	}
	if body == "" {
		t.Error("403 response had no explanation")
	}

	status, body = httpGet(t, url, "SEC_HHP_[TV] Living Room/1.0 UPnP/1.0")
	if status != http.StatusOK {
		t.Fatalf("subtitle with a SEC_ User-Agent returned %d, want 200", status)
	}
	if !strings.Contains(body, "StreamCast emulator subtitle") {
		t.Errorf("subtitle body = %q, want the emulator's canned SRT", body)
	}
}

// TestRegisteredSubtitleURLIsGated proves a registered subtitle URL is gated
// even when its path does not contain "/subtitle".
func TestRegisteredSubtitleURLIsGated(t *testing.T) {
	e := newTestEmulator(t, nil)
	e.RegisterSubtitleURL("http://example.invalid/m/tok/sidecar.srt")

	url := "http://" + e.Address() + "/m/tok/sidecar.srt"

	if status, _ := httpGet(t, url, "StreamCast/1.0"); status != http.StatusForbidden {
		t.Fatalf("registered subtitle without SEC_ returned %d, want 403", status)
	}
	if status, _ := httpGet(t, url, "SEC_HHP_[TV] Living Room/1.0"); status != http.StatusOK {
		t.Fatalf("registered subtitle with SEC_ returned %d, want 200", status)
	}
}

// TestSubtitleFetchSendsSECUserAgent proves the emulator fetches a subtitle
// advertised in Samsung's sec:CaptionInfoEx extension, and that its own
// request carries the SEC_ User-Agent a real renderer sends.
func TestSubtitleFetchSendsSECUserAgent(t *testing.T) {
	media := newRawMediaServer(t, headOK, 32*1024)
	e := newTestEmulator(t, nil)

	subtitleURL := "http://" + e.Address() + "/subtitle/english.srt"
	metadata := fmt.Sprintf(`<DIDL-Lite xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/" `+
		`xmlns:sec="http://www.sec.co.kr/">`+
		`<item id="0" parentID="0" restricted="1">`+
		`<res protocolInfo="http-get:*:video/mp4:*" duration="0:10:00.000">%s</res>`+
		`<sec:CaptionInfoEx sec:type="srt" protocolInfo="http-get:*:application/x-srt:*">%s</sec:CaptionInfoEx>`+
		`</item></DIDL-Lite>`, media.URL(), subtitleURL)

	requireNoFault(t, soapCall(t, controlURL(e), "SetAVTransportURI", map[string]string{
		"CurrentURI":         media.URL(),
		"CurrentURIMetaData": metadata,
	}), "SetAVTransportURI")
	requireNoFault(t, soapCall(t, controlURL(e), "Play", nil), "Play")

	waitFor(t, "the subtitle fetch", func() bool {
		for _, req := range e.MediaRequests() {
			if req.Kind == kindSubtitle {
				return true
			}
		}
		return false
	})

	var subtitle MediaRequest
	for _, req := range e.MediaRequests() {
		if req.Kind == kindSubtitle {
			subtitle = req
		}
	}
	if subtitle.URL != subtitleURL {
		t.Errorf("subtitle request URL = %q, want %q", subtitle.URL, subtitleURL)
	}
	// The emulator's own subtitle endpoint only answers a SEC_ User-Agent, so
	// a 200 proves the outbound request carried one.
	if subtitle.Status != http.StatusOK {
		t.Errorf("subtitle fetch returned %d, want 200 (the emulator must send a SEC_ User-Agent)", subtitle.Status)
	}
}

// ---------------------------------------------------------------------------
// housekeeping
// ---------------------------------------------------------------------------

// TestStartStopLifecycle covers the basic lifecycle contract.
func TestStartStopLifecycle(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Address = "127.0.0.1:0"
	cfg.SSDPAddress = "127.0.0.1:0"
	cfg.SSDPTarget = newUDPSink(t).LocalAddr().String()
	cfg.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))

	e, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if e.Address() != "" || e.DescriptionURL() != "" {
		t.Fatal("Address and DescriptionURL must be empty before Start")
	}

	if err := e.Start(t.Context()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := e.Start(t.Context()); err == nil {
		t.Error("second Start should fail")
	}
	if e.DescriptionURL() == "" {
		t.Error("DescriptionURL is empty after Start")
	}

	if err := e.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if err := e.Stop(); err != nil {
		t.Fatalf("second Stop: %v", err)
	}
	if _, err := net.DialTimeout("tcp", e.Address(), 200*time.Millisecond); err == nil {
		t.Error("HTTP listener is still accepting connections after Stop")
	}
}

// TestInvalidConfigIsRejected checks that New reports bad configuration
// instead of failing later in a way that looks like a protocol bug.
func TestInvalidConfigIsRejected(t *testing.T) {
	if _, err := New(Config{DescriptionPath: "dmr/description.xml"}); err == nil {
		t.Error("New accepted a DescriptionPath without a leading slash")
	}
	if _, err := New(Config{ControlPath: "control"}); err == nil {
		t.Error("New accepted a ControlPath without a leading slash")
	}
	if _, err := New(Config{SSDPTarget: "not-an-address"}); err == nil {
		t.Error("New accepted an unresolvable SSDPTarget")
	}
}
