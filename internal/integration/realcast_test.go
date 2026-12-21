package integration

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/streamcast/streamcast/internal/media"
	"github.com/streamcast/streamcast/internal/protocol/dlna"
)

func TestRealTV(t *testing.T) {
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug}))

	base := "http://192.168.18.99:9197"
	client := dlna.NewClient(
		base+"/upnp/control/AVTransport1",
		base+"/upnp/control/RenderingControl1",
		base+"/upnp/control/ConnectionManager1",
		base+"/upnp/control/AVTransport1",
	)

	// Serve a file
	src, err := media.NewFileSource("/tmp/tvtest/test.mp4")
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
	// Serve on a fixed port the TV can reach. The address must be the
	// LAN address: 127.0.0.1 on the TV is the TV itself.
	l2, err2 := net.Listen("tcp", ":19100")
	if err2 != nil {
		t.Fatalf("listen: %v", err2)
	}
	defer l2.Close()
	go http.Serve(l2, mux)
	// The TV must reach the media server on the LAN address: 127.0.0.1
	// on the TV is the TV itself.
	lanURL := "http://192.168.18.193:19100"
	mediaURL := fmt.Sprintf("%s/m/%s/%s", lanURL, session.Token, id)
	t.Logf("media URL: %s", mediaURL)

	didl := dlna.BuildDIDL(dlna.DIDLOptions{
		Title: "StreamCast Test", URI: mediaURL, ContentType: src.Type, SizeBytes: src.Size,
	})

	t.Log("--- casting ---")
	result, err := client.Cast(context.Background(), dlna.CastRequest{
		URI: mediaURL, DIDL: didl, PromptTimeout: 20 * time.Second,
	}, dlna.WithLogger(log))
	t.Logf("cast result: %+v err=%v", result, err)

	if err == nil {
		time.Sleep(3 * time.Second)
		st, _ := client.GetTransportInfo(context.Background())
		pos, _ := client.GetPositionInfo(context.Background())
		t.Logf("TV state=%s position=%s duration=%s", st, pos.RelTime, pos.TrackDuration)
	}
	_ = io.Discard
}
