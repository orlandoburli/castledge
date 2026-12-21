package integration

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/orlandoburli/castledge/internal/media"
	"github.com/orlandoburli/castledge/internal/protocol/dlna"
)

// TestRealTV casts to a real device on the LAN.
//
// It is skipped unless STREAMCAST_REAL_TV is set, because it needs a TV that
// is powered on and reachable. The device address comes from
// STREAMCAST_REAL_TV_ADDR, and the file from STREAMCAST_REAL_TV_FILE.
func TestRealTV(t *testing.T) {
	addr := os.Getenv("STREAMCAST_REAL_TV_ADDR")
	if addr == "" {
		t.Skip("set STREAMCAST_REAL_TV_ADDR to test against a real TV")
	}
	file := os.Getenv("STREAMCAST_REAL_TV_FILE")
	if file == "" {
		file = "/tmp/tvtest/real.mp4"
	}
	host := os.Getenv("STREAMCAST_REAL_TV_HOST")
	if host == "" {
		host = "192.168.18.193"
	}
	port := os.Getenv("STREAMCAST_REAL_TV_PORT")
	if port == "" {
		port = "19100"
	}

	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug}))

	// The address includes the port, e.g. 192.168.1.50:9197.
	client := dlna.NewClient(
		"http://"+addr+"/upnp/control/AVTransport1",
		"http://"+addr+"/upnp/control/RenderingControl1",
		"http://"+addr+"/upnp/control/ConnectionManager1",
		"http://"+addr+"/upnp/control/AVTransport1",
	)

	src, err := media.NewFileSource(file)
	if err != nil {
		t.Fatalf("source: %v", err)
	}
	registry := media.NewRegistry()
	session, _ := registry.Create()
	id, _ := session.Register(src, map[string]string{
		"contentFeatures.dlna.org": dlna.DefaultProtocolInfo(src.Type, true),
	})
	srv := media.NewServer(registry, log)
	mux := http.NewServeMux()
	srv.RegisterHandler(mux)

	ln, err := net.Listen("tcp", ":"+port)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	go http.Serve(ln, mux)

	// The TV must reach the media server on the LAN address: 127.0.0.1
	// on the TV is the TV itself.
	mediaURL := fmt.Sprintf("http://%s:%s/m/%s/%s", host, port, session.Token, id)
	t.Logf("media URL: %s", mediaURL)

	didl := dlna.BuildDIDL(dlna.DIDLOptions{
		Title: "Castledge Test", URI: mediaURL, ContentType: src.Type, SizeBytes: src.Size,
	})

	result, err := client.Cast(context.Background(), dlna.CastRequest{
		URI: mediaURL, DIDL: didl, PromptTimeout: 30 * time.Second,
	}, dlna.WithLogger(log))
	t.Logf("cast result: %+v err=%v", result, err)

	time.Sleep(2 * time.Second)
	st, _ := client.GetTransportInfo(context.Background())
	pos, _ := client.GetPositionInfo(context.Background())
	t.Logf("TV state=%s position=%s duration=%s", st, pos.RelTime, pos.TrackDuration)
}
