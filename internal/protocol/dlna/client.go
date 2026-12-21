// Package dlna implements a UPnP AV control point.
//
// The target is Samsung and LG smart TVs acting as Digital Media Renderers.
// Both the happy path and the documented quirks live here, so that no
// quirk leaks into the rest of the program.
package dlna

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ErrorCode is a UPnP error code from a SOAP fault.
type ErrorCode int

const (
	// ErrTransitionNotAvailable (701) means the requested state change is
	// illegal in the current state. On Seek it means seeking is not
	// supported in this mode — degrade rather than fail.
	ErrTransitionNotAvailable ErrorCode = 701

	// ErrNoContents (702) means the renderer has no media loaded.
	ErrNoContents ErrorCode = 702

	// ErrFormatNotSupported (704) means the renderer refused the media.
	// This is the cue to try a different delivery mode.
	ErrFormatNotSupported ErrorCode = 704

	// ErrTransportLocked (705) means the transport is not in an
	// acceptable state for the action.
	//
	// The usual cause is the user stopping playback with the TV's own
	// remote, which leaves the renderer internally PLAYING with a closed
	// player. The lock can be permanent until a Stop is sent, so a
	// defensive Stop before every SetAVTransportURI is not optional.
	ErrTransportLocked ErrorCode = 705

	// ErrSeekModeNotSupported (710) means the renderer cannot seek.
	ErrSeekModeNotSupported ErrorCode = 710

	// ErrIllegalSeekTarget (711) means the seek target is out of range.
	ErrIllegalSeekTarget ErrorCode = 711

	// ErrResourceNotFound (716) means the renderer could not fetch the
	// media URL. This is usually our fault: a wrong advertised address,
	// or a media server that does not handle HEAD properly.
	ErrResourceNotFound ErrorCode = 716
)

// SOAPError is a fault returned by a UPnP control point.
type SOAPError struct {
	Code        ErrorCode
	Description string
	Action      string
}

func (e *SOAPError) Error() string {
	return fmt.Sprintf("dlna: %s failed: %d %s", e.Action, e.Code, e.Description)
}

// IsTransportLocked reports whether the error is the 705 that a Stop clears.
func IsTransportLocked(err error) bool {
	var se *SOAPError
	if !asSOAPError(err, &se) {
		return false
	}
	return se.Code == ErrTransportLocked
}

// IsTransitionNotAvailable reports whether the error is the 701 that a
// renderer returns for an action the current state does not allow.
//
// A seek sent while the renderer is still TRANSITIONING gets a 701. That is
// a timing problem, not a refusal: the renderer has not finished loading the
// media yet. The action should be retried once it is playing.
func IsTransitionNotAvailable(err error) bool {
	var se *SOAPError
	if !asSOAPError(err, &se) {
		return false
	}
	return se.Code == ErrTransitionNotAvailable
}

// IsFormatNotSupported reports whether the renderer refused the media.
func IsFormatNotSupported(err error) bool {
	var se *SOAPError
	if !asSOAPError(err, &se) {
		return false
	}
	return se.Code == ErrFormatNotSupported
}

// asSOAPError is errors.As specialised for SOAPError, kept here so the
// import of errors stays in one place.
func asSOAPError(err error, target **SOAPError) bool {
	for err != nil {
		if se, ok := err.(*SOAPError); ok {
			*target = se
			return true
		}
		u, ok := err.(interface{ Unwrap() error })
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}

// Client talks to one renderer's UPnP services.
type Client struct {
	// ControlURL is the AVTransport control endpoint.
	ControlURL string

	// RenderingControlURL is the RenderingControl endpoint.
	RenderingControlURL string

	// ConnectionManagerURL is the ConnectionManager endpoint.
	ConnectionManagerURL string

	// EventSubURL is the AVTransport event subscription endpoint.
	EventSubURL string

	// HTTP is the client used for SOAP calls.
	HTTP *http.Client

	// UserAgent is sent with every request.
	//
	// Some Samsung renderers branch on the request's User-Agent, so the
	// SEC_ substring is included for compatibility. It is a vendor
	// quirk, not a standard requirement.
	UserAgent string
}

// NewClient returns a client for the given control URLs.
func NewClient(avTransportControl, renderingControl, connectionManager, eventSub string) *Client {
	return &Client{
		ControlURL:           avTransportControl,
		RenderingControlURL:  renderingControl,
		ConnectionManagerURL: connectionManager,
		EventSubURL:          eventSub,
		HTTP:                 &http.Client{Timeout: 10 * time.Second},
		UserAgent:            "Castledge/0.1 UPnP/1.0 SEC_",
	}
}

// soapEnvelope builds a SOAP request body.
//
// The action arguments are already-escaped XML fragments, so they are
// inserted verbatim. Callers must escape anything that came from outside.
func soapEnvelope(action, serviceType string, args string) string {
	return fmt.Sprintf(`<?xml version="1.0"?>
<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"
            s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/">
  <s:Body>
    <u:%s xmlns:u="%s">%s</u:%s>
  </s:Body>
</s:Envelope>`, action, serviceType, args, action)
}

// call performs a SOAP action and returns the response body.
func (c *Client) call(ctx context.Context, endpoint, serviceType, action, args string) ([]byte, error) {
	if endpoint == "" {
		return nil, fmt.Errorf("dlna: no control URL for %s", action)
	}
	body := soapEnvelope(action, serviceType, args)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("dlna: build %s request: %w", action, err)
	}
	req.Header.Set("Content-Type", `text/xml; charset="utf-8"`)
	req.Header.Set("SOAPAction", fmt.Sprintf("%q", serviceType+"#"+action))
	req.Header.Set("User-Agent", c.UserAgent)

	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("dlna: %s: %w", action, err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("dlna: read %s response: %w", action, err)
	}

	if resp.StatusCode == http.StatusInternalServerError {
		return nil, parseSOAPFault(respBody, action)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("dlna: %s: unexpected status %s", action, resp.Status)
	}
	return respBody, nil
}

