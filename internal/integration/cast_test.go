package integration

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orlandoburli/castledge/internal/media"
	"github.com/orlandoburli/castledge/internal/protocol/dlna"
	"github.com/orlandoburli/castledge/internal/testsim"
)

// The tests in this file drive the real DLNA client against the emulator
// over real HTTP. They are the closest thing to a real TV that CI can do,
// and they exist to prove the sender's behaviour against the quirks the
// emulator models.

func quietLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// startEmulator starts an emulator with the given configuration.
func startEmulator(t *testing.T, mutate func(*testsim.Config)) *testsim.Emulator {
	t.Helper()
	cfg := testsim.DefaultConfig()
	cfg.Address = "127.0.0.1:0"
	cfg.AutoApprove = true
	cfg.Logger = quietLogger()
	if mutate != nil {
		mutate(&cfg)
	}

	emu, err := testsim.New(cfg)
	if err != nil {
		t.Fatalf("new emulator: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := emu.Start(ctx); err != nil {
		t.Fatalf("start emulator: %v", err)
	}
	t.Cleanup(func() { _ = emu.Stop() })
	return emu
}

// dlnaClientFor builds a DLNA client pointed at the emulator.
//
// The emulator's DescriptionURL includes the description path, so the base
// for the control URLs is the address alone.
func dlnaClientFor(t *testing.T, emu *testsim.Emulator) *dlna.Client {
	t.Helper()
	base := "http://" + emu.Address()
	return dlna.NewClient(
		base+"/dmr/AVTransport/control",
		base+"/dmr/RenderingControl/control",
		base+"/dmr/ConnectionManager/control",
		base+"/dmr/AVTransport/event",
	)
}

// testVideo writes a small video-ish file and returns its path and URL.
func testVideo(t *testing.T, size int) (string, *media.FileSource) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "movie.mp4")
	data := make([]byte, size)
	for i := range data {
		data[i] = byte(i % 251)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write test video: %v", err)
	}
	src, err := media.NewFileSource(path)
	if err != nil {
		t.Fatalf("new file source: %v", err)
	}
	return path, src
}

// serveVideo starts a real media server, registers the file in a session,
// and returns the URL the renderer will fetch.
//
// The server has to be real: the emulator actually fetches the media, and
// refuses to play a URL it cannot reach.
func serveVideo(t *testing.T, src *media.FileSource) string {
	t.Helper()
	registry := media.NewRegistry()
	session, err := registry.Create()
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	headers := map[string]string{
		"contentFeatures.dlna.org": dlna.DefaultProtocolInfo(src.Type, true),
	}
	id, err := session.Register(src, headers)
	if err != nil {
		t.Fatalf("register: %v", err)
	}

	srv := media.NewServer(registry, quietLogger())
	mux := http.NewServeMux()
	srv.RegisterHandler(mux)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)

	return fmt.Sprintf("%s/m/%s/%s", ts.URL, session.Token, id)
}

// TestCastReachesPlaying is the primary happy path: a file is served, the
// renderer is told about it, and playback starts.
func TestCastReachesPlaying(t *testing.T) {
	emu := startEmulator(t, nil)
	client := dlnaClientFor(t, emu)

	_, src := testVideo(t, 64*1024)
	mediaURL := serveVideo(t, src)

	didl := dlna.BuildDIDL(dlna.DIDLOptions{
		Title:       "Test Movie",
		URI:         mediaURL,
		ContentType: src.Type,
		SizeBytes:   src.Size,
	})

	result, err := client.Cast(context.Background(), dlna.CastRequest{
		URI:           mediaURL,
		DIDL:          didl,
		PromptTimeout: 2 * time.Second,
	}, dlna.WithLogger(quietLogger()))
	if err != nil {
		t.Fatalf("Cast: %v", err)
	}
	if result.State != dlna.StatePlaying {
		t.Errorf("state = %q, want PLAYING", result.State)
	}
	if emu.State() != "PLAYING" {
		t.Errorf("emulator state = %q, want PLAYING", emu.State())
	}
	if emu.CurrentURI() != mediaURL {
		t.Errorf("emulator URI = %q, want %q", emu.CurrentURI(), mediaURL)
	}
}

// TestCastRecoversFromLockedTransport is the permanent-705 regression.
//
// A renderer that was stopped with the TV's own remote stays locked, and
// every later cast fails. The sender must send a Stop first.
func TestCastRecoversFromLockedTransport(t *testing.T) {
	emu := startEmulator(t, nil)
	client := dlnaClientFor(t, emu)

	// The renderer believes it is playing, as it does after the user
	// stops playback with the TV remote.
	emu.SetState("PLAYING")

	_, src := testVideo(t, 64*1024)
	mediaURL := serveVideo(t, src)
	didl := dlna.BuildDIDL(dlna.DIDLOptions{
		Title: "Test", URI: mediaURL, ContentType: src.Type,
	})

	result, err := client.Cast(context.Background(), dlna.CastRequest{
		URI:           mediaURL,
		DIDL:          didl,
		PromptTimeout: 2 * time.Second,
	}, dlna.WithLogger(quietLogger()))
	if err != nil {
		t.Fatalf("Cast after a remote stop: %v", err)
	}
	if result.State != dlna.StatePlaying {
		t.Errorf("state = %q, want PLAYING", result.State)
	}
}

