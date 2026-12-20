package dlna

import (
	"encoding/xml"
	"fmt"
	"strings"
)

// DIDLOptions describes the item being cast.
type DIDLOptions struct {
	// Title is the display title.
	Title string

	// URI is the media URL the renderer will fetch.
	URI string

	// ContentType is the MIME type of the media.
	ContentType string

	// ProtocolInfo is the DLNA protocol info string. When empty, a
	// generic one is derived from the content type.
	ProtocolInfo string

	// SizeBytes is the media size, when known.
	SizeBytes int64

	// DurationSeconds is the media duration, when known.
	DurationSeconds float64

	// SubtitleURI is the URL of a sidecar subtitle, when one is
	// attached. It is advertised with a second res element.
	SubtitleURI string

	// SubtitleContentType is the MIME type of the subtitle.
	SubtitleContentType string

	// Samsung enables Samsung's non-standard sec:CaptionInfoEx
	// element, which is how a Tizen TV finds an external subtitle.
	Samsung bool
}

// didlFileFlags are the DLNA.ORG_FLAGS for a seekable, static file.
//
// Streaming + connection stalling + DLNA v1.5.
const didlFileFlags = "01300000000000000000000000000000"

// didlLiveFlags are the DLNA.ORG_FLAGS for a live stream.
//
// Sender paced + s0/sN increasing + streaming + stalling + DLNA v1.5.
const didlLiveFlags = "8D300000000000000000000000000000"

// BuildDIDL builds the DIDL-Lite metadata document.
//
// The result is a plain XML string, not yet escaped: it is escaped when it
// is embedded in the SOAP body.
func BuildDIDL(opts DIDLOptions) string {
	var b strings.Builder
	b.WriteString(`<DIDL-Lite xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/"`)
	b.WriteString(` xmlns:dc="http://purl.org/dc/elements/1.1/"`)
	b.WriteString(` xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/"`)
	if opts.Samsung {
		// The sec namespace must be declared on the root element for
		// the CaptionInfoEx element to be understood.
		b.WriteString(` xmlns:sec="http://www.sec.co.kr/"`)
	}
	b.WriteString(`>`)

	b.WriteString(`<item id="0" parentID="0" restricted="1">`)
	b.WriteString(`<dc:title>` + xmlText(opts.Title) + `</dc:title>`)
	b.WriteString(`<upnp:class>object.item.videoItem.movie</upnp:class>`)

	// The media resource.
	protocolInfo := opts.ProtocolInfo
	if protocolInfo == "" {
		protocolInfo = DefaultProtocolInfo(opts.ContentType, true)
	}
	b.WriteString(`<res protocolInfo="` + xmlAttr(protocolInfo) + `"`)
	if opts.DurationSeconds > 0 {
		b.WriteString(` duration="` + formatDuration(opts.DurationSeconds) + `"`)
	}
	if opts.SizeBytes > 0 {
		b.WriteString(` size="` + fmt.Sprintf("%d", opts.SizeBytes) + `"`)
	}
	b.WriteString(`>` + xmlText(opts.URI) + `</res>`)

	// A sidecar subtitle is advertised with a second res element. Some
	// renderers want application/x-srt rather than text/srt, so the
	// generic text/srt form is used and the alternate is tried by the
	// fallback chain.
	if opts.SubtitleURI != "" {
		subType := opts.SubtitleContentType
		if subType == "" {
			subType = "text/srt"
		}
		b.WriteString(`<res protocolInfo="http-get:*:` + xmlAttr(subType) + `:*">`)
		b.WriteString(xmlText(opts.SubtitleURI) + `</res>`)
	}

	// Samsung's non-standard extension for external subtitles.
	if opts.Samsung && opts.SubtitleURI != "" {
		b.WriteString(`<sec:CaptionInfoEx sec:type="srt"`)
		b.WriteString(` protocolInfo="http-get:*:application/x-srt:*">`)
		b.WriteString(xmlText(opts.SubtitleURI))
		b.WriteString(`</sec:CaptionInfoEx>`)
	}

	b.WriteString(`</item>`)
	b.WriteString(`</DIDL-Lite>`)
	return b.String()
}

// DefaultProtocolInfo builds a protocolInfo string for a content type.
//
// The DLNA.ORG_PN profile is deliberately omitted. Declaring a specific
// profile means claiming conformance to it, and a renderer that checks the
// profile strictly will reject a stream that does not match. The operation
// and flag fields are declared because they describe what the server
// actually does.
func DefaultProtocolInfo(contentType string, seekable bool) string {
	op := "01" // byte-range seek
	flags := didlFileFlags
	if !seekable {
		op = "00"
		flags = didlLiveFlags
	}
	return fmt.Sprintf("http-get:*:%s:DLNA.ORG_OP=%s;DLNA.ORG_CI=0;DLNA.ORG_FLAGS=%s",
		contentType, op, flags)
}

// formatDuration converts seconds to the UPnP h:mm:ss.mmm form.
func formatDuration(seconds float64) string {
	if seconds < 0 {
		seconds = 0
	}
	total := int(seconds)
	h := total / 3600
	m := (total % 3600) / 60
	s := total % 60
	ms := int((seconds - float64(total)) * 1000)
	return fmt.Sprintf("%d:%02d:%02d.%03d", h, m, s, ms)
}

// xmlText escapes text content.
func xmlText(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

// xmlAttr escapes an attribute value.
func xmlAttr(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}
