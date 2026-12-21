package media

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Server serves media resources to DLNA and Cast renderers.
type Server struct {
	registry *Registry
	log      *slog.Logger

	// dlnaHeaders are added to every media response. Some renderers
	// require them to decide whether they can play the resource.
	dlnaHeaders map[string]string

	// onRequest, when set, is called for every request. It is a
	// diagnostic hook: watching what a renderer actually fetches is
	// the only reliable way to understand its behaviour.
	onRequest func(method, path, rangeHeader, userAgent string)
}

// NewServer returns a media server backed by the registry.
func NewServer(registry *Registry, log *slog.Logger) *Server {
	if log == nil {
		log = slog.Default()
	}
	return &Server{
		registry: registry,
		log:      log,
		dlnaHeaders: map[string]string{
			"transferMode.dlna.org": "Streaming",
		},
	}
}

// SetDLNAHeaders sets the extra headers sent with every media response,
// such as contentFeatures.dlna.org.
func (s *Server) SetDLNAHeaders(h map[string]string) {
	s.dlnaHeaders = h
}

// OnRequest registers a callback invoked for every request.
//
// It exists because a renderer's real behaviour — which URLs it fetches,
// in what order, with what Range headers — is the ground truth about
// whether a cast will work, and none of it is in the specifications.
func (s *Server) OnRequest(fn func(method, path, rangeHeader, userAgent string)) {
	s.onRequest = fn
}

// RegisterHandler wires the media routes onto a mux.
//
// The route shape is /m/<session-token>/<resource-id>. Nothing else is
// reachable: there is no directory listing, no path parameter, and no way
// to express a filesystem path in the URL.
func (s *Server) RegisterHandler(mux *http.ServeMux) {
	mux.HandleFunc("/m/", s.handle)
}

