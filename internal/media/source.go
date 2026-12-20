// Package media implements the HTTP media server that DLNA and Cast renderers
// fetch from.
//
// The server is deliberately small: a per-session route table, correct HTTP
// Range semantics, and a Source abstraction that lets a local file and an
// ffmpeg pipe look identical to the HTTP layer.
package media

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

// Source is a byte source that the media server can serve.
//
// A Source is opened per request at a given offset. It never buffers the
// whole asset: a 40 GB file and a 40 MB file must cost the same memory.
type Source interface {
	// Open returns a reader positioned at offset, plus the total size of
	// the asset when it is known.
	//
	// size is -1 when the total length is unknown (a live transcode).
	Open(offset int64) (r io.ReadCloser, size int64, err error)

	// ContentType is the MIME type to serve.
	ContentType() string

	// AcceptRanges reports whether byte-range requests are supported.
	// A live transcode returns false.
	AcceptRanges() bool
}

// FileSource serves a local file.
type FileSource struct {
	Path string
	Size int64
	Type string
}

// NewFileSource stats the file and derives its content type.
func NewFileSource(path string) (*FileSource, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("stat %s: %w", path, err)
	}
	if fi.IsDir() {
		return nil, fmt.Errorf("%s is a directory", path)
	}
	return &FileSource{
		Path: path,
		Size: fi.Size(),
		Type: ContentTypeFor(path),
	}, nil
}

// Open opens the file and seeks to offset.
func (s *FileSource) Open(offset int64) (io.ReadCloser, int64, error) {
	f, err := os.Open(s.Path)
	if err != nil {
		return nil, -1, fmt.Errorf("open %s: %w", s.Path, err)
	}
	if offset > 0 {
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			f.Close()
			return nil, -1, fmt.Errorf("seek %s to %d: %w", s.Path, offset, err)
		}
	}
	return f, s.Size, nil
}

func (s *FileSource) ContentType() string { return s.Type }

func (s *FileSource) AcceptRanges() bool { return true }

// ErrNotFound is returned when a resource is not registered in the session.
var ErrNotFound = errors.New("resource not found")

// Resource is a registered, addressable source.
type Resource struct {
	// ID is the opaque identifier used in the URL. It must not leak
	// anything about the underlying path.
	ID string

	// Source is the byte source.
	Source Source

	// ExtraHeaders are added to every response for this resource, such as
	// the DLNA contentFeatures header.
	ExtraHeaders map[string]string
}

// Range describes a byte range requested by a client.
type Range struct {
	// Start and End are inclusive byte offsets.
	Start int64
	End   int64

	// HasEnd is false for an open-ended range like "bytes=100-".
	HasEnd bool
}

// Length is the number of bytes in the range.
func (r Range) Length() int64 {
	if !r.HasEnd {
		return -1
	}
	return r.End - r.Start + 1
}

// ParseRange parses an HTTP Range header against a known total size.
//
// It returns (nil, nil) when the header is absent or not a byte range, which
// means "serve the whole thing". It returns ErrRangeNotSatisfiable when the
// range cannot be satisfied.
//
// The syntax handled is RFC 7233 section 2.1: "bytes=start-end",
// "bytes=start-", and "bytes=-suffix".
func ParseRange(header string, size int64) (*Range, error) {
	if header == "" {
		return nil, nil
	}
	const prefix = "bytes="
	if !strings.HasPrefix(header, prefix) {
		// A unit other than bytes. We do not support it, so serve the
		// whole entity rather than failing.
		return nil, nil
	}
	spec := strings.TrimSpace(strings.TrimPrefix(header, prefix))
	if spec == "" {
		return nil, nil
	}
	// Only the first range of a multi-range request is served. TVs do not
	// ask for multiple ranges, and multipart/byteranges is not worth the
	// complexity.
	if comma := strings.IndexByte(spec, ','); comma >= 0 {
		spec = strings.TrimSpace(spec[:comma])
	}

	dash := strings.IndexByte(spec, '-')
	if dash < 0 {
		return nil, nil
	}
	startText := strings.TrimSpace(spec[:dash])
	endText := strings.TrimSpace(spec[dash+1:])

	// Suffix form: "bytes=-500" means the last 500 bytes.
	if startText == "" {
		if endText == "" {
			return nil, nil
		}
		n, err := strconv.ParseInt(endText, 10, 64)
		if err != nil || n <= 0 {
			return nil, ErrRangeNotSatisfiable
		}
		if n > size {
			n = size
		}
		return &Range{Start: size - n, End: size - 1, HasEnd: true}, nil
	}

	start, err := strconv.ParseInt(startText, 10, 64)
	if err != nil || start < 0 {
		return nil, ErrRangeNotSatisfiable
	}
	// An open-ended range "bytes=100-" runs to the end of the entity.
	if endText == "" {
		if start >= size {
			return nil, ErrRangeNotSatisfiable
		}
		return &Range{Start: start, End: size - 1, HasEnd: true}, nil
	}

	end, err := strconv.ParseInt(endText, 10, 64)
	if err != nil || end < start {
		return nil, ErrRangeNotSatisfiable
	}
	if end >= size {
		end = size - 1
	}
	if start >= size {
		return nil, ErrRangeNotSatisfiable
	}
	return &Range{Start: start, End: end, HasEnd: true}, nil
}

// ErrRangeNotSatisfiable signals a 416 response.
var ErrRangeNotSatisfiable = errors.New("range not satisfiable")
