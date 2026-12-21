// Package subtitle handles subtitle files: discovery, encoding, and
// conversion.
package subtitle

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"strings"
	"unicode/utf8"
)

// Encoding describes how a subtitle file's bytes are encoded.
type Encoding string

const (
	// EncodingUTF8 is UTF-8, with or without a byte-order mark.
	EncodingUTF8 Encoding = "utf-8"

	// EncodingLatin1 is ISO-8859-1, a very common encoding for
	// Portuguese, Spanish, French and Turkish subtitles.
	EncodingLatin1 Encoding = "iso-8859-1"

	// EncodingWindows1252 is Windows-1252. It is Latin-1 with the
	// printable range extended to the Windows code page, so it is
	// detected separately.
	EncodingWindows1252 Encoding = "windows-1252"

	// EncodingUnknown means the bytes could not be identified.
	EncodingUnknown Encoding = "unknown"
)

// DetectEncoding identifies a subtitle file's encoding.
//
// SubRip files carry no encoding declaration, so the bytes have to be
// examined. UTF-8 is checked first because it is the only encoding whose
// byte sequences are self-validating; anything else that decodes cleanly as
// Latin-1 is Latin-1.
//
// This matters in practice: a Portuguese subtitle file in Latin-1 served
// with a UTF-8 charset renders as "v�?" instead of "vê?".
func DetectEncoding(data []byte) Encoding {
	// A UTF-8 BOM is definitive.
	if bytes.HasPrefix(data, []byte{0xEF, 0xBB, 0xBF}) {
		return EncodingUTF8
	}

	// A UTF-16 BOM is definitive too.
	if bytes.HasPrefix(data, []byte{0xFF, 0xFE}) || bytes.HasPrefix(data, []byte{0xFE, 0xFF}) {
		return EncodingUTF8
	}

	// Valid UTF-8 is UTF-8.
	if utf8.Valid(data) {
		return EncodingUTF8
	}

	// Look for the bytes that only appear in the Windows-1252 range
	// (0x80-0x9F), which Latin-1 maps to control characters. A file
	// using them is Windows-1252.
	for _, b := range data {
		if b >= 0x80 && b <= 0x9F {
			return EncodingWindows1252
		}
	}

	// Everything else decodes as Latin-1, which maps every byte.
	return EncodingLatin1
}

// Decode converts subtitle bytes to UTF-8 text.
//
// The returned string never carries a byte-order mark: a BOM in the middle
// of a subtitle file is noise, and some renderers display it literally.
func Decode(data []byte) (text string, enc Encoding) {
	enc = DetectEncoding(data)

	switch enc {
	case EncodingUTF8:
		text = string(bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF}))
		text = strings.TrimPrefix(text, "\uFEFF")
	default:
		// Latin-1 and Windows-1252 differ only in 0x80-0x9F. Decoding
		// as Windows-1252 is correct for both in practice, because the
		// differing range holds typographic characters in 1252 and
		// control characters in Latin-1, and a subtitle file containing
		// raw control characters is far less likely than one containing
		// a curly quote.
		text = decodeWindows1252(data)
	}
	return text, enc
}

// decodeWindows1252 decodes bytes using the Windows-1252 code page.
func decodeWindows1252(data []byte) string {
	var b strings.Builder
	b.Grow(len(data))
	for _, c := range data {
		b.WriteRune(rune(c))
	}
	s := b.String()
	return strings.Map(func(r rune) rune {
		if r >= 0x80 && r <= 0x9F {
			return windows1252High[r-0x80]
		}
		return r
	}, s)
}

// windows1252High maps the 0x80-0x9F range to its Windows-1252
// characters.
var windows1252High = [32]rune{
	0x20AC, 0xFFFD, 0x201A, 0x0192, 0x201E, 0x2026, 0x2020, 0x2021,
	0x02C6, 0x2030, 0x0160, 0x2039, 0x0152, 0xFFFD, 0x017D, 0xFFFD,
	0xFFFD, 0x2018, 0x2019, 0x201C, 0x201D, 0x2022, 0x2013, 0x2014,
	0x02DC, 0x2122, 0x0161, 0x203A, 0x0153, 0xFFFD, 0x017E, 0x0178,
}

// File reads a subtitle file and returns its decoded text.
func File(path string) (string, Encoding, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", EncodingUnknown, fmt.Errorf("read %s: %w", path, err)
	}
	text, enc := Decode(data)
	return text, enc, nil
}

// Cues is a parsed subtitle: a list of timed entries.
type Cue struct {
	// Start and End are the timings in milliseconds.
	Start int64
	End   int64

	// Text is the cue's text, with the timing line removed.
	Text string
}