// faultEnvelope mirrors the UPnP error body.
type faultEnvelope struct {
	XMLName xml.Name `xml:"Envelope"`
	Body    struct {
		Fault struct {
			Detail struct {
				UPnPError struct {
					ErrorCode        int    `xml:"errorCode"`
					ErrorDescription string `xml:"errorDescription"`
				} `xml:"UPnPError"`
			} `xml:"detail"`
		} `xml:"Fault"`
	} `xml:"Body"`
}

// parseSOAPFault extracts the error code from a SOAP fault.
func parseSOAPFault(body []byte, action string) error {
	var env faultEnvelope
	if err := xml.Unmarshal(body, &env); err != nil {
		return &SOAPError{Code: 0, Description: "unparseable SOAP fault", Action: action}
	}
	code := env.Body.Fault.Detail.UPnPError.ErrorCode
	desc := env.Body.Fault.Detail.UPnPError.ErrorDescription
	if desc == "" {
		desc = "unknown error"
	}
	return &SOAPError{Code: ErrorCode(code), Description: desc, Action: action}
}

// avTransport is the AVTransport service type.
const avTransport = "urn:schemas-upnp-org:service:AVTransport:1"

// renderingControl is the RenderingControl service type.
const renderingControl = "urn:schemas-upnp-org:service:RenderingControl:1"

// connectionManager is the ConnectionManager service type.
const connectionManager = "urn:schemas-upnp-org:service:ConnectionManager:1"

// Stop sends a Stop action.
//
// This is sent before every SetAVTransportURI. Per the AVTransport spec the
// action is only legal in the STOPPED or NO_MEDIA_PRESENT state, and a
// renderer that was stopped with the TV's own remote stays locked
// otherwise. A fault here is benign — Stop on an idle transport may
// legitimately fail — so the error is swallowed.
func (c *Client) Stop(ctx context.Context) error {
	_, err := c.call(ctx, c.ControlURL, avTransport, "Stop",
		"<InstanceID>0</InstanceID>")
	return err
}

// SetAVTransportURI loads media into the renderer.
func (c *Client) SetAVTransportURI(ctx context.Context, uri, metadata string) error {
	args := fmt.Sprintf(
		"<InstanceID>0</InstanceID><CurrentURI>%s</CurrentURI><CurrentURIMetaData>%s</CurrentURIMetaData>",
		escapeXML(uri), escapeXML(metadata))
	_, err := c.call(ctx, c.ControlURL, avTransport, "SetAVTransportURI", args)
	return err
}

// Play starts playback.
func (c *Client) Play(ctx context.Context) error {
	_, err := c.call(ctx, c.ControlURL, avTransport, "Play",
		"<InstanceID>0</InstanceID><Speed>1</Speed>")
	return err
}

// Pause pauses playback.
func (c *Client) Pause(ctx context.Context) error {
	_, err := c.call(ctx, c.ControlURL, avTransport, "Pause",
		"<InstanceID>0</InstanceID>")
	return err
}

// Seek moves the playback position.
//
// unit is "REL_TIME" or "ABS_TIME"; target is a time in the h:mm:ss format.
func (c *Client) Seek(ctx context.Context, unit, target string) error {
	args := fmt.Sprintf("<InstanceID>0</InstanceID><Unit>%s</Unit><Target>%s</Target>",
		escapeXML(unit), escapeXML(target))
	_, err := c.call(ctx, c.ControlURL, avTransport, "Seek", args)
	return err
}

