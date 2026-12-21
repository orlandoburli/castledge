package media

import (
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
)

// TestDLNAHeaderCasingIsPreserved checks the DLNA headers reach the wire in
// the exact camelCase the specification uses.
//
// Go's http.Header.Set canonicalises a key, which turns
// "contentFeatures.dlna.org" into "Contentfeatures.dlna.org". Samsung's
// firmware is case-sensitive about these headers and ignores them
// otherwise, so the casing has to survive to the wire.
//
// This test reads the raw bytes off a socket, because an HTTP client would
// hide the difference.
func TestDLNAHeaderCasingIsPreserved(t *testing.T) {
	registry := NewRegistry()
	session, err := registry.Create()
	if err != nil {
		t.Fatalf("create session: %v", err)
	}

	path := testFile(t, 1024)
	src, err := NewFileSource(path)
	if err != nil {
		t.Fatalf("new file source: %v", err)
	}
	headers := map[string]string{
		"contentFeatures.dlna.org": "DLNA.ORG_OP=01;DLNA.ORG_CI=0",
	}
	id, err := session.Register(src, headers)
	if err != nil {
		t.Fatalf("register: %v", err)
	}

	srv := NewServer(registry, nil)
	srv.SetDLNAHeaders(map[string]string{
		"transferMode.dlna.org": "Streaming",
	})
	mux := http.NewServeMux()
	srv.RegisterHandler(mux)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	go http.Serve(ln, mux)

	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()

	req := "GET /m/" + session.Token + "/" + id + " HTTP/1.1\r\n" +
		"Host: " + ln.Addr().String() + "\r\n" +
		"Connection: close\r\n\r\n"
	if _, err := io.WriteString(conn, req); err != nil {
		t.Fatalf("write: %v", err)
	}

	buf := make([]byte, 4096)
	n, err := conn.Read(buf)
	if err != nil && n == 0 {
		t.Fatalf("read: %v", err)
	}
	raw := string(buf[:n])

	for _, want := range []string{
		"contentFeatures.dlna.org:",
		"transferMode.dlna.org:",
	} {
		if !strings.Contains(raw, want) {
			t.Errorf("the response does not contain %q\n---\n%s\n---", want, raw)
		}
	}
	// The canonicalised forms must be absent.
	for _, unwanted := range []string{
		"Contentfeatures.dlna.org:",
		"Transfermode.dlna.org:",
	} {
		if strings.Contains(raw, unwanted) {
			t.Errorf("the response contains the canonicalised %q, which Samsung ignores\n---\n%s\n---", unwanted, raw)
		}
	}
}
