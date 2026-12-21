package app

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
)

// registerAPI wires the local HTTP API onto a mux.
//
// The API and the web UI are the same server: the UI is a static page that
// calls these endpoints. Both are thin clients over the same core, so the
// CLI and the browser cannot behave differently.
func (a *App) registerAPI(mux *http.ServeMux) {
	mux.HandleFunc("/api/v1/devices", a.handleDevices)
	mux.HandleFunc("/api/v1/library", a.handleLibrary)
	mux.HandleFunc("/api/v1/config", a.handleConfig)
	mux.HandleFunc("/api/v1/events", a.handleEvents)
	mux.HandleFunc("/", a.handleIndex)
}

// handleDevices lists the discovered devices.
func (a *App) handleDevices(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w, http.MethodGet)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": a.Devices()})
}

// handleLibrary lists the configured media roots.
//
// The full library index lands in a later phase; this reports what is
// configured so the UI can show it.
func (a *App) handleLibrary(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w, http.MethodGet)
		return
	}
	roots := make([]map[string]any, 0, len(a.cfg.Media.Roots))
	for _, root := range a.cfg.Media.Roots {
		roots = append(roots, map[string]any{"path": root})
	}
	writeJSON(w, http.StatusOK, map[string]any{"libraries": roots})
}

// handleConfig returns the effective configuration.
func (a *App) handleConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w, http.MethodGet)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"interface": a.cfg.Network.Interface,
		"host":      a.cfg.Network.Host,
		"port":      a.cfg.Network.Port,
		"logLevel":  a.cfg.Log.Level,
	})
}

// handleEvents streams device and session changes.
//
// Server-sent events are used rather than a WebSocket because the traffic
// is one-way and SSE reconnects on its own.
func (a *App) handleEvents(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w, http.MethodGet)
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)

	ticker := timeTicker()
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			payload, err := json.Marshal(map[string]any{"devices": a.Devices()})
			if err != nil {
				continue
			}
			if _, err := w.Write([]byte("event: device.list\ndata: " + string(payload) + "\n\n")); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

// handleIndex serves the web UI.
//
// The UI is a single static page for now. It is embedded in the binary so
// the application stays one file with nothing to install alongside it.
func (a *App) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(indexHTML)
}

// writeJSON writes a JSON response.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

// methodNotAllowed refuses an unsupported method.
func methodNotAllowed(w http.ResponseWriter, allowed string) {
	w.Header().Set("Allow", allowed)
	http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
}

// parseID parses a numeric path parameter.
func parseID(s string) (int64, bool) {
	id, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil {
		return 0, false
	}
	return id, true
}
