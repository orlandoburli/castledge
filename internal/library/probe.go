package library

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"time"
)

// Prober reads the technical details of a media file with ffprobe.
type Prober struct {
	// FFprobePath is the ffprobe binary. When empty, "ffprobe" is
	// looked up on PATH.
	FFprobePath string

	// Timeout bounds a single probe.
	Timeout time.Duration

	mu    sync.Mutex
	cache map[string]*MediaInfo
}

// NewProber returns a prober.
func NewProber() *Prober {
	return &Prober{
		Timeout: 30 * time.Second,
		cache:   map[string]*MediaInfo{},
	}
}

// probeOutput mirrors the parts of ffprobe's JSON output that matter.
type probeOutput struct {
	Streams []struct {
		Index     int    `json:"index"`
		CodecType string `json:"codec_type"`
		CodecName string `json:"codec_name"`
		Width     int    `json:"width"`
		Height    int    `json:"height"`
		Channels  int    `json:"channels"`
		Tags      struct {
			Language string `json:"language"`
			Title    string `json:"title"`
		} `json:"tags"`
	} `json:"streams"`
	Format struct {
		Duration string `json:"duration"`
	} `json:"format"`
}

// Probe returns the technical details of a media file.
//
// The result is cached by path, size and modification time, so a rescan of an
// unchanged file does not run ffprobe again.
func (p *Prober) Probe(ctx context.Context, path string) (*MediaInfo, error) {
	bin := p.FFprobePath
	if bin == "" {
		bin = "ffprobe"
	}

	// A cheap stat decides whether the cache is still good.
	stamp := p.stamp(path)

	p.mu.Lock()
	if info, ok := p.cache[stamp]; ok {
		p.mu.Unlock()
		return info, nil
	}
	p.mu.Unlock()

	ctx, cancel := context.WithTimeout(ctx, p.Timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, bin,
		"-v", "quiet",
		"-print_format", "json",
		"-show_format",
		"-show_streams",
		path,
	)
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("ffprobe %s: %w", path, err)
	}

	var parsed probeOutput
	if err := json.Unmarshal(out, &parsed); err != nil {
		return nil, fmt.Errorf("parse ffprobe output for %s: %w", path, err)
	}

	info := &MediaInfo{}
	if d, err := strconv.ParseFloat(parsed.Format.Duration, 64); err == nil {
		info.DurationSeconds = d
	}
	for _, s := range parsed.Streams {
		switch s.CodecType {
		case "video":
			if info.VideoCodec == "" {
				info.VideoCodec = s.CodecName
				info.Width = s.Width
				info.Height = s.Height
			}
		case "audio":
			if info.AudioCodec == "" {
				info.AudioCodec = s.CodecName
				info.AudioChannels = s.Channels
			}
		case "subtitle":
			info.SubtitleTracks = append(info.SubtitleTracks, SubtitleTrack{
				Index:    s.Index,
				Language: s.Tags.Language,
				Title:    s.Tags.Title,
				Codec:    s.CodecName,
			})
		}
	}

	p.mu.Lock()
	p.cache[stamp] = info
	p.mu.Unlock()
	return info, nil
}

// stamp returns a cache key for a path, based on its size and modification
// time.
func (p *Prober) stamp(path string) string {
	st, err := os.Stat(path)
	if err != nil {
		return path
	}
	return fmt.Sprintf("%s:%d:%d", path, st.Size(), st.ModTime().UnixNano())
}

// Available reports whether ffprobe can be run.
func (p *Prober) Available() bool {
	bin := p.FFprobePath
	if bin == "" {
		bin = "ffprobe"
	}
	_, err := exec.LookPath(bin)
	return err == nil
}
