package ssdp

import (
	"strings"
	"testing"
)

// TestParseMessageReply checks an M-SEARCH response is parsed.
func TestParseMessageReply(t *testing.T) {
	raw := "HTTP/1.1 200 OK\r\n" +
		"CACHE-CONTROL: max-age=1800\r\n" +
		"EXT:\r\n" +
		"LOCATION: http://192.168.1.50:9197/dmr\r\n" +
		"SERVER: Samsung/1.0 (Linux/3.0)\r\n" +
		"ST: urn:schemas-upnp-org:device:MediaRenderer:1\r\n" +
		"USN: uuid:8c8f9c52-1f3d-4e2a-9b77-2a5c9d1e4f30::urn:schemas-upnp-org:device:MediaRenderer:1\r\n" +
		"\r\n"

	msg, ok := parseMessage(raw)
	if !ok {
		t.Fatal("parseMessage did not accept an M-SEARCH reply")
	}
	if msg.Type != "M-SEARCH" {
		t.Errorf("Type = %q, want M-SEARCH", msg.Type)
	}
	if msg.Location != "http://192.168.1.50:9197/dmr" {
		t.Errorf("Location = %q", msg.Location)
	}
	if msg.UUID != "8c8f9c52-1f3d-4e2a-9b77-2a5c9d1e4f30" {
		t.Errorf("UUID = %q, want the bare uuid without the target suffix", msg.UUID)
	}
}

// TestParseMessageNotify checks a NOTIFY broadcast is parsed.
//
// This is the path Samsung TVs actually use: they ignore M-SEARCH and only
// broadcast NOTIFY.
func TestParseMessageNotify(t *testing.T) {
	raw := "NOTIFY * HTTP/1.1\r\n" +
		"HOST: 239.255.255.250:1900\r\n" +
		"CACHE-CONTROL: max-age=1800\r\n" +
		"LOCATION: http://192.168.1.158:9197/dmr\r\n" +
		"NT: urn:schemas-upnp-org:device:MediaRenderer:1\r\n" +
		"NTS: ssdp:alive\r\n" +
		"SERVER: SHP, UPnP/1.0, Samsung UPnP SDK/1.0\r\n" +
		"USN: uuid:bd50ada8-da36-49b2-9363-7fbe8a747b1d::upnp:rootdevice\r\n" +
		"\r\n"

	msg, ok := parseMessage(raw)
	if !ok {
		t.Fatal("parseMessage did not accept a NOTIFY")
	}
	if msg.Type != "NOTIFY" {
		t.Errorf("Type = %q, want NOTIFY", msg.Type)
	}
	// A NOTIFY carries the target in NT, not ST.
	if msg.ST != "urn:schemas-upnp-org:device:MediaRenderer:1" {
		t.Errorf("ST = %q, want the NT value", msg.ST)
	}
	if msg.Location != "http://192.168.1.158:9197/dmr" {
		t.Errorf("Location = %q", msg.Location)
	}
	if msg.UUID != "bd50ada8-da36-49b2-9363-7fbe8a747b1d" {
		t.Errorf("UUID = %q", msg.UUID)
	}
}

// TestParseMessageRejects checks malformed input is refused.
func TestParseMessageRejects(t *testing.T) {
	for name, raw := range map[string]string{
		"empty":        "",
		"not ssdp":     "HELLO\r\n\r\n",
		"http get":     "GET / HTTP/1.1\r\n\r\n",
		"headers only": "HTTP/1.1 200 OK\r\n",
	} {
		if _, ok := parseMessage(raw); ok {
			t.Errorf("parseMessage accepted %s", name)
		}
	}
}

// TestUUIDFromUSN checks the device identity is extracted correctly.
//
// Only the UUID identifies the device. The target suffix varies per
// announcement, so a device seen under several search targets must produce
// one identity, not several.
func TestUUIDFromUSN(t *testing.T) {
	tests := map[string]string{
		"uuid:abc-123::urn:schemas-upnp-org:device:MediaRenderer:1": "abc-123",
		"uuid:abc-123::upnp:rootdevice":                             "abc-123",
		"uuid:abc-123":                                              "abc-123",
		"abc-123":                                                   "abc-123",
		"":                                                          "",
	}
	for usn, want := range tests {
		if got := uuidFromUSN(usn); got != want {
			t.Errorf("uuidFromUSN(%q) = %q, want %q", usn, got, want)
		}
	}
}

// TestSearchTargets checks the vendor targets are present.
//
// The generic MediaRenderer target alone will not find a Samsung that only
// advertises its own service type.
func TestSearchTargets(t *testing.T) {
	joined := strings.Join(SearchTargets, " ")
	for _, want := range []string{
		"urn:schemas-upnp-org:device:MediaRenderer:1",
		"upnp:rootdevice",
		"urn:lge-com:service:webos-second-screen:1",
		"urn:samsung.com:service:MultiScreenService:1",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("SearchTargets is missing %q", want)
		}
	}
}

// TestDispatchDedupes checks a repeated announcement is not re-delivered.
//
// With ssdp:all a device emits several messages, and it re-announces
// periodically. The callback should fire once per device per window.
func TestDispatchDedupes(t *testing.T) {
	l := NewListener(nil, 0, 3)

	var count int
	l.OnDevice(func(Message) { count++ })

	msg := Message{
		USN:      "uuid:abc-123::upnp:rootdevice",
		Location: "http://192.168.1.50:9197/dmr",
		Type:     "NOTIFY",
	}

	l.dispatch(msg, nil)
	l.dispatch(msg, nil)
	l.dispatch(msg, nil)

	if count != 1 {
		t.Errorf("callback fired %d times, want 1", count)
	}
}
