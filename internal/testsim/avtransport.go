package testsim

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// dispatch routes a decoded SOAP action to its handler.
func (e *Emulator) dispatch(req *soapRequest) ([]soapArg, *upnpError) {
	// Instance 0 is the only AVTransport instance a renderer exposes; a
	// control point that asks for another one gets the standard fault.
	if id := strings.TrimSpace(req.Args["InstanceID"]); id != "" && id != "0" {
		return nil, &upnpError{Code: errCodeInvalidInstanceID, Description: "Invalid InstanceID"}
	}

	switch req.Action {
	case "SetAVTransportURI":
		return e.actionSetAVTransportURI(req.Args)
	case "Play":
		return e.actionPlay()
	case "Pause":
		return e.actionPause()
	case "Stop":
		return e.actionStop()
	case "Seek":
		return e.actionSeek(req.Args)
	case "GetTransportInfo":
		return e.actionGetTransportInfo()
	case "GetPositionInfo":
		return e.actionGetPositionInfo()
	case "GetCurrentTransportActions":
		return e.actionGetCurrentTransportActions()
	case "GetProtocolInfo":
		return e.actionGetProtocolInfo()
	default:
		return nil, &upnpError{Code: errCodeInvalidAction, Description: "Invalid Action"}
	}
}

// actionSetAVTransportURI loads a media URL.
//
// Two Samsung behaviours are modelled here:
//
//   - The transport lock. UPnP AVTransport:1 §2.4.2 only allows this action in
//     STOPPED or NO_MEDIA_PRESENT; anything else answers 705 "Transport is
//     locked", and that lock can be permanent until a Stop clears it
//     (docs/PROTOCOLS.md §2.7.1).
//   - The HEAD probe. Samsung verifies the URL before accepting the media, and
//     a probe without a usable Content-Length makes the TV refuse to play
//     (docs/DEVICE-COMPATIBILITY.md §2.4).
//
// The action itself succeeds even when the probe fails or the approval prompt
// is pending — a real TV accepts the URI and only then fails to play — so a
// sender that treats "no fault" as "playing" is caught by the later Play.
func (e *Emulator) actionSetAVTransportURI(args map[string]string) ([]soapArg, *upnpError) {
	uri := strings.TrimSpace(args["CurrentURI"])
	if uri == "" {
		return nil, &upnpError{Code: errCodeInvalidArgs, Description: "Invalid Args"}
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	if !e.canSetURILocked() {
		return nil, &upnpError{Code: errCodeTransportLocked, Description: "Transport is locked"}
	}

	e.cancelFetchLocked()
	e.uri = uri
	e.meta = parseDIDL(args["CurrentURIMetaData"])
	e.pendingSubtitles = e.meta.SubtitleURLs
	for _, sub := range e.meta.SubtitleURLs {
		e.subtitlePaths[subtitlePathOf(sub)] = struct{}{}
	}
	e.trackDuration = e.resolveTrackDurationLocked()
	e.posBase = 0
	e.posSince = time.Time{}

	if e.cfg.EnforceHEADProbe {
		probe := e.probeMediaLocked(uri)
		e.probe = &probe
	} else {
		e.probe = nil
	}

	// The allow-connection prompt: the TV accepts the URI, then sits in
	// STOPPED waiting for a human (docs/PROTOCOLS.md §2.10). A remembered
	// denial shows no prompt at all.
	e.waiting = !e.cfg.AutoApprove && !e.denied
	e.setStateLocked(StateStopped)

	return nil, nil
}

// actionPlay starts or resumes playback.
//
// While the approval prompt is on screen the call is accepted and then
// discarded — the transport does not move and nothing is fetched. That is the
// behaviour that makes "send Play immediately after SetAVTransportURI" the
// most common sender bug in this area.
func (e *Emulator) actionPlay() ([]soapArg, *upnpError) {
	e.mu.Lock()
	defer e.mu.Unlock()

	switch {
	case e.denied:
		e.playRefusal = "connection was denied on the TV; Play is discarded"
		return nil, nil
	case e.waiting:
		e.playRefusal = "waiting for the on-screen approval prompt; Play is discarded"
		return nil, nil
	case e.uri == "":
		return nil, &upnpError{Code: errCodeNoContents, Description: "No contents"}
	}

	if e.cfg.EnforceHEADProbe && e.probe != nil && !e.probe.OK {
		e.playRefusal = "HEAD probe rejected the media URL: " + e.probe.Reason
		return nil, &upnpError{Code: errCodeResourceNotFound, Description: "Resource not found"}
	}

	if e.state == StatePlaying {
		// Already playing: a duplicate Play is a no-op, not a fault.
		return nil, nil
	}

	e.playRefusal = ""
	e.setStateLocked(StatePlaying)
	e.startFetchLocked(e.uri, "", kindPlay)
	e.startSubtitleFetchesLocked()

	return nil, nil
}

// actionPause suspends playback. Only legal while playing.
func (e *Emulator) actionPause() ([]soapArg, *upnpError) {
	e.mu.Lock()
	defer e.mu.Unlock()

	if e.state != StatePlaying {
		return nil, &upnpError{Code: errCodeTransitionNotAvail, Description: "Transition not available"}
	}
	e.setStateLocked(StatePaused)
	return nil, nil
}

// actionStop stops playback and clears the transport lock.
//
// This is the action a sender must send before SetAVTransportURI
// (docs/PROTOCOLS.md §2.7.1). It always succeeds here: a real renderer may
// fault benignly on an idle transport, and the emulator keeps that path
// simple so tests do not have to tolerate a fault to clear the lock.
func (e *Emulator) actionStop() ([]soapArg, *upnpError) {
	e.mu.Lock()
	defer e.mu.Unlock()

	e.cancelFetchLocked()
	e.waiting = false
	e.posBase = 0
	e.setStateLocked(StateStopped)
	return nil, nil
}

// actionSeek moves the play position and re-fetches from the new offset, so
// the sender's Range handling is exercised for real.
//
// A seek while the transport is not playing is answered with 701, which is
// what docs/PROTOCOLS.md §2.8 says to expect and degrade on.
func (e *Emulator) actionSeek(args map[string]string) ([]soapArg, *upnpError) {
	e.mu.Lock()
	defer e.mu.Unlock()

	if e.state != StatePlaying {
		return nil, &upnpError{Code: errCodeTransitionNotAvail, Description: "Transition not available"}
	}

	unit := strings.TrimSpace(args["Unit"])
	if unit != "REL_TIME" && unit != "ABS_TIME" {
		// BYTE and TRACK_NR are not modelled; 701 is the "seek not supported
		// in this mode" answer.
		return nil, &upnpError{Code: errCodeTransitionNotAvail, Description: "Transition not available"}
	}

	target, ok := parseUPnPTime(args["Target"])
	if !ok {
		return nil, &upnpError{Code: errCodeIllegalSeekTarget, Description: "Illegal seek target"}
	}
	if duration := e.trackDuration; duration > 0 && target > duration {
		return nil, &upnpError{Code: errCodeIllegalSeekTarget, Description: "Illegal seek target"}
	}

	e.posBase = target
	e.posSince = time.Now()
	e.startFetchLocked(e.uri, fmt.Sprintf("bytes=%d-", e.seekOffsetLocked(target)), kindSeek)

	return nil, nil
}

// actionGetTransportInfo reports the transport state.
//
// The approval prompt is invisible on the wire: while it is pending the state
// reads STOPPED, exactly as a real TV reports it.
func (e *Emulator) actionGetTransportInfo() ([]soapArg, *upnpError) {
	e.mu.Lock()
	defer e.mu.Unlock()

	return []soapArg{
		{Name: "CurrentTransportState", Value: e.state},
		{Name: "CurrentTransportStatus", Value: "OK"},
		{Name: "TransportPlaySpeed", Value: "1"},
	}, nil
}

// actionGetPositionInfo reports the current position.
func (e *Emulator) actionGetPositionInfo() ([]soapArg, *upnpError) {
	e.mu.Lock()
	defer e.mu.Unlock()

	position := formatUPnPTime(e.positionLocked())
	duration := "NOT_IMPLEMENTED"
	if e.trackDuration > 0 {
		duration = formatUPnPTime(e.trackDuration)
	}

	return []soapArg{
		{Name: "Track", Value: "1"},
		{Name: "TrackDuration", Value: duration},
		{Name: "TrackMetaData", Value: e.meta.Raw},
		{Name: "TrackURI", Value: e.uri},
		{Name: "RelTime", Value: position},
		{Name: "AbsTime", Value: position},
		{Name: "RelCount", Value: "0"},
		{Name: "AbsCount", Value: "0"},
	}, nil
}

// actionGetCurrentTransportActions reports the actions this renderer accepts.
func (e *Emulator) actionGetCurrentTransportActions() ([]soapArg, *upnpError) {
	return []soapArg{{Name: "Actions", Value: "Play,Pause,Stop,Seek"}}, nil
}

// protocolInfo is what the emulator advertises in GetProtocolInfo. The list
// is advisory — renderers routinely mislist formats — but it must contain the
// profiles the sender is expected to offer.
var protocolInfo = []string{
	"http-get:*:video/mp4:*",
	"http-get:*:video/x-matroska:*",
	"http-get:*:video/mpeg:*",
	"http-get:*:audio/mpeg:*",
	"http-get:*:audio/mp4:*",
	"http-get:*:text/srt:*",
	"http-get:*:application/x-srt:*",
}

// actionGetProtocolInfo returns the Source and Sink protocolInfo lists.
func (e *Emulator) actionGetProtocolInfo() ([]soapArg, *upnpError) {
	list := strings.Join(protocolInfo, ",")
	return []soapArg{
		{Name: "Source", Value: list},
		{Name: "Sink", Value: list},
	}, nil
}

// canSetURILocked reports whether SetAVTransportURI is legal right now.
//
// The approval prompt does not lock the transport: it is reported as STOPPED,
// so a sender retrying the fallback chain is not punished for it.
func (e *Emulator) canSetURILocked() bool {
	return e.state == StateStopped || e.state == StateNoMediaPresent
}

// setStateLocked moves the transport to a new state and keeps the position
// clock and the in-flight media fetch consistent with it. The caller must
// hold e.mu.
func (e *Emulator) setStateLocked(state string) {
	if e.state == state {
		return
	}
	previous := e.state
	e.state = state

	switch state {
	case StatePlaying:
		e.posSince = time.Now()
	case StatePaused:
		if previous == StatePlaying && !e.posSince.IsZero() {
			e.posBase += time.Since(e.posSince)
		}
		e.posSince = time.Time{}
		e.cancelFetchLocked()
	default:
		// STOPPED, NO_MEDIA_PRESENT and TRANSITIONING all mean "not
		// fetching".
		e.posSince = time.Time{}
		e.cancelFetchLocked()
	}
}

// positionLocked returns the current play position. The caller must hold e.mu.
func (e *Emulator) positionLocked() time.Duration {
	if e.state == StatePlaying && !e.posSince.IsZero() {
		return e.posBase + time.Since(e.posSince)
	}
	return e.posBase
}

// resolveTrackDurationLocked picks the track duration from the DIDL metadata,
// falling back to the configured default. Zero means "unknown", which makes
// GetPositionInfo answer NOT_IMPLEMENTED and disables the seek bounds check.
func (e *Emulator) resolveTrackDurationLocked() time.Duration {
	if d, ok := parseUPnPTime(e.meta.Duration); ok && d > 0 {
		return d
	}
	if d, ok := parseUPnPTime(e.cfg.TrackDuration); ok && d > 0 {
		return d
	}
	return 0
}

// seekOffsetLocked converts a seek target into a byte offset.
//
// With a known track duration and size the offset is proportional; otherwise
// the configured byte rate is used. Either way the emulator issues a real
// ranged GET, which is what exercises the sender's Range implementation.
func (e *Emulator) seekOffsetLocked(target time.Duration) int64 {
	var size int64
	if e.probe != nil && e.probe.OK {
		size = e.probe.ContentLength
	}

	var offset int64
	if e.trackDuration > 0 && size > 0 {
		// float64 keeps a multi-gigabyte size from overflowing when scaled by
		// a nanosecond duration.
		offset = int64(float64(size) * float64(target) / float64(e.trackDuration))
	} else {
		offset = int64(target/time.Second) * e.cfg.SeekBytesPerSecond
	}

	if size > 0 && offset >= size {
		offset = size - 1
	}
	if offset < 0 {
		offset = 0
	}
	return offset
}

// startFetchLocked begins a real GET of the media URL. The caller must hold
// e.mu; the fetch itself runs without the lock so SOAP calls stay responsive.
func (e *Emulator) startFetchLocked(uri, rangeHeader, kind string) {
	e.cancelFetchLocked()

	ctx, cancel := context.WithCancel(e.ctx)
	e.fetchCancel = cancel

	e.wg.Add(1)
	go func() {
		defer e.wg.Done()
		defer cancel()
		e.fetchMedia(ctx, uri, rangeHeader, kind)
	}()
}

// startSubtitleFetchesLocked fetches every subtitle URL advertised in the
// current metadata, once per SetAVTransportURI.
//
// The emulator sends the same SEC_-prefixed User-Agent a real Samsung
// renderer sends, because some firmware only issues a subtitle request for a
// client that identifies itself that way (docs/SUBTITLES.md §3.4).
func (e *Emulator) startSubtitleFetchesLocked() {
	if len(e.pendingSubtitles) == 0 {
		return
	}
	pending := e.pendingSubtitles
	e.pendingSubtitles = nil

	for _, sub := range pending {
		e.wg.Add(1)
		go func(uri string) {
			defer e.wg.Done()
			e.fetchMedia(e.ctx, uri, "", kindSubtitle)
		}(sub)
	}
}

// cancelFetchLocked aborts the in-flight media fetch, if any. The caller must
// hold e.mu.
func (e *Emulator) cancelFetchLocked() {
	if e.fetchCancel != nil {
		e.fetchCancel()
		e.fetchCancel = nil
	}
}

// subtitlePathOf returns the path component of a subtitle URL, falling back
// to the raw string when it does not parse as a URL.
func subtitlePathOf(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if idx := strings.Index(trimmed, "://"); idx >= 0 {
		rest := trimmed[idx+3:]
		if slash := strings.Index(rest, "/"); slash >= 0 {
			return rest[slash:]
		}
		return "/"
	}
	return trimmed
}