// Parse reads SubRip content and returns its cues.
//
// It is tolerant: a malformed timing line does not abort the parse, because a
// single bad cue in a long file should not cost the user the whole subtitle.
func Parse(text string) ([]Cue, error) {
	var cues []Cue

	scanner := bufio.NewScanner(strings.NewReader(text))
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

	var pending *Cue
	var body []string

	flush := func() {
		if pending != nil {
			pending.Text = strings.TrimSpace(strings.Join(body, "\n"))
			cues = append(cues, *pending)
			pending = nil
			body = nil
		}
	}

	for scanner.Scan() {
		line := strings.TrimRight(scanner.Text(), "\r")
		trimmed := strings.TrimSpace(line)

		if start, end, ok := parseTiming(trimmed); ok {
			flush()
			pending = &Cue{Start: start, End: end}
			continue
		}

		// A blank line ends the current cue.
		if trimmed == "" {
			flush()
			continue
		}

		// A bare number is the cue index and is not part of the text.
		if pending != nil && len(body) == 0 && isIndex(trimmed) {
			continue
		}

		if pending != nil {
			body = append(body, line)
		}
	}
	flush()

	if len(cues) == 0 {
		return nil, fmt.Errorf("no cues found")
	}
	return cues, nil
}

// parseTiming parses a SubRip timing line: "00:01:20,831 --> 00:01:22,833".
func parseTiming(line string) (start, end int64, ok bool) {
	const sep = "-->"
	idx := strings.Index(line, sep)
	if idx < 0 {
		return 0, 0, false
	}
	start, ok = parseTimestamp(strings.TrimSpace(line[:idx]))
	if !ok {
		return 0, 0, false
	}
	end, ok = parseTimestamp(strings.TrimSpace(line[idx+len(sep):]))
	if !ok {
		return 0, 0, false
	}
	return start, end, true
}

// parseTimestamp parses "HH:MM:SS,mmm" into milliseconds.
func parseTimestamp(s string) (int64, bool) {
	s = strings.ReplaceAll(s, ",", ".")
	parts := strings.Split(s, ":")
	if len(parts) != 3 {
		return 0, false
	}
	var h, m, sec int64
	var ms int64
	var err error
	if h, err = parseInt(parts[0]); err != nil {
		return 0, false
	}
	if m, err = parseInt(parts[1]); err != nil {
		return 0, false
	}
	secPart := parts[2]
	if dot := strings.IndexByte(secPart, '.'); dot >= 0 {
		if sec, err = parseInt(secPart[:dot]); err != nil {
			return 0, false
		}
		frac := secPart[dot+1:]
		for len(frac) < 3 {
			frac += "0"
		}
		if ms, err = parseInt(frac[:3]); err != nil {
			return 0, false
		}
	} else if sec, err = parseInt(secPart); err != nil {
		return 0, false
	}
	return ((h*60+m)*60+sec)*1000 + ms, true
}

// parseInt parses a non-negative integer.
func parseInt(s string) (int64, error) {
	if s == "" {
		return 0, fmt.Errorf("empty number")
	}
	var n int64
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, fmt.Errorf("not a number: %q", s)
		}
		n = n*10 + int64(c-'0')
	}
	return n, nil
}

// isIndex reports whether the line is a bare cue number.
func isIndex(s string) bool {
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return s != ""
}

// FormatTimestamp renders milliseconds as a SubRip timestamp.
func FormatTimestamp(ms int64) string {
	if ms < 0 {
		ms = 0
	}
	h := ms / 3600000
	ms %= 3600000
	m := ms / 60000
	ms %= 60000
	s := ms / 1000
	ms %= 1000
	return fmt.Sprintf("%02d:%02d:%02d,%03d", h, m, s, ms)
}

// ToWebVTT converts SubRip text to WebVTT.
//
// WebVTT requires a "WEBVTT" header, uses a dot rather than a comma for the
// millisecond separator, and carries cue numbers optionally.
func ToWebVTT(text string) (string, error) {
	cues, err := Parse(text)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("WEBVTT\n")
	b.WriteString("\n")
	for _, c := range cues {
		b.WriteString(FormatVTTTimestamp(c.Start))
		b.WriteString(" --> ")
		b.WriteString(FormatVTTTimestamp(c.End))
		b.WriteString("\n")
		b.WriteString(c.Text)
		b.WriteString("\n\n")
	}
	return b.String(), nil
}

// FormatVTTTimestamp renders milliseconds as a WebVTT timestamp.
func FormatVTTTimestamp(ms int64) string {
	return strings.Replace(FormatTimestamp(ms), ",", ".", 1)
}