func (s *Server) handle(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
	case http.MethodOptions:
		w.Header().Set("Allow", "GET, HEAD, OPTIONS")
		w.Header().Set("Accept-Ranges", "bytes")
		w.WriteHeader(http.StatusNoContent)
		return
	default:
		w.Header().Set("Allow", "GET, HEAD, OPTIONS")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if s.onRequest != nil {
		s.onRequest(r.Method, r.URL.Path, r.Header.Get("Range"), r.Header.Get("User-Agent"))
	}

	token, resourceID, ok := splitMediaPath(r.URL.Path)
	if !ok {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}

	session, ok := s.registry.Get(token)
	if !ok {
		// A torn-down session must stop working immediately.
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	resource, ok := session.Lookup(resourceID)
	if !ok {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}

	s.serveResource(w, r, resource)
}

func (s *Server) serveResource(w http.ResponseWriter, r *http.Request, resource *Resource) {
	src := resource.Source

	// HEAD and GET differ only in the body. Some Samsung firmware probes
	// the URL with HEAD before accepting it, and a HEAD with the wrong
	// Content-Length makes the TV refuse to play the file.
	reader, size, err := src.Open(0)
	if err != nil {
		s.log.Error("open media source", "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	defer reader.Close()

	header := w.Header()
	header.Set("Content-Type", src.ContentType())
	// The DLNA headers are written directly into the map rather than
	// through Set().
	//
	// Set canonicalises the key, which turns "contentFeatures.dlna.org"
	// into "Contentfeatures.dlna.org". Samsung's firmware is
	// case-sensitive here and ignores the header otherwise, so the
	// camelCase form has to survive to the wire.
	for k, v := range s.dlnaHeaders {
		header[k] = []string{v}
	}
	for k, v := range resource.ExtraHeaders {
		header[k] = []string{v}
	}
	header.Set("Server", "StreamCast")

	if !src.AcceptRanges() {
		// A live transcode has no known length and no seekability. Say so
		// honestly rather than claiming a range we cannot serve.
		header.Set("Accept-Ranges", "none")
		header.Del("Content-Length")
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodHead {
			return
		}
		s.pipe(w, r, reader)
		return
	}

	header.Set("Accept-Ranges", "bytes")

	rangeHeader := r.Header.Get("Range")
	if rangeHeader == "" {
		header.Set("Content-Length", strconv.FormatInt(size, 10))
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodHead {
			return
		}
		s.copy(w, r, reader)
		return
	}

	rng, err := ParseRange(rangeHeader, size)
	if err != nil || rng == nil {
		if err == ErrRangeNotSatisfiable {
			header.Set("Content-Range", fmt.Sprintf("bytes */%d", size))
			http.Error(w, "range not satisfiable", http.StatusRequestedRangeNotSatisfiable)
			return
		}
		// An unparseable Range is treated as no range at all, per RFC 7233.
		header.Set("Content-Length", strconv.FormatInt(size, 10))
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodHead {
			return
		}
		s.copy(w, r, reader)
		return
	}

	// If-Range: serve the whole entity when the validator does not match.
	if ifRange := r.Header.Get("If-Range"); ifRange != "" {
		if !matchesValidator(ifRange, reader) {
			header.Set("Content-Length", strconv.FormatInt(size, 10))
			w.WriteHeader(http.StatusOK)
			if r.Method == http.MethodHead {
				return
			}
			s.copy(w, r, reader)
			return
		}
	}

	length := rng.End - rng.Start + 1
	header.Set("Content-Length", strconv.FormatInt(length, 10))
	header.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", rng.Start, rng.End, size))
	w.WriteHeader(http.StatusPartialContent)
	if r.Method == http.MethodHead {
		return
	}

	if rng.Start > 0 {
		if seeker, ok := reader.(io.Seeker); ok {
			if _, err := seeker.Seek(rng.Start, io.SeekStart); err != nil {
				s.log.Error("seek to range start", "error", err)
				return
			}
		}
	}
	// Copy exactly the range length, not to EOF.
	s.copyN(w, r, reader, length)
}

// matchesValidator checks an If-Range header against the entity's ETag.
//
// Only the strong form is honoured; a date-based validator is treated as a
// mismatch, which is the safe behaviour (serve the whole entity).
func matchesValidator(ifRange string, reader io.Reader) bool {
	v := strings.TrimSpace(ifRange)
	if !strings.HasPrefix(v, `"`) && !strings.HasPrefix(v, "W/") {
		return false
	}
	etag := etagOf(reader)
	return etag != "" && etag == v
}

// etagOf returns the ETag of the underlying reader if it exposes one.
func etagOf(reader io.Reader) string {
	type etagger interface{ ETag() string }
	if e, ok := reader.(etagger); ok {
		return e.ETag()
	}
	return ""
}

// copy streams the reader to the client until EOF.
func (s *Server) copy(w http.ResponseWriter, r *http.Request, reader io.Reader) {
	buf := make([]byte, 64*1024)
	for {
		select {
		case <-r.Context().Done():
			return
		default:
		}
		n, err := reader.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
			if flusher, ok := w.(http.Flusher); ok {
				flusher.Flush()
			}
		}
		if err != nil {
			return
		}
	}
}

// copyN streams exactly n bytes from the reader.
func (s *Server) copyN(w http.ResponseWriter, r *http.Request, reader io.Reader, n int64) {
	buf := make([]byte, 64*1024)
	remaining := n
	for remaining > 0 {
		select {
		case <-r.Context().Done():
			return
		default:
		}
		toRead := int64(len(buf))
		if remaining < toRead {
			toRead = remaining
		}
		read, err := reader.Read(buf[:toRead])
		if read > 0 {
			if _, werr := w.Write(buf[:read]); werr != nil {
				return
			}
			remaining -= int64(read)
			if flusher, ok := w.(http.Flusher); ok {
				flusher.Flush()
			}
		}
		if err != nil {
			return
		}
	}
}

// pipe streams an unbounded reader, used for live transcodes.
func (s *Server) pipe(w http.ResponseWriter, r *http.Request, reader io.Reader) {
	buf := make([]byte, 64*1024)
	for {
		select {
		case <-r.Context().Done():
			return
		default:
		}
		n, err := reader.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
			if flusher, ok := w.(http.Flusher); ok {
				flusher.Flush()
			}
		}
		if err != nil {
			return
		}
	}
}

// splitMediaPath extracts the session token and resource ID from a path.
func splitMediaPath(path string) (token, id string, ok bool) {
	// Path shape: /m/<token>/<id>
	rest := strings.TrimPrefix(path, "/m/")
	if rest == path {
		return "", "", false
	}
	parts := strings.Split(rest, "/")
	if len(parts) != 2 {
		return "", "", false
	}
	if parts[0] == "" || parts[1] == "" {
		return "", "", false
	}
	return parts[0], parts[1], true
}

// ServerConfig holds the media server's listen address.
type ServerConfig struct {
	Addr string
}

// ListenAndServe starts the media server and returns its actual address.
//
// The caller owns the returned listener's lifetime through ctx.
func ListenAndServe(ctx context.Context, addr string, mux *http.ServeMux, log *slog.Logger) (string, error) {
	srv := &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return "", fmt.Errorf("listen on %s: %w", addr, err)
	}

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()

	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Error("media server", "error", err)
		}
	}()

	return ln.Addr().String(), nil
}
