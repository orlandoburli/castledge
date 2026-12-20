package dlna

import (
	"context"
	"fmt"
	"log/slog"
	"time"
)

// CastRequest describes a cast to perform.
type CastRequest struct {
	// URI is the media URL the renderer will fetch.
	URI string

	// DIDL is the metadata document.
	DIDL string

	// PromptTimeout is how long to wait for the user to accept an
	// on-screen approval prompt.
	//
	// A human has to walk to the TV, so this is much longer than a
	// normal command timeout.
	PromptTimeout time.Duration

	// PollInterval is how often the transport state is polled.
	PollInterval time.Duration
}

// CastResult describes what happened.
type CastResult struct {
	// State is the transport state after the cast.
	State TransportState

	// Prompted is true when an on-screen approval prompt was detected.
	Prompted bool

	// Attempts is how many SetAVTransportURI attempts were made.
	Attempts int
}

// castOptions configures a Client's casting behaviour.
type castOptions struct {
	promptTimeout time.Duration
	pollInterval  time.Duration
	log           *slog.Logger
}

// CastOption configures the cast behaviour.
type CastOption func(*castOptions)

// WithPromptTimeout sets how long to wait for an approval prompt.
func WithPromptTimeout(d time.Duration) CastOption {
	return func(o *castOptions) { o.promptTimeout = d }
}

// WithPollInterval sets the state polling interval.
func WithPollInterval(d time.Duration) CastOption {
	return func(o *castOptions) { o.pollInterval = d }
}

// WithLogger sets the logger.
func WithLogger(l *slog.Logger) CastOption {
	return func(o *castOptions) { o.log = l }
}

// Cast loads the media and starts playback.
//
// The sequence is deliberate and each step addresses a documented quirk:
//
//  1. A defensive Stop. The AVTransport spec only allows
//     SetAVTransportURI in the STOPPED or NO_MEDIA_PRESENT state, and a
//     renderer that was stopped with the TV's own remote stays locked
//     otherwise. The lock can be permanent.
//  2. SetAVTransportURI, with a fallback chain of metadata forms. Some
//     renderers reject one form and accept another.
//  3. Wait for the renderer to leave NO_MEDIA_PRESENT, which is how an
//     on-screen approval prompt is detected.
//  4. Play, once. Spamming Play is a known anti-pattern: the renderer
//     discards it while the transport is not yet accepting.
func (c *Client) Cast(ctx context.Context, req CastRequest, opts ...CastOption) (CastResult, error) {
	o := castOptions{
		promptTimeout: 60 * time.Second,
		pollInterval:  250 * time.Millisecond,
		log:           slog.Default(),
	}
	for _, opt := range opts {
		opt(&o)
	}

	result := CastResult{}

	// A Stop before SetAVTransportURI. A fault here is benign: Stop on
	// an idle transport may legitimately fail.
	if err := c.Stop(ctx); err != nil {
		o.log.Debug("dlna: pre-cast Stop failed (benign)", "error", err)
	}

	// The metadata fallback chain: a specific profile, then a generic
	// one, then no metadata at all. Each form is tried in turn.
	metadataForms := []string{req.DIDL, genericDIDL(req), ""}

	var lastErr error
	for _, metadata := range metadataForms {
		result.Attempts++
		err := c.SetAVTransportURI(ctx, req.URI, metadata)
		if err == nil {
			break
		}
		lastErr = err
		if IsTransportLocked(err) {
			// The transport is still locked. A Stop clears it.
			o.log.Debug("dlna: transport locked, sending Stop and retrying", "error", err)
			if stopErr := c.Stop(ctx); stopErr != nil {
				o.log.Debug("dlna: unlock Stop failed", "error", stopErr)
			}
			// Retry this same metadata form once.
			result.Attempts++
			if retryErr := c.SetAVTransportURI(ctx, req.URI, metadata); retryErr == nil {
				break
			} else {
				lastErr = retryErr
			}
			continue
		}
		o.log.Debug("dlna: SetAVTransportURI rejected, trying next metadata form", "error", err)
	}
	if lastErr != nil && result.Attempts >= len(metadataForms)*2 {
		// Every form failed.
		return result, fmt.Errorf("dlna: could not set transport URI: %w", lastErr)
	}

	// Wait for the renderer to leave NO_MEDIA_PRESENT. A renderer showing
	// an approval prompt stays there until a human accepts.
	state, err := c.waitForReady(ctx, o.promptTimeout, o.pollInterval)
	if err != nil {
		return result, err
	}
	if state == StateStopped || state == StateNoMediaPresent {
		// It came back to stopped. It may have been a prompt that was
		// denied, or a renderer that rejected the media.
		result.Prompted = true
		return result, fmt.Errorf("dlna: renderer did not start playback (state %s)", state)
	}

	// Play, once.
	if err := c.Play(ctx); err != nil {
		// A renderer can ignore the first Play. One retry is safe;
		// spamming it is not.
		if !IsTransportLocked(err) {
			o.log.Debug("dlna: Play failed, retrying once", "error", err)
		}
		if retryErr := c.Play(ctx); retryErr != nil {
			return result, fmt.Errorf("dlna: play failed: %w", retryErr)
		}
	}

	// Confirm it is actually playing.
	state, err = c.waitForPlaying(ctx, 10*time.Second, o.pollInterval)
	if err != nil {
		return result, err
	}
	result.State = state
	return result, nil
}

// waitForReady polls until the transport leaves the "nothing loaded" states.
func (c *Client) waitForReady(ctx context.Context, timeout, interval time.Duration) (TransportState, error) {
	deadline := time.Now().Add(timeout)
	for {
		state, err := c.GetTransportInfo(ctx)
		if err == nil && state != StateNoMediaPresent && state != StateStopped {
			return state, nil
		}
		if time.Now().After(deadline) {
			if err != nil {
				return "", fmt.Errorf("dlna: renderer did not accept the media within %s: %w", timeout, err)
			}
			return state, nil
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(interval):
		}
	}
}

// waitForPlaying polls until the transport reports playing.
func (c *Client) waitForPlaying(ctx context.Context, timeout, interval time.Duration) (TransportState, error) {
	deadline := time.Now().Add(timeout)
	var last TransportState
	for {
		state, err := c.GetTransportInfo(ctx)
		if err == nil {
			last = state
			if state == StatePlaying || state == StatePaused {
				return state, nil
			}
		}
		if time.Now().After(deadline) {
			return last, fmt.Errorf("dlna: renderer did not reach PLAYING (state %s)", last)
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(interval):
		}
	}
}

// genericDIDL is the fallback metadata form: the same item, described with a
// generic video/mpeg protocol info.
//
// Renderers that reject a specific DLNA profile often accept this.
func genericDIDL(req CastRequest) string {
	return BuildDIDL(DIDLOptions{
		Title:        "Media",
		URI:          req.URI,
		ContentType:  "video/mpeg",
		ProtocolInfo: "http-get:*:video/mpeg:*",
	})
}
