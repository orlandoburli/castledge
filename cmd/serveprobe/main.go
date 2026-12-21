package main

import (
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"time"
)

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		f, err := os.Open("/tmp/tvtest/long.mp4")
		if err != nil {
			http.Error(w, "no file", 404)
			return
		}
		defer f.Close()
		st, _ := f.Stat()
		w.Header().Set("Content-Type", "video/mp4")
		w.Header().Set("Accept-Ranges", "bytes")
		w.Header()["transferMode.dlna.org"] = []string{"Streaming"}
		w.Header()["contentFeatures.dlna.org"] = []string{"DLNA.ORG_OP=01;DLNA.ORG_CI=0;DLNA.ORG_FLAGS=01300000000000000000000000000000"}
		w.Header().Set("Content-Length", fmt.Sprint(st.Size()))
		w.WriteHeader(http.StatusOK)
		if r.Method != http.MethodHead {
			io.Copy(w, f)
		}
		log.Info("served", "method", r.Method, "range", r.Header.Get("Range"))
	})
	l, _ := net.Listen("tcp", ":19101")
	log.Info("listening", "addr", l.Addr().String())
	http.Serve(l, mux)
	time.Sleep(120 * time.Second)
}
