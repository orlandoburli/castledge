package integration

import (
	"context"
	"net/http"
	"os"
	"testing"

	"github.com/orlandoburli/castledge/internal/app"
	"github.com/orlandoburli/castledge/internal/config"
)

// TestDeviceURLFallback checks the path used when discovery cannot bind.
//
// The Windows SSDP Discovery Service holds UDP 1900, so the sender cannot
// start a listener. Connecting to the device by URL is the fallback.
func TestDeviceURLFallback(t *testing.T) {
	url := os.Getenv("STREAMCAST_REAL_TV_DESC")
	if url == "" {
		t.Skip("set STREAMCAST_REAL_TV_DESC to the device description URL")
	}

	cfg := config.Default()
	cfg.Network.Port = 0

	a, err := app.New(app.Options{Config: cfg, Logger: appLogger()})
	if err != nil {
		t.Fatalf("new app: %v", err)
	}
	if err := a.Start(context.Background()); err != nil {
		t.Logf("start reported: %v (discovery may be unavailable)", err)
	}
	defer a.Shutdown()

	if !a.ConnectToDevice(url) {
		t.Fatalf("could not connect to the device at %s", url)
	}

	devices := a.Devices()
	if len(devices) == 0 {
		t.Fatal("no devices after connecting by URL")
	}
	d := devices[0]
	t.Logf("connected: %s (%s %s) at %s:%d protocol=%s",
		d.Name, d.Manufacturer, d.Model, d.Address, d.Port, d.Protocol)

	// It must be found by the same substring match the CLI uses.
	found, ok := a.FindDevice("Q80")
	if !ok {
		t.Fatal("FindDevice did not match")
	}
	t.Logf("FindDevice matched: %s", found.Name)
	_ = http.StatusOK
}
