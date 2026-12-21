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

// TestRealSubtitleDelivery casts a real movie with a real sidecar subtitle
// to a real TV, and checks what the TV actually fetches.
func TestRealSubtitleDelivery(t *testing.T) {
	addr := os.Getenv("STREAMCAST_REAL_TV_ADDR")
	if addr == "" {
		t.Skip("set STREAMCAST_REAL_TV_ADDR to test against a real TV")
	}
	host := os.Getenv("STREAMCAST_REAL_TV_HOST")
	if host == "" {
		host = "192.168.18.193"
	}
	port := os.Getenv("STREAMCAST_REAL_TV_PORT")
	if port == "" {
		port = "19130"
	}
	movie := os.Getenv("STREAMCAST_REAL_TV_FILE")
	if movie == "" {
		movie = "/tmp/smb_Downloads/Filmes/Alien.Covenant.2017.1080p.BluRay.C3.6CH.MkvCage.mkv"
	}
	subs := os.Getenv("STREAMCAST_REAL_TV_SUBS")
	if subs == "" {
		subs = "/tmp/smb_Downloads/Filmes/Alien.Covenant.2017.1080p.BluRay.C3.6CH.MkvCage.srt"
	}

	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))

	client := dlna.NewClient(
		"http://"+addr+"/upnp/control/AVTransport1",
		"http://"+addr+"/upnp/control/RenderingControl1",
		"http://"+addr+"/upnp/control/ConnectionManager1",
		"http://"+addr+"/upnp/control/AVTransport1",
	)

	registry := media.NewRegistry()
	session, _ := registry.Create()

	src, err := media.NewFileSource(movie)
	if err != nil {
		t.Fatalf("movie: %v", err)
	}
	movieID, _ := session.Register(src, map[string]string{
		"contentFeatures.dlna.org": dlna.DefaultProtocolInfo(src.Type, true),
	})

	// The subtitle goes through the converter: the file on disk is
	// Latin-1, and the TV must receive UTF-8.
	subSrc, err := media.NewSubtitleSource(subs)
	if err != nil {
		t.Fatalf("subtitle: %v", err)
	}
	t.Logf("subtitle: format=%s encoding=%s type=%s", subSrc.Format, subSrc.Encoding, subSrc.ContentType())
	subID, _ := session.Register(subSrc, map[string]string{
		"CaptionInfo.sec": "ServiceName=Samsung;ServiceType=Sec;Name=English;Type=Subtitle",
	})

	srv := media.NewServer(registry, log)
	srv.OnRequest(func(method, path, rangeHeader, userAgent string) {
		log.Info("TV REQUEST", "method", method, "path", path, "ua", userAgent)
	})
	mux := http.NewServeMux()
	srv.RegisterHandler(mux)
	ln, err := net.Listen("tcp", ":"+port)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	go http.Serve(ln, mux)

	base := fmt.Sprintf("http://%s:%s", host, port)
	movieURL := fmt.Sprintf("%s/m/%s/%s", base, session.Token, movieID)
	subURL := fmt.Sprintf("%s/m/%s/%s", base, session.Token, subID)

	didl := dlna.BuildDIDL(dlna.DIDLOptions{
		Title:               "Alien Covenant",
		URI:                 movieURL,
		ContentType:         src.Type,
		SizeBytes:           src.Size,
		SubtitleURI:         subURL,
		SubtitleContentType: "text/srt",
		Samsung:             true,
	})

	result, err := client.Cast(context.Background(), dlna.CastRequest{
		URI: movieURL, DIDL: didl, PromptTimeout: 30 * time.Second,
	}, dlna.WithLogger(log))
	t.Logf("cast: %+v err=%v", result, err)

	time.Sleep(5 * time.Second)
	st, _ := client.GetTransportInfo(context.Background())
	pos, _ := client.GetPositionInfo(context.Background())
	t.Logf("TV state=%s position=%s duration=%s", st, pos.RelTime, pos.TrackDuration)
}
