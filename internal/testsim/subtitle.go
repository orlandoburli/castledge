package testsim

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// emulatorSubtitle is the canned SRT body the emulator serves from its own
// subtitle endpoint. A fixed body keeps the Content-Length deterministic,
// which is the point: subtitle responses must be definite-length and never
// chunked (docs/SUBTITLES.md §3.4).
const emulatorSubtitle = "1\n00:00:01,000 --> 00:00:02,000\nStreamCast emulator subtitle\n\n" +
	"2\n00:00:03,000 --> 00:00:04,000\nServed only to a SEC_ User-Agent.\n\n"

// RegisterSubtitleURL registers a subtitle URL the emulator treats as a
// subtitle resource: its own /subtitle endpoint gates it on the SEC_
// User-Agent, and the emulator fetches it with a SEC_ User-Agent when
// playback starts.
//
// Subtitle URLs found in DIDL metadata are registered automatically; this is
// for tests that want to drive the gate without crafting metadata.
func (e *Emulator) RegisterSubtitleURL(raw string) {
	if strings.TrimSpace(raw) == "" {
		return
	}
	path := raw
	if u, err := url.Parse(raw); err == nil && u.Path != "" {
		path = u.Path
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	e.subtitlePaths[path] = struct{}{}
}

// isSubtitlePath reports whether a request path is a subtitle resource.
//
// Both rules from the fixture contract apply: any path containing
// "/subtitle", and any registered subtitle path.
func (e *Emulator) isSubtitlePath(path string) bool {
	if strings.Contains(strings.ToLower(path), "/subtitle") {
		return true
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	_, ok := e.subtitlePaths[path]
	return ok
}

// handleSubtitle serves a subtitle resource, gated on the SEC_ User-Agent.
//
// Some Samsung firmware only issues a subtitle request when the client
// identifies itself with a User-Agent containing "SEC_"
// (docs/SUBTITLES.md §3.4). The gate is modelled here so the requirement can
// be tested in isolation, without a real TV in the loop.
func (e *Emulator) handleSubtitle(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if e.cfg.RequireSECUserAgent && !strings.Contains(r.Header.Get("User-Agent"), "SEC_") {
		http.Error(w, "forbidden: subtitle requests must carry a User-Agent containing SEC_",
			http.StatusForbidden)
		return
	}

	body := emulatorSubtitle
	w.Header().Set("Content-Type", "application/x-srt")
	w.Header().Set("Server", samsungServerHeader)
	// A definite, non-zero Content-Length: some firmware mis-parses chunked
	// subtitle responses and rejects a zero length outright.
	w.Header().Set("Content-Length", fmt.Sprint(len(body)))
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write([]byte(body))
}

// handleFallback routes anything that is not a description, control, event or
// test-control endpoint: subtitles, or a 404.
func (e *Emulator) handleFallback(w http.ResponseWriter, r *http.Request) {
	if e.isSubtitlePath(r.URL.Path) {
		e.handleSubtitle(w, r)
		return
	}
	http.NotFound(w, r)
}
