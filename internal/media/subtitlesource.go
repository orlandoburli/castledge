package media

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/orlandoburli/castledge/internal/subtitle"
)

// SubtitleSource serves a subtitle file as UTF-8.
//
// The file on disk is often not UTF-8 — Portuguese, Spanish, French and
// Turkish subtitle files are commonly ISO-8859-1 or Windows-1252. Served
// verbatim with a UTF-8 charset, the accents render as "v�?".
//
// The conversion happens once, when the source is created, so the serving
// path is a plain byte copy.
type SubtitleSource struct {
	// Path is the file on disk.
	Path string

	// Format is the subtitle format, e.g. "srt" or "vtt".
	Format string

	// Encoding is the encoding the file was detected as.
	Encoding subtitle.Encoding

	// Text is the decoded, UTF-8 subtitle content.
	Text string
}

// NewSubtitleSource reads a subtitle file and converts it to UTF-8.
func NewSubtitleSource(path string) (*SubtitleSource, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}

	text, enc := subtitle.Decode(data)

	src := &SubtitleSource{
		Path:     path,
		Format:   subtitleFormat(path),
		Encoding: enc,
		Text:     text,
	}

	// A WebVTT file stays WebVTT. Everything else is converted from
	// SubRip, which is the format these files are in.
	if src.Format != "vtt" {
		vtt, err := subtitle.ToWebVTT(text)
		if err != nil {
			// A file that does not parse as SubRip is served as-is:
			// a broken subtitle is better than no subtitle, and the
			// renderer may understand the original format.
			src.Format = "srt"
		} else {
			src.Text = vtt
			src.Format = "vtt"
		}
	}

	return src, nil
}

// subtitleFormat derives the format from the extension.
func subtitleFormat(path string) string {
	lower := strings.ToLower(path)
	switch {
	case strings.HasSuffix(lower, ".vtt"):
		return "vtt"
	case strings.HasSuffix(lower, ".ass"), strings.HasSuffix(lower, ".ssa"):
		return "ass"
	default:
		return "srt"
	}
}

// Open returns the converted subtitle text.
func (s *SubtitleSource) Open(offset int64) (io.ReadCloser, int64, error) {
	data := []byte(s.Text)
	if offset > int64(len(data)) {
		offset = int64(len(data))
	}
	return io.NopCloser(strings.NewReader(string(data[offset:]))), int64(len(data)), nil
}

// ContentType returns the MIME type for the subtitle.
func (s *SubtitleSource) ContentType() string {
	if s.Format == "vtt" {
		return "text/vtt; charset=utf-8"
	}
	return "text/srt; charset=utf-8"
}

// AcceptRanges reports whether byte-range requests are supported.
//
// Subtitles are small and fetched whole, but a range request must not be
// refused outright: some renderers probe with a range first.
func (s *SubtitleSource) AcceptRanges() bool { return true }
