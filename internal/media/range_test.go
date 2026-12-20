package media

import "testing"

// TestParseRange covers the RFC 7233 range syntax.
//
// The seek bar depends on this completely: a wrong range means the TV either
// cannot seek or shows the wrong content.
func TestParseRange(t *testing.T) {
	const size = 1000

	tests := []struct {
		name    string
		header  string
		wantNil bool // no range: serve the whole entity
		wantErr bool
		start   int64
		end     int64
		length  int64
	}{
		{name: "no header", header: "", wantNil: true},
		{name: "not bytes", header: "items=0-10", wantNil: true},
		{name: "empty spec", header: "bytes=", wantNil: true},

		{name: "closed range", header: "bytes=0-99", start: 0, end: 99, length: 100},
		{name: "middle range", header: "bytes=100-199", start: 100, end: 199, length: 100},
		{name: "open ended", header: "bytes=500-", start: 500, end: 999, length: 500},
		{name: "whole entity", header: "bytes=0-", start: 0, end: 999, length: 1000},
		{name: "single byte", header: "bytes=0-0", start: 0, end: 0, length: 1},
		{name: "suffix range", header: "bytes=-100", start: 900, end: 999, length: 100},
		{name: "suffix longer than file", header: "bytes=-5000", start: 0, end: 999, length: 1000},

		// An end past the file is clamped, not an error.
		{name: "end past eof is clamped", header: "bytes=900-5000", start: 900, end: 999, length: 100},

		// Unsatisfiable ranges are errors, not silent clamps.
		{name: "start past eof", header: "bytes=2000-3000", wantErr: true},
		{name: "start equal to size", header: "bytes=1000-", wantErr: true},
		{name: "end before start", header: "bytes=500-100", wantErr: true},
		{name: "negative start", header: "bytes=-0-100", wantErr: true},
		{name: "zero suffix", header: "bytes=-0", wantErr: true},

		// Only the first range of a multi-range request is served.
		{name: "multi range takes first", header: "bytes=0-99,200-299", start: 0, end: 99, length: 100},

		// Whitespace is tolerated.
		{name: "spaces around", header: "bytes= 100 - 199 ", start: 100, end: 199, length: 100},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseRange(tc.header, size)

			if tc.wantErr {
				if err == nil {
					t.Fatalf("ParseRange(%q) = %+v, want an error", tc.header, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseRange(%q) returned error: %v", tc.header, err)
			}
			if tc.wantNil {
				if got != nil {
					t.Fatalf("ParseRange(%q) = %+v, want nil (serve whole entity)", tc.header, got)
				}
				return
			}
			if got == nil {
				t.Fatalf("ParseRange(%q) = nil, want a range", tc.header)
			}
			if got.Start != tc.start || got.End != tc.end {
				t.Errorf("ParseRange(%q) = %d-%d, want %d-%d", tc.header, got.Start, got.End, tc.start, tc.end)
			}
			if got.Length() != tc.length {
				t.Errorf("ParseRange(%q).Length() = %d, want %d", tc.header, got.Length(), tc.length)
			}
		})
	}
}

// TestParseRangeEmptyFile covers a zero-length asset.
func TestParseRangeEmptyFile(t *testing.T) {
	if _, err := ParseRange("bytes=0-", 0); err == nil {
		t.Error("ParseRange on an empty file should be unsatisfiable")
	}
}

// TestContentTypeFor checks the MIME types renderers expect.
func TestContentTypeFor(t *testing.T) {
	tests := map[string]string{
		"movie.mkv":         "video/x-matroska",
		"movie.mp4":         "video/mp4",
		"movie.MKV":         "video/x-matroska",
		"movie.ts":          "video/vnd.dlna.mpeg-tts",
		"movie.m2ts":        "video/vnd.dlna.mpeg-tts",
		"subtitles.srt":     "text/srt",
		"subtitles.vtt":     "text/vtt; charset=utf-8",
		"poster.jpg":        "image/jpeg",
		"unknown.xyz":       "application/octet-stream",
		"/a/path/movie.mp4": "video/mp4",
	}
	for path, want := range tests {
		if got := ContentTypeFor(path); got != want {
			t.Errorf("ContentTypeFor(%q) = %q, want %q", path, got, want)
		}
	}
}
