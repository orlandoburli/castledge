package testsim

import (
	"context"
	"io"
	"net/http"
	"strings"
	"time"
)

// Request kinds recorded in MediaRequest.Kind, so a test can tell a probe
// apart from real playback.
const (
	kindHeadProbe = "head"
	kindPlay      = "play"
	kindSeek      = "seek"
	kindSubtitle  = "subtitle"
)

// MediaRequest records one HTTP request the emulator made against a media or
// subtitle URL. This is what lets a test assert that the sender's Range
// implementation was exercised for real rather than merely called.
type MediaRequest struct {
	// Method is the HTTP method used.
	Method string

	// URL is the absolute URL requested.
	URL string

	// Range is the raw Range header sent, or "" when the request asked for
	// the whole entity.
	Range string

	// Kind is one of the kind* constants.
	Kind string

	// Status is the response status code, 0 when the request failed.
	Status int

	// ContentLength is the response's Content-Length, -1 when unknown.
	ContentLength int64

	// Bytes is how many body bytes the emulator actually read.
	Bytes int64

	// Err is the transport error, if any.
	Err error

	// At is when the request was issued.
	At time.Time
}

// HeadProbe is the outcome of the HEAD probe a Samsung TV issues before it
// accepts a media URL.
//
// Real firmware refuses to play when the probe comes back without a usable
// length: a missing Content-Length, a zero Content-Length, or a chunked
// response all make the TV report "cannot play" (docs/DEVICE-COMPATIBILITY.md
// §2.4, jellyfin#4697).
type HeadProbe struct {
	// URL that was probed.
	URL string

	// StatusCode is the HEAD response status, 0 when the request failed.
	StatusCode int

	// HasContentLength reports whether the response carried a
	// Content-Length header at all.
	HasContentLength bool

	// ContentLength is the parsed header value, or -1 when absent.
	ContentLength int64

	// Chunked reports a chunked Transfer-Encoding.
	Chunked bool

	// Err is the transport error, if any.
	Err error

	// OK is true when the probe passed every check the emulator enforces.
	OK bool

	// Reason explains a rejection; empty when OK.
	Reason string

	// At is when the probe was issued.
	At time.Time
}

// probeMediaLocked issues the HEAD probe and records it.
//
// The caller must hold e.mu: the probe is deliberately synchronous so a test
// can assert on the outcome immediately after SetAVTransportURI returns, and
// the lock is what makes that ordering deterministic. Probes are bounded by
// Config.ProbeTimeout.
func (e *Emulator) probeMediaLocked(uri string) HeadProbe {
	probe := HeadProbe{URL: uri, ContentLength: -1, At: time.Now()}

	ctx, cancel := context.WithTimeout(e.ctx, e.cfg.ProbeTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodHead, uri, nil)
	if err != nil {
		probe.Err = err
		probe.Reason = "cannot build HEAD request: " + err.Error()
		e.recordLocked(MediaRequest{
			Method: http.MethodHead, URL: uri, Kind: kindHeadProbe,
			ContentLength: -1, Err: err, At: probe.At,
		})
		return probe
	}
	req.Header.Set("User-Agent", samsungUserAgent(e.cfg.FriendlyName))

	resp, err := e.client.Do(req)
	if err != nil {
		probe.Err = err
		probe.Reason = "HEAD request failed: " + err.Error()
		e.recordLocked(MediaRequest{
			Method: http.MethodHead, URL: uri, Kind: kindHeadProbe,
			ContentLength: -1, Err: err, At: probe.At,
		})
		return probe
	}
	defer resp.Body.Close()

	probe.StatusCode = resp.StatusCode
	probe.ContentLength = resp.ContentLength
	probe.HasContentLength = len(resp.Header.Values("Content-Length")) > 0
	probe.Chunked = responseIsChunked(resp)

	e.recordLocked(MediaRequest{
		Method: http.MethodHead, URL: uri, Kind: kindHeadProbe,
		Status: resp.StatusCode, ContentLength: resp.ContentLength, At: probe.At,
	})

	switch {
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		probe.Reason = "HEAD returned status " + resp.Status
	case probe.Chunked:
		probe.Reason = "HEAD response is chunked; Samsung requires a definite Content-Length"
	case !probe.HasContentLength:
		probe.Reason = "HEAD response has no Content-Length; Samsung refuses to play"
	case probe.ContentLength <= 0:
		probe.Reason = "HEAD response reports a zero Content-Length; Samsung refuses to play"
	default:
		probe.OK = true
	}

	return probe
}

// responseIsChunked reports whether a response used chunked transfer coding.
func responseIsChunked(resp *http.Response) bool {
	for _, te := range resp.TransferEncoding {
		if strings.EqualFold(strings.TrimSpace(te), "chunked") {
			return true
		}
	}
	for _, te := range resp.Header.Values("Transfer-Encoding") {
		if strings.Contains(strings.ToLower(te), "chunked") {
			return true
		}
	}
	return false
}

// fetchMedia performs a real GET against the media URL, honouring a Range
// header, and records what was asked for.
//
// This is what makes the fixture useful: the sender's range implementation is
// exercised by an actual client rather than by a mock. The read is capped by
// Config.MaxFetchBytes so a test does not stream a whole film.
func (e *Emulator) fetchMedia(ctx context.Context, uri, rangeHeader, kind string) {
	rec := MediaRequest{
		Method:        http.MethodGet,
		URL:           uri,
		Range:         rangeHeader,
		Kind:          kind,
		ContentLength: -1,
		At:            time.Now(),
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, uri, nil)
	if err != nil {
		rec.Err = err
		e.record(rec)
		return
	}
	req.Header.Set("User-Agent", samsungUserAgent(e.cfg.FriendlyName))
	if rangeHeader != "" {
		req.Header.Set("Range", rangeHeader)
	}

	resp, err := e.client.Do(req)
	if err != nil {
		rec.Err = err
		e.record(rec)
		return
	}
	defer resp.Body.Close()

	rec.Status = resp.StatusCode
	rec.ContentLength = resp.ContentLength
	n, copyErr := io.Copy(io.Discard, io.LimitReader(resp.Body, e.cfg.MaxFetchBytes))
	rec.Bytes = n
	if copyErr != nil && ctx.Err() == nil {
		rec.Err = copyErr
	}
	e.record(rec)
}

// record appends a media request. It takes e.mu, so it must not be called
// with the lock already held.
func (e *Emulator) record(rec MediaRequest) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.recordLocked(rec)
}

// recordLocked appends a media request; the caller must hold e.mu.
func (e *Emulator) recordLocked(rec MediaRequest) {
	e.requests = append(e.requests, rec)
}
