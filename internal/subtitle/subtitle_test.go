package subtitle

import (
	"strings"
	"testing"
)

// TestDetectEncoding covers the encodings that appear in real subtitle
// files.
func TestDetectEncoding(t *testing.T) {
	tests := []struct {
		name string
		data []byte
		want Encoding
	}{
		{"empty", nil, EncodingUTF8},
		{"ascii", []byte("1\n00:00:01,000 --> 00:00:02,000\nHello\n"), EncodingUTF8},
		{"utf-8 with accents", []byte("você"), EncodingUTF8},
		{"utf-8 with BOM", append([]byte{0xEF, 0xBB, 0xBF}, []byte("hello")...), EncodingUTF8},
		{"latin-1", []byte{0x76, 0xEA}, EncodingLatin1},
		{"windows-1252", []byte{0x93, 0x71, 0x94}, EncodingWindows1252},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := DetectEncoding(tc.data); got != tc.want {
				t.Errorf("DetectEncoding = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestDecodeLatin1 checks the accented characters survive.
//
// This is the case that matters: a Portuguese subtitle in Latin-1 served
// with a UTF-8 charset renders as "v�?" on the TV.
func TestDecodeLatin1(t *testing.T) {
	// "você" in Latin-1: v=0x76, o=0x6F, c=0x63, ê=0xEA.
	// Only the ê is outside ASCII; the rest of the word is plain.
	data := []byte{'v', 'o', 'c', 0xEA}
	text, enc := Decode(data)
	if enc != EncodingLatin1 {
		t.Errorf("encoding = %q, want %q", enc, EncodingLatin1)
	}
	if text != "você" {
		t.Errorf("decoded = %q, want %q", text, "você")
	}
	if !isUTF8(text) {
		t.Error("the decoded text is not valid UTF-8")
	}
}

// TestDecodeWindows1252 checks the typographic characters.
func TestDecodeWindows1252(t *testing.T) {
	// 0x93 and 0x94 are the Windows-1252 curly quotes.
	data := []byte{0x93, 'h', 'i', 0x94}
	text, enc := Decode(data)
	if enc != EncodingWindows1252 {
		t.Errorf("encoding = %q, want %q", enc, EncodingWindows1252)
	}
	if !strings.Contains(text, "“") || !strings.Contains(text, "”") {
		t.Errorf("decoded = %q, want curly quotes", text)
	}
}

// TestDecodeStripsBOM checks the byte-order mark is removed.
//
// A BOM in the middle of a subtitle file is noise, and some renderers
// display it literally as a character before the first cue.
func TestDecodeStripsBOM(t *testing.T) {
	data := append([]byte{0xEF, 0xBB, 0xBF}, []byte("1\n00:00:01,000 --> 00:00:02,000\nHi\n")...)
	text, _ := Decode(data)
	if strings.HasPrefix(text, "\uFEFF") {
		t.Error("the BOM was not stripped")
	}
}

// TestParse checks the cue parser.
func TestParse(t *testing.T) {
	srt := `1
00:01:20,831 --> 00:01:22,833
Como se sente?

2
00:01:23,000 --> 00:01:24,377
<font color="#ffff00">Vivo.</font>

3
00:01:25,168 --> 00:01:26,511
Segunda linha
continuação
`
	cues, err := Parse(srt)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(cues) != 3 {
		t.Fatalf("got %d cues, want 3", len(cues))
	}
	if cues[0].Start != 80831 || cues[0].End != 82833 {
		t.Errorf("cue 1 = %d-%d, want 80831-82833", cues[0].Start, cues[0].End)
	}
	if cues[0].Text != "Como se sente?" {
		t.Errorf("cue 1 text = %q", cues[0].Text)
	}
	// A cue with two lines keeps both.
	if !strings.Contains(cues[2].Text, "continuação") {
		t.Errorf("cue 3 text = %q, want the second line", cues[2].Text)
	}
}

// TestParseTolerant checks a malformed cue does not lose the rest.
func TestParseTolerant(t *testing.T) {
	srt := `1
not a timing line
orphan text

2
00:00:05,000 --> 00:00:07,000
Good cue
`
	cues, err := Parse(srt)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(cues) != 1 {
		t.Fatalf("got %d cues, want 1", len(cues))
	}
	if cues[0].Text != "Good cue" {
		t.Errorf("cue text = %q", cues[0].Text)
	}
}

// TestToWebVTT checks the WebVTT conversion.
func TestToWebVTT(t *testing.T) {
	srt := "1\n00:01:20,831 --> 00:01:22,833\nHello\n"
	vtt, err := ToWebVTT(srt)
	if err != nil {
		t.Fatalf("ToWebVTT: %v", err)
	}
	if !strings.HasPrefix(vtt, "WEBVTT\n") {
		t.Errorf("WebVTT must start with the WEBVTT header:\n%s", vtt)
	}
	// WebVTT uses a dot, not a comma.
	if !strings.Contains(vtt, "00:01:20.831 --> 00:01:22.833") {
		t.Errorf("WebVTT has the wrong timestamp format:\n%s", vtt)
	}
}

// TestFormatTimestamp checks the SubRip time format.
func TestFormatTimestamp(t *testing.T) {
	tests := map[int64]string{
		0:       "00:00:00,000",
		1:       "00:00:00,001",
		80831:   "00:01:20,831",
		3661234: "01:01:01,234",
	}
	for ms, want := range tests {
		if got := FormatTimestamp(ms); got != want {
			t.Errorf("FormatTimestamp(%d) = %q, want %q", ms, got, want)
		}
	}
}

// isUTF8 reports whether the string is valid UTF-8.
func isUTF8(s string) bool {
	for _, r := range s {
		if r == 0xFFFD {
			return false
		}
	}
	return true
}
