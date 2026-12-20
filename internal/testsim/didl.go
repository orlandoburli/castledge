package testsim

import (
	"encoding/xml"
	"io"
	"strconv"
	"strings"
)

// didlMetadata is the subset of DIDL-Lite the emulator cares about: how long
// the track is, how big it is, and where the sidecar subtitle lives.
type didlMetadata struct {
	// Raw is the metadata exactly as it arrived, echoed back by
	// GetPositionInfo as TrackMetaData.
	Raw string

	// Duration is the duration attribute of the first media <res>, raw.
	// Empty when the sender omitted it.
	Duration string

	// Size is the size attribute of the first media <res>, 0 when absent.
	Size int64

	// MediaURL is the URL carried by the first non-subtitle <res>. It is only
	// used for logging: CurrentURI is the authoritative media location.
	MediaURL string

	// SubtitleURLs are every subtitle location found in the metadata, from
	// either a subtitle <res> or Samsung's sec:CaptionInfoEx extension.
	SubtitleURLs []string
}

// isSubtitleProtocolInfo reports whether a protocolInfo string describes a
// text subtitle rather than playable media. Samsung accepts both text/srt and
// application/x-srt, and some renderers want text/vtt (docs/SUBTITLES.md §3).
func isSubtitleProtocolInfo(protocolInfo string) bool {
	p := strings.ToLower(protocolInfo)
	return strings.Contains(p, "text/srt") ||
		strings.Contains(p, "application/x-srt") ||
		strings.Contains(p, "text/vtt") ||
		strings.Contains(p, "subtitle")
}

// parseDIDL extracts the fields the emulator models from a CurrentURIMetaData
// argument. It is deliberately forgiving: a sender that sends empty metadata,
// or metadata that does not parse, must not stop the emulator from working.
func parseDIDL(raw string) didlMetadata {
	meta := didlMetadata{Raw: raw}
	if strings.TrimSpace(raw) == "" {
		return meta
	}

	dec := xml.NewDecoder(strings.NewReader(raw))
	// Chardata is unescaped by the decoder, so an escaped DIDL document
	// arrives here as real XML, and a doubly-escaped one as text.
	for {
		tok, err := dec.Token()
		if err != nil {
			if err == io.EOF {
				break
			}
			// Malformed metadata is not fatal; keep whatever was read.
			break
		}

		start, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}

		switch start.Name.Local {
		case "res":
			protocolInfo := attrValue(start.Attr, "protocolInfo")
			duration := attrValue(start.Attr, "duration")
			size := attrValue(start.Attr, "size")
			url := strings.TrimSpace(elementText(dec, start))
			if url == "" {
				continue
			}
			if isSubtitleProtocolInfo(protocolInfo) {
				meta.SubtitleURLs = appendUnique(meta.SubtitleURLs, url)
				continue
			}
			if meta.MediaURL == "" {
				meta.MediaURL = url
				meta.Duration = duration
				meta.Size = parseInt64(size)
			}
		case "CaptionInfoEx":
			// Samsung's non-standard sidecar extension, in the sec namespace
			// (docs/PROTOCOLS.md §2.4).
			if url := strings.TrimSpace(elementText(dec, start)); url != "" {
				meta.SubtitleURLs = appendUnique(meta.SubtitleURLs, url)
			}
		}
	}

	return meta
}

// attrValue returns the value of the named attribute, or "".
func attrValue(attrs []xml.Attr, name string) string {
	for _, a := range attrs {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

// elementText consumes tokens until the element started by start ends and
// returns its character data.
func elementText(dec *xml.Decoder, start xml.StartElement) string {
	var b strings.Builder
	depth := 1
	for depth > 0 {
		tok, err := dec.Token()
		if err != nil {
			return b.String()
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
		case xml.EndElement:
			depth--
			if depth == 0 && t.Name.Local != start.Name.Local {
				return b.String()
			}
		case xml.CharData:
			if depth == 1 {
				b.Write(t)
			}
		}
	}
	return b.String()
}

// parseInt64 parses a decimal integer, returning 0 for anything unparseable.
// DIDL size attributes are advisory, so a malformed one is not worth failing
// over.
func parseInt64(s string) int64 {
	n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil {
		return 0
	}
	return n
}

// appendUnique appends s unless it is already present.
func appendUnique(list []string, s string) []string {
	for _, existing := range list {
		if existing == s {
			return list
		}
	}
	return append(list, s)
}