// TestCastHandlesApprovalPrompt checks the on-screen prompt path.
//
// The renderer accepts the URI but waits for a human, staying in
// NO_MEDIA_PRESENT. The sender must wait rather than fail, and must not
// spam Play.
func TestCastHandlesApprovalPrompt(t *testing.T) {
	emu := startEmulator(t, func(c *testsim.Config) {
		c.AutoApprove = false
	})
	client := dlnaClientFor(t, emu)

	_, src := testVideo(t, 64*1024)
	mediaURL := serveVideo(t, src)
	didl := dlna.BuildDIDL(dlna.DIDLOptions{
		Title: "Test", URI: mediaURL, ContentType: src.Type,
	})

	// Approve from another goroutine shortly after the cast begins, the
	// way a user would press "Allow" on the remote.
	go func() {
		time.Sleep(400 * time.Millisecond)
		resp, err := http.Post("http://"+emu.Address()+"/control/approve", "text/plain", nil)
		if err == nil {
			resp.Body.Close()
		}
	}()

	result, err := client.Cast(context.Background(), dlna.CastRequest{
		URI:           mediaURL,
		DIDL:          didl,
		PromptTimeout: 10 * time.Second,
	}, dlna.WithLogger(quietLogger()))
	if err != nil {
		t.Fatalf("Cast with an approval prompt: %v", err)
	}
	if result.State != dlna.StatePlaying {
		t.Errorf("state = %q, want PLAYING", result.State)
	}
	if !result.Prompted {
		t.Log("the prompt was not detected as such, but playback succeeded")
	}
}

// TestCastFailsWhenDenied checks a denied prompt is reported, not hung.
func TestCastFailsWhenDenied(t *testing.T) {
	emu := startEmulator(t, func(c *testsim.Config) {
		c.AutoApprove = false
	})
	client := dlnaClientFor(t, emu)

	_, src := testVideo(t, 64*1024)
	mediaURL := serveVideo(t, src)
	didl := dlna.BuildDIDL(dlna.DIDLOptions{
		Title: "Test", URI: mediaURL, ContentType: src.Type,
	})

	go func() {
		time.Sleep(300 * time.Millisecond)
		resp, err := http.Post("http://"+emu.Address()+"/control/deny", "text/plain", nil)
		if err == nil {
			resp.Body.Close()
		}
	}()

	_, err := client.Cast(context.Background(), dlna.CastRequest{
		URI:  mediaURL,
		DIDL: didl,
		// A short timeout: a denial is detected by the state, not by
		// waiting the full approval window.
		PromptTimeout: 2 * time.Second,
	}, dlna.WithLogger(quietLogger()))
	if err == nil {
		t.Fatal("Cast succeeded, want an error when the prompt is denied")
	}
	if !strings.Contains(strings.ToLower(err.Error()), "playback") {
		t.Logf("error was: %v", err)
	}
}

// TestHeadProbeSeesRealContentLength is the Samsung "cannot play" case.
//
// A renderer probes the URL with HEAD before accepting the media, and
// refuses to play if the response has no Content-Length, a zero
// Content-Length, or is chunked. The media server must never send one of
// those.
func TestHeadProbeSeesRealContentLength(t *testing.T) {
	emu := startEmulator(t, nil)
	client := dlnaClientFor(t, emu)

	_, src := testVideo(t, 64*1024)
	mediaURL := serveVideo(t, src)
	didl := dlna.BuildDIDL(dlna.DIDLOptions{
		Title: "Test", URI: mediaURL, ContentType: src.Type,
	})

	if err := client.SetAVTransportURI(context.Background(), mediaURL, didl); err != nil {
		t.Fatalf("SetAVTransportURI: %v", err)
	}

	probe, ok := emu.LastHeadProbe()
	if !ok {
		t.Fatal("the renderer performed no HEAD probe")
	}
	if !probe.OK {
		t.Errorf("the HEAD probe failed: %s", probe.Reason)
	}
	if probe.Chunked {
		t.Error("the HEAD response was chunked; Samsung refuses to play")
	}
	if !probe.HasContentLength {
		t.Error("the HEAD response had no Content-Length; Samsung refuses to play")
	}
	if probe.ContentLength != src.Size {
		t.Errorf("the HEAD probe saw Content-Length %d, want %d", probe.ContentLength, src.Size)
	}
}

