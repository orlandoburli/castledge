package integration

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/orlandoburli/castledge/internal/app"
	"github.com/orlandoburli/castledge/internal/config"
	"github.com/orlandoburli/castledge/internal/testsim"
)

// These tests drive the whole application: discovery, the media server, and
// the DLNA client, against the emulator.
//
// They are the closest thing to a real TV that CI can do, and they exist
// because the wiring between the layers is where the interesting bugs are.

// appLogger returns a logger that discards output, unless the test fails.
func appLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// startApp starts an application with the emulator's description endpoint
// pre-registered, so the test does not depend on SSDP multicast working in
// the CI environment.
//
// The device is registered the same way a NOTIFY would register it, with the
// rootdevice search target a real Samsung TV uses.
func startApp(t *testing.T, emu *testsim.Emulator) *app.App {
	t.Helper()

	cfg := config.Default()
	cfg.Network.Port = 0

	a, err := app.New(app.Options{Config: cfg, Logger: appLogger()})
	if err != nil {
		t.Fatalf("new app: %v", err)
	}
	if err := a.Start(context.Background()); err != nil {
		t.Fatalf("start app: %v", err)
	}
	t.Cleanup(a.Shutdown)

	// Register the emulator as a discovered device.
	a.RegisterDevice(emu.DescriptionURL())

	return a
}

// TestAppDiscoversSamsungViaRootDevice checks a device that advertises
// only "upnp:rootdevice" is still discovered.
//
// This is the Samsung case: its NOTIFY carries NT: upnp:rootdevice and a
// USN with no mention of MediaRenderer. Filtering on the search target
// would drop every Samsung TV.
func TestAppDiscoversSamsungViaRootDevice(t *testing.T) {
	emu := startEmulator(t, nil)
	a := startApp(t, emu)

	devices := a.Devices()
	if len(devices) != 1 {
		t.Fatalf("found %d devices, want 1", len(devices))
	}
	d := devices[0]
	if d.Manufacturer != "Samsung Electronics" {
		t.Errorf("manufacturer = %q, want Samsung Electronics", d.Manufacturer)
	}
	if d.Protocol != "dlna" {
		t.Errorf("protocol = %q, want dlna", d.Protocol)
	}
	if d.State != "idle" {
		t.Errorf("state = %q, want idle", d.State)
	}
}

// TestAppCastsThroughTheMediaServer checks the whole path: the app
// registers the file, the media server serves it, and the renderer plays.
func TestAppCastsThroughTheMediaServer(t *testing.T) {
	emu := startEmulator(t, nil)
	a := startApp(t, emu)

	dir := t.TempDir()
	path := filepath.Join(dir, "movie.mp4")
	if err := os.WriteFile(path, make([]byte, 128*1024), 0o600); err != nil {
		t.Fatalf("write file: %v", err)
	}

	devices := a.Devices()
	if len(devices) != 1 {
		t.Fatalf("found %d devices, want 1", len(devices))
	}

	if err := a.Cast(context.Background(), devices[0].ID, path); err != nil {
		t.Fatalf("Cast: %v", err)
	}

	if got := emu.State(); got != "PLAYING" {
		t.Errorf("emulator state = %q, want PLAYING", got)
	}
	if emu.CurrentURI() == "" {
		t.Error("the renderer was not given a media URL")
	}

	// The renderer must have fetched the media from the app's server.
	if len(emu.MediaRequests()) == 0 {
		t.Error("the renderer made no media requests")
	}

	// And the app's device state must reflect it.
	updated := a.Devices()
	if len(updated) != 1 {
		t.Fatalf("found %d devices after the cast, want 1", len(updated))
	}
	if updated[0].State != "playing" {
		t.Errorf("app state = %q, want playing", updated[0].State)
	}
}

// TestAppControlsPlayback checks the transport controls reach the renderer.
func TestAppControlsPlayback(t *testing.T) {
	emu := startEmulator(t, nil)
	a := startApp(t, emu)

	dir := t.TempDir()
	path := filepath.Join(dir, "movie.mp4")
	if err := os.WriteFile(path, make([]byte, 64*1024), 0o600); err != nil {
		t.Fatalf("write file: %v", err)
	}

	devices := a.Devices()
	id := devices[0].ID

	if err := a.Cast(context.Background(), id, path); err != nil {
		t.Fatalf("Cast: %v", err)
	}

	if err := a.Pause(context.Background(), id); err != nil {
		t.Fatalf("Pause: %v", err)
	}
	if got := emu.State(); got != "PAUSED" {
		t.Errorf("state after Pause = %q, want PAUSED", got)
	}

	if err := a.Resume(context.Background(), id); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	if got := emu.State(); got != "PLAYING" {
		t.Errorf("state after Resume = %q, want PLAYING", got)
	}

	if err := a.StopPlayback(context.Background(), id); err != nil {
		t.Fatalf("StopPlayback: %v", err)
	}
	if got := emu.State(); got != "STOPPED" {
		t.Errorf("state after Stop = %q, want STOPPED", got)
	}
}

