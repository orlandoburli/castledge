package media

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// testFile writes a temporary file of the given size and returns its path.
func testFile(t *testing.T, size int) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "sample.bin")
	data := make([]byte, size)
	for i := range data {
		data[i] = byte(i % 251)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write test file: %v", err)
	}
	return path
}

// newTestServer returns a media server with one registered resource.
func newTestServer(t *testing.T, size int) (*httptest.Server, *Session) {
	t.Helper()
	path := testFile(t, size)

	src, err := NewFileSource(path)
	if err != nil {
		t.Fatalf("new file source: %v", err)
	}

	registry := NewRegistry()
	session, err := registry.Create()
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	if _, err := session.Register(src, nil); err != nil {
		t.Fatalf("register: %v", err)
	}

	srv := NewServer(registry, nil)
	mux := http.NewServeMux()
	srv.RegisterHandler(mux)

	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return ts, session
}

// resourceURL builds the URL for the registered resource.
func resourceURL(ts *httptest.Server, session *Session) string {
	// The first registered resource has a known id only through the
	// session, so look it up the same way the server does.
	for _, id := range session.resourceIDs() {
		return fmt.Sprintf("%s/m/%s/%s", ts.URL, session.Token, id)
	}
	return ""
}

// TestServeWholeFile checks a plain GET returns the whole file.
func TestServeWholeFile(t *testing.T) {
	const size = 4096
	ts, session := newTestServer(t, size)
	url := resourceURL(ts, session)

	resp, err := http.Get(url)
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if got := resp.Header.Get("Accept-Ranges"); got != "bytes" {
		t.Errorf("Accept-Ranges = %q, want \"bytes\"", got)
	}
	if resp.ContentLength != size {
		t.Errorf("Content-Length = %d, want %d", resp.ContentLength, size)
	}
	if got := resp.Header.Get("transferMode.dlna.org"); got != "Streaming" {
		t.Errorf("transferMode.dlna.org = %q, want \"Streaming\"", got)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if len(body) != size {
		t.Fatalf("body length = %d, want %d", len(body), size)
	}
}

// TestServeRange checks a Range request returns 206 with the right slice.
func TestServeRange(t *testing.T) {
	const size = 4096
	ts, session := newTestServer(t, size)
	url := resourceURL(ts, session)

	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Range", "bytes=100-199")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET with range: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusPartialContent {
		t.Fatalf("status = %d, want 206", resp.StatusCode)
	}
	wantCR := fmt.Sprintf("bytes 100-199/%d", size)
	if got := resp.Header.Get("Content-Range"); got != wantCR {
		t.Errorf("Content-Range = %q, want %q", got, wantCR)
	}
	if resp.ContentLength != 100 {
		t.Errorf("Content-Length = %d, want 100", resp.ContentLength)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if len(body) != 100 {
		t.Fatalf("body length = %d, want 100", len(body))
	}
	// The bytes must be the right ones.
	for i, b := range body {
		if want := byte((100 + i) % 251); b != want {
			t.Fatalf("body[%d] = %d, want %d", i, b, want)
		}
	}
}

// TestServeHead checks HEAD returns the headers without a body.
//
// Some Samsung firmware probes the URL with HEAD before accepting the
// media, and a HEAD with a zero Content-Length makes the TV refuse to play.
func TestServeHead(t *testing.T) {
	const size = 4096
	ts, session := newTestServer(t, size)
	url := resourceURL(ts, session)

	resp, err := http.Head(url)
	if err != nil {
		t.Fatalf("HEAD: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if resp.ContentLength != size {
		t.Errorf("Content-Length = %d, want %d (a zero length breaks Samsung)", resp.ContentLength, size)
	}
	body, _ := io.ReadAll(resp.Body)
	if len(body) != 0 {
		t.Errorf("HEAD returned %d bytes of body, want 0", len(body))
	}
}

// TestUnsatisfiableRange checks a 416 with a Content-Range header.
func TestUnsatisfiableRange(t *testing.T) {
	ts, session := newTestServer(t, 1024)
	url := resourceURL(ts, session)

	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Range", "bytes=99999-")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusRequestedRangeNotSatisfiable {
		t.Fatalf("status = %d, want 416", resp.StatusCode)
	}
	if got := resp.Header.Get("Content-Range"); !strings.HasSuffix(got, "/1024") {
		t.Errorf("Content-Range = %q, want it to end with /1024", got)
	}
}

// TestUnknownSessionIsNotFound checks a stale URL stops working.
//
// When a session is torn down its route must be gone, not merely unused.
func TestUnknownSessionIsNotFound(t *testing.T) {
	ts, session := newTestServer(t, 1024)
	url := resourceURL(ts, session)

	// A token that was never issued.
	bad := strings.Replace(url, session.Token, "deadbeefdeadbeefdeadbeefdeadbeef", 1)
	resp, err := http.Get(bad)
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", resp.StatusCode)
	}
}

// TestNoTraversal checks the URL shape cannot express a path.
func TestNoTraversal(t *testing.T) {
	ts, _ := newTestServer(t, 1024)

	for _, path := range []string{
		"/m/../../etc/passwd",
		"/m/token/../../../etc/passwd",
		"/m/token/%2e%2e%2f%2e%2e%2fetc%2fpasswd",
		"/m/token/subdir/file",
		"/m/",
		"/m/token",
	} {
		resp, err := http.Get(ts.URL + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("GET %s: status = %d, want 404", path, resp.StatusCode)
		}
		if strings.Contains(string(body), "root:") {
			t.Errorf("GET %s: response leaked file contents", path)
		}
	}
}

// TestMethodNotAllowed checks unsupported methods are refused.
func TestMethodNotAllowed(t *testing.T) {
	ts, session := newTestServer(t, 1024)
	url := resourceURL(ts, session)

	req, err := http.NewRequest(http.MethodPost, url, nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", resp.StatusCode)
	}
}