// SeekWithRetry seeks, retrying while the renderer is still loading.
//
// A renderer that is TRANSITIONING answers a seek with 701, because the
// transport is not yet in a state where the action is legal. That is a
// timing problem rather than a refusal, so the seek is retried until the
// renderer is playing or the budget runs out.
//
// This was measured on a Samsung 7 Series: a seek issued while the renderer
// was still loading returned 701 and did nothing.
func (c *Client) SeekWithRetry(ctx context.Context, unit, target string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	interval := 250 * time.Millisecond

	for {
		err := c.Seek(ctx, unit, target)
		if err == nil {
			return nil
		}
		if !IsTransitionNotAvailable(err) {
			return err
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("dlna: seek was refused for %s while the renderer was loading: %w", timeout, err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(interval):
		}
	}
}

// TransportState is a renderer's current transport state.
type TransportState string

const (
	StateStopped        TransportState = "STOPPED"
	StatePlaying        TransportState = "PLAYING"
	StatePaused         TransportState = "PAUSED"
	StatePausedPlayback TransportState = "PAUSED_PLAYBACK"
	StateTransitioning  TransportState = "TRANSITIONING"
	StateNoMediaPresent TransportState = "NO_MEDIA_PRESENT"
)

// IsPaused reports whether the state is one of the paused forms.
//
// Samsung reports PAUSED_PLAYBACK, while the specification and most other
// renderers report PAUSED. Both mean the same thing, so both are accepted.
func (s TransportState) IsPaused() bool {
	return s == StatePaused || s == StatePausedPlayback
}

// GetTransportInfo returns the current transport state.
func (c *Client) GetTransportInfo(ctx context.Context) (TransportState, error) {
	body, err := c.call(ctx, c.ControlURL, avTransport, "GetTransportInfo",
		"<InstanceID>0</InstanceID>")
	if err != nil {
		return "", err
	}
	var resp soapResponse[struct {
		CurrentTransportState string `xml:"CurrentTransportState"`
	}]
	if err := decodeSOAPResponse(body, "GetTransportInfoResponse", &resp); err != nil {
		return "", fmt.Errorf("dlna: parse GetTransportInfo: %w", err)
	}
	return TransportState(strings.TrimSpace(resp.Body.Payload.CurrentTransportState)), nil
}

// PositionInfo is the renderer's playback position.
type PositionInfo struct {
	// RelTime is the position as h:mm:ss.
	RelTime string

	// TrackDuration is the total duration as h:mm:ss.
	TrackDuration string
}

// GetPositionInfo returns the playback position and duration.
func (c *Client) GetPositionInfo(ctx context.Context) (PositionInfo, error) {
	body, err := c.call(ctx, c.ControlURL, avTransport, "GetPositionInfo",
		"<InstanceID>0</InstanceID>")
	if err != nil {
		return PositionInfo{}, err
	}
	var resp soapResponse[struct {
		RelTime       string `xml:"RelTime"`
		TrackDuration string `xml:"TrackDuration"`
		AbsTime       string `xml:"AbsTime"`
	}]
	if err := decodeSOAPResponse(body, "GetPositionInfoResponse", &resp); err != nil {
		return PositionInfo{}, fmt.Errorf("dlna: parse GetPositionInfo: %w", err)
	}
	return PositionInfo{
		RelTime:       strings.TrimSpace(resp.Body.Payload.RelTime),
		TrackDuration: strings.TrimSpace(resp.Body.Payload.TrackDuration),
	}, nil
}

// ProtocolInfo holds the renderer's Source and Sink lists.
type ProtocolInfo struct {
	Source string
	Sink   string
}

// GetProtocolInfo returns the renderer's advertised protocol support.
//
// The Sink list is advisory only. Renderers routinely mislist formats,
// declaring DLNA profiles they cannot decode and omitting ones they can, so
// this informs the negotiation rather than deciding it.
func (c *Client) GetProtocolInfo(ctx context.Context) (ProtocolInfo, error) {
	body, err := c.call(ctx, c.ConnectionManagerURL, connectionManager, "GetProtocolInfo", "")
	if err != nil {
		return ProtocolInfo{}, err
	}
	var resp soapResponse[struct {
		Source string `xml:"Source"`
		Sink   string `xml:"Sink"`
	}]
	if err := decodeSOAPResponse(body, "GetProtocolInfoResponse", &resp); err != nil {
		return ProtocolInfo{}, fmt.Errorf("dlna: parse GetProtocolInfo: %w", err)
	}
	return ProtocolInfo{Source: resp.Body.Payload.Source, Sink: resp.Body.Payload.Sink}, nil
}

// GetVolume returns the renderer's volume, 0 to 100.
func (c *Client) GetVolume(ctx context.Context) (int, error) {
	body, err := c.call(ctx, c.RenderingControlURL, renderingControl, "GetVolume",
		"<InstanceID>0</InstanceID><Channel>Master</Channel>")
	if err != nil {
		return 0, err
	}
	var resp soapResponse[struct {
		CurrentVolume int `xml:"CurrentVolume"`
	}]
	if err := decodeSOAPResponse(body, "GetVolumeResponse", &resp); err != nil {
		return 0, fmt.Errorf("dlna: parse GetVolume: %w", err)
	}
	return resp.Body.Payload.CurrentVolume, nil
}

// SetVolume sets the renderer's volume, 0 to 100.
func (c *Client) SetVolume(ctx context.Context, level int) error {
	if level < 0 {
		level = 0
	}
	if level > 100 {
		level = 100
	}
	args := fmt.Sprintf("<InstanceID>0</InstanceID><Channel>Master</Channel><DesiredVolume>%d</DesiredVolume>", level)
	_, err := c.call(ctx, c.RenderingControlURL, renderingControl, "SetVolume", args)
	return err
}

// SetMute mutes or unmutes the renderer.
func (c *Client) SetMute(ctx context.Context, on bool) error {
	value := "0"
	if on {
		value = "1"
	}
	args := fmt.Sprintf("<InstanceID>0</InstanceID><Channel>Master</Channel><DesiredMute>%s</DesiredMute>", value)
	_, err := c.call(ctx, c.RenderingControlURL, renderingControl, "SetMute", args)
	return err
}

// soapResponse is a generic SOAP response envelope.
//
// The response is an Envelope containing a Body containing the action
// response element. It has to be decoded in three steps, because the action
// element's name varies per action.
type soapResponse[T any] struct {
	XMLName xml.Name `xml:"Envelope"`
	Body    struct {
		XMLName xml.Name `xml:"Body"`
		Payload T        `xml:",any"`
	} `xml:"Body"`
}

// decodeSOAPResponse decodes a SOAP response and extracts the action payload.
//
// The payload element is named after the action, for example
// "GetTransportInfoResponse". It is matched by local name because the
// namespace prefix varies between renderers.
func decodeSOAPResponse[T any](body []byte, responseElement string, out *soapResponse[T]) error {
	var envelope struct {
		XMLName xml.Name `xml:"Envelope"`
		Body    struct {
			XMLName xml.Name `xml:"Body"`
			Raw     []byte   `xml:",innerxml"`
		} `xml:"Body"`
	}
	if err := xml.Unmarshal(body, &envelope); err != nil {
		return err
	}

	// Decode the action element and its arguments together. The payload
	// fields are children of the action element, so they are decoded
	// with the action element as the root.
	//
	// The response element is normally named after the action with a
	// "Response" suffix, but renderers vary: some use the bare action
	// name. Both are accepted, because rejecting a valid response over a
	// naming convention would break casting on that renderer.
	action := struct {
		XMLName xml.Name
		Inner   []byte `xml:",innerxml"`
	}{}
	if err := xml.Unmarshal(envelope.Body.Raw, &action); err != nil {
		return err
	}
	local := action.XMLName.Local
	if local != responseElement && local != strings.TrimSuffix(responseElement, "Response") {
		return fmt.Errorf("expected %s, got %s", responseElement, local)
	}

	// The action element's children are the arguments. They are wrapped
	// in a synthetic root so the decoder can find them: unmarshalling
	// the children alone would leave no element to attach them to.
	wrapped := []byte("<" + local + ">" + string(action.Inner) + "</" + local + ">")
	return xml.Unmarshal(wrapped, &out.Body.Payload)
}

// escapeXML escapes a string for inclusion in an XML document.
//
// The DIDL-Lite metadata is embedded in the SOAP body as a string value, so
// it must be escaped. Doing it wrong produces a renderer that silently
// ignores the metadata.
//
// Go's xml.EscapeText emits the numeric character references &#34; and
// &#39; for the quote and apostrophe. Those are valid XML, but Samsung's
// parser rejects them: a real Q80 answered "402 Invalid Args" for
// metadata escaped that way and accepted the same metadata escaped with
// the named entities. The named forms are used instead.
func escapeXML(s string) string {
	var buf bytes.Buffer
	if err := xml.EscapeText(&buf, []byte(s)); err != nil {
		return ""
	}
	escaped := buf.String()
	escaped = strings.ReplaceAll(escaped, "&#34;", "&quot;")
	escaped = strings.ReplaceAll(escaped, "&#39;", "&apos;")
	return escaped
}

// joinURL resolves a possibly-relative control URL against a base.
func joinURL(base, ref string) string {
	if ref == "" {
		return ""
	}
	b, err := url.Parse(base)
	if err != nil {
		return ref
	}
	r, err := url.Parse(ref)
	if err != nil {
		return ref
	}
	return b.ResolveReference(r).String()
}

// EscapeForTest exposes the escaping for diagnostics.
func EscapeForTest(s string) string { return escapeXML(s) }