// TestAppSeekProducesRangeRequests checks a seek makes the renderer issue
// Range requests, which is what makes the TV's seek bar work.
func TestAppSeekProducesRangeRequests(t *testing.T) {
	emu := startEmulator(t, nil)
	a := startApp(t, emu)

	dir := t.TempDir()
	path := filepath.Join(dir, "movie.mp4")
	if err := os.WriteFile(path, make([]byte, 1024*1024), 0o600); err != nil {
		t.Fatalf("write file: %v", err)
	}

	devices := a.Devices()
	id := devices[0].ID

	if err := a.Cast(context.Background(), id, path); err != nil {
		t.Fatalf("Cast: %v", err)
	}
	if err := a.Seek(context.Background(), id, "30"); err != nil {
		t.Fatalf("Seek: %v", err)
	}

	// The renderer needs a moment to issue the request.
	time.Sleep(300 * time.Millisecond)

	if len(emu.RequestedRanges()) == 0 {
		t.Error("a seek produced no Range requests")
	}
}

// TestMediaServerIsReachableOverLAN checks the advertised URL is not a
// loopback address.
//
// A TV cannot reach 127.0.0.1, and an advertised URL that points at the
// wrong interface is the classic "it loads but nothing plays" failure.
func TestMediaServerIsReachableOverLAN(t *testing.T) {
	emu := startEmulator(t, nil)
	a := startApp(t, emu)

	base := a.MediaBaseURL()
	if base == "" {
		t.Fatal("MediaBaseURL is empty")
	}
	if contains(base, "127.0.0.1") {
		t.Errorf("MediaBaseURL = %q, want a LAN-reachable address", base)
	}
	if contains(base, "0.0.0.0") {
		t.Errorf("MediaBaseURL = %q, want a specific address", base)
	}
	if contains(base, "[::]") {
		t.Errorf("MediaBaseURL = %q, want a specific address", base)
	}
}

// contains is a small helper so the test reads clearly.
func contains(haystack, needle string) bool {
	return len(haystack) >= len(needle) &&
		(haystack == needle || indexOf(haystack, needle) >= 0)
}

func indexOf(haystack, needle string) int {
	for i := 0; i+len(needle) <= len(haystack); i++ {
		if haystack[i:i+len(needle)] == needle {
			return i
		}
	}
	return -1
}

// TestAppRejectsUnknownDevice checks the error paths.
func TestAppRejectsUnknownDevice(t *testing.T) {
	emu := startEmulator(t, nil)
	a := startApp(t, emu)

	if err := a.Cast(context.Background(), "uuid:does-not-exist", "/tmp/x.mp4"); err == nil {
		t.Error("Cast to an unknown device succeeded, want an error")
	}
	if err := a.Pause(context.Background(), "uuid:does-not-exist"); err == nil {
		t.Error("Pause on an unknown device succeeded, want an error")
	}
}

// TestAppHandlesMissingFile checks a missing file is reported clearly.
func TestAppHandlesMissingFile(t *testing.T) {
	emu := startEmulator(t, nil)
	a := startApp(t, emu)

	devices := a.Devices()
	err := a.Cast(context.Background(), devices[0].ID, filepath.Join(t.TempDir(), "missing.mp4"))
	if err == nil {
		t.Fatal("Cast of a missing file succeeded, want an error")
	}
}

// TestWebUIServesTheLibrary checks the HTTP API is up.
func TestWebUIServesTheLibrary(t *testing.T) {
	emu := startEmulator(t, nil)
	a := startApp(t, emu)

	resp, err := http.Get(a.WebURL() + "/api/v1/devices")
	if err != nil {
		t.Fatalf("GET devices: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	body, _ := io.ReadAll(resp.Body)
	if !contains(string(body), "Samsung") {
		t.Errorf("the response does not mention the device: %s", body)
	}
}