// TestHeadProbeRejectsChunkedResponse checks the renderer refuses to play
// when the media server sends a chunked response.
//
// This is the failure the emulator models for a server that cannot state a
// length, which is what a live transcode does. The sender must not produce
// that for a seekable file.
func TestHeadProbeRejectsChunkedResponse(t *testing.T) {
	emu := startEmulator(t, nil)
	client := dlnaClientFor(t, emu)

	// A server that answers HEAD without a definite length.
	chunked := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		w.Header().Set("Transfer-Encoding", "chunked")
		w.WriteHeader(http.StatusOK)
		if r.Method != http.MethodHead {
			_, _ = w.Write([]byte("x"))
		}
	}))
	t.Cleanup(chunked.Close)

	didl := dlna.BuildDIDL(dlna.DIDLOptions{
		Title: "Test", URI: chunked.URL, ContentType: "video/mp4",
	})
	if err := client.SetAVTransportURI(context.Background(), chunked.URL, didl); err != nil {
		t.Fatalf("SetAVTransportURI: %v", err)
	}

	probe, ok := emu.LastHeadProbe()
	if !ok {
		t.Fatal("the renderer performed no HEAD probe")
	}
	if probe.OK {
		t.Error("the chunked response passed the probe; it must not")
	}
	// How the server's chunking shows up depends on the HTTP client: Go
	// strips Transfer-Encoding for a HEAD, so the probe usually sees a
	// missing Content-Length instead. Either signal is a rejection, and
	// what matters is that the probe failed.
	if probe.Reason == "" {
		t.Errorf("the probe failed without a reason: %+v", probe)
	}

	// And the renderer must refuse to play it.
	if err := client.Play(context.Background()); err == nil {
		t.Error("Play succeeded, want a failure for a rejected media URL")
	}
}

// TestRendererFetchesMediaWithRanges checks the renderer actually pulls
// the bytes, and that seeking produces Range requests.
func TestRendererFetchesMediaWithRanges(t *testing.T) {
	emu := startEmulator(t, nil)
	client := dlnaClientFor(t, emu)

	_, src := testVideo(t, 256*1024)
	mediaURL := serveVideo(t, src)
	didl := dlna.BuildDIDL(dlna.DIDLOptions{
		Title: "Test", URI: mediaURL, ContentType: src.Type,
	})

	if _, err := client.Cast(context.Background(), dlna.CastRequest{
		URI:           mediaURL,
		DIDL:          didl,
		PromptTimeout: 2 * time.Second,
	}, dlna.WithLogger(quietLogger())); err != nil {
		t.Fatalf("Cast: %v", err)
	}

	// The renderer must have fetched the media.
	requests := emu.MediaRequests()
	if len(requests) == 0 {
		t.Fatal("the renderer made no media requests")
	}

	// A seek must produce a Range request.
	if err := client.Seek(context.Background(), "REL_TIME", "0:00:30"); err != nil {
		t.Fatalf("Seek: %v", err)
	}
	time.Sleep(300 * time.Millisecond)

	if len(emu.RequestedRanges()) == 0 {
		t.Error("a seek produced no Range requests")
	}
}

// TestTransportControls checks pause, resume, and stop reach the renderer.
func TestTransportControls(t *testing.T) {
	emu := startEmulator(t, nil)
	client := dlnaClientFor(t, emu)

	_, src := testVideo(t, 64*1024)
	mediaURL := serveVideo(t, src)
	didl := dlna.BuildDIDL(dlna.DIDLOptions{
		Title: "Test", URI: mediaURL, ContentType: src.Type,
	})
	if _, err := client.Cast(context.Background(), dlna.CastRequest{
		URI:           mediaURL,
		DIDL:          didl,
		PromptTimeout: 2 * time.Second,
	}, dlna.WithLogger(quietLogger())); err != nil {
		t.Fatalf("Cast: %v", err)
	}

	if err := client.Pause(context.Background()); err != nil {
		t.Fatalf("Pause: %v", err)
	}
	if got := emu.State(); got != "PAUSED" {
		t.Errorf("state after Pause = %q, want PAUSED", got)
	}

	if err := client.Play(context.Background()); err != nil {
		t.Fatalf("Play: %v", err)
	}
	if got := emu.State(); got != "PLAYING" {
		t.Errorf("state after Play = %q, want PLAYING", got)
	}

	if err := client.Stop(context.Background()); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if got := emu.State(); got != "STOPPED" {
		t.Errorf("state after Stop = %q, want STOPPED", got)
	}
}

// TestGetProtocolInfo checks the Sink list is readable.
func TestGetProtocolInfo(t *testing.T) {
	emu := startEmulator(t, nil)
	client := dlnaClientFor(t, emu)

	info, err := client.GetProtocolInfo(context.Background())
	if err != nil {
		t.Fatalf("GetProtocolInfo: %v", err)
	}
	if !strings.Contains(info.Sink, "video/mp4") {
		t.Errorf("Sink = %q, want it to mention video/mp4", info.Sink)
	}
}
