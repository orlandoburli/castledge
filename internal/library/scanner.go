package library

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

// VideoExtensions are the file extensions treated as media.
var VideoExtensions = map[string]bool{
	".mp4": true, ".m4v": true, ".mkv": true, ".avi": true, ".mov": true,
	".webm": true, ".wmv": true, ".flv": true, ".ts": true, ".m2ts": true,
	".mts": true, ".mpg": true, ".mpeg": true, ".vob": true, ".3gp": true,
	".ogv": true, ".asf": true, ".divx": true, ".rm": true, ".rmvb": true,
}

// SubtitleExtensions are the file extensions treated as subtitles.
//
// The ones with a hyphen are matched case-insensitively; "srt" and "SRT" are
// the same extension and must not both be listed.
var SubtitleExtensions = map[string]bool{
	".srt": true, ".vtt": true, ".ass": true, ".ssa": true,
	".sub": true, ".idx": true, ".sup": true, ".ttml": true,
	".smi": true, ".txt": true, ".pjs": true,
}

// ScanOptions configures a scan.
type ScanOptions struct {
	// Roots are the directories to scan.
	Roots []string

	// Exclude holds glob patterns, matched against the path relative to
	// its root, that are skipped.
	Exclude []string

	// Probe, when set, is called for each media file to fill in the
	// technical details. It may be nil, in which case the file is
	// indexed without them.
	Probe func(ctx context.Context, path string) (*MediaInfo, error)

	// Workers is the number of files probed at once.
	Workers int

	// Log receives progress messages.
	Log func(format string, args ...any)
}

// MediaInfo is what a probe reports about a file.
type MediaInfo struct {
	// DurationSeconds is the media duration.
	DurationSeconds float64

	// Width and Height are the video dimensions.
	Width  int
	Height int

	// VideoCodec and AudioCodec are the codec names.
	VideoCodec string
	AudioCodec string

	// AudioChannels is the channel count.
	AudioChannels int

	// SubtitleTracks are the embedded subtitle tracks.
	SubtitleTracks []SubtitleTrack
}

// SubtitleTrack is an embedded subtitle stream.
type SubtitleTrack struct {
	// Index is the stream index within the container.
	Index int

	// Language is the BCP-47 language tag.
	Language string

	// Title is the track's title.
	Title string

	// Codec is the track's codec, such as "subrip" or "hdmv_pgs_subtitle".
	Codec string
}

// ScannedFile is one media file found by a scan.
type ScannedFile struct {
	// Path is the absolute path.
	Path string

	// RelativePath is the path relative to its root.
	RelativePath string

	// Root is the root the file was found under.
	Root string

	// Size is the file size in bytes.
	Size int64

	// ModTime is the last modification time.
	ModTime time.Time

	// Name is the parsed filename.
	Name Name

	// Info is what the probe found, when one was run.
	Info MediaInfo
}

// ScanResult is what a scan produced.
type ScanResult struct {
	// Files are the media files found.
	Files []ScannedFile

	// Skipped counts the files that were excluded.
	Skipped int

	// Errors are the probe failures, keyed by path.
	Errors map[string]error

	// Duration is how long the scan took.
	Duration time.Duration
}

// Scan walks the roots and returns the media files it found.
//
// It never fails because of a single unreadable directory or file: a
// problem is recorded and the scan continues. A scan that stops at the
// first permission error would be useless against a real library.
func Scan(ctx context.Context, opts ScanOptions) (*ScanResult, error) {
	start := time.Now()
	result := &ScanResult{Errors: map[string]error{}}

	if opts.Workers <= 0 {
		opts.Workers = runtime.NumCPU()
	}
	if opts.Workers > 16 {
		opts.Workers = 16
	}
	logf := opts.Log
	if logf == nil {
		logf = func(string, ...any) {}
	}

	for _, root := range opts.Roots {
		root = expandPath(root)
		st, err := os.Stat(root)
		if err != nil {
			return nil, fmt.Errorf("media root %s: %w", root, err)
		}
		if !st.IsDir() {
			return nil, fmt.Errorf("media root %s is not a directory", root)
		}

		err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				// An unreadable directory is skipped rather than
				// failing the whole scan.
				if d != nil && d.IsDir() {
					return filepath.SkipDir
				}
				logf("skipping %s: %v", path, err)
				return nil
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			default:
			}

			if d.IsDir() {
				if isExcluded(path, root, opts.Exclude) {
					result.Skipped++
					return filepath.SkipDir
				}
				return nil
			}

			ext := strings.ToLower(filepath.Ext(path))
			if !VideoExtensions[ext] {
				return nil
			}
			if isExcluded(path, root, opts.Exclude) {
				result.Skipped++
				return nil
			}

			info, err := d.Info()
			if err != nil {
				logf("cannot stat %s: %v", path, err)
				return nil
			}

			base := filepath.Base(path)
			stem := strings.TrimSuffix(base, ext)
			rel, relErr := filepath.Rel(root, path)
			if relErr != nil {
				rel = path
			}

			result.Files = append(result.Files, ScannedFile{
				Path:         path,
				RelativePath: rel,
				Root:         root,
				Size:         info.Size(),
				ModTime:      info.ModTime(),
				Name:         ParseName(stem),
			})
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("scan %s: %w", root, err)
		}
	}

	// Probe in parallel. The probe is the slow part, and it is
	// independent per file.
	if opts.Probe != nil && len(result.Files) > 0 {
		probeAll(ctx, opts, result)
	}

	result.Duration = time.Since(start)
	return result, nil
}

// probeAll probes the files with a bounded worker pool.
func probeAll(ctx context.Context, opts ScanOptions, result *ScanResult) {
	type job struct {
		index int
		file  ScannedFile
	}

	jobs := make(chan job)
	var wg sync.WaitGroup
	var mu sync.Mutex

	for i := 0; i < opts.Workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range jobs {
				info, err := opts.Probe(ctx, j.file.Path)
				mu.Lock()
				if err != nil {
					result.Errors[j.file.Path] = err
				} else if info != nil {
					result.Files[j.index].Info = *info
				}
				mu.Unlock()
			}
		}()
	}

	for i := range result.Files {
		select {
		case <-ctx.Done():
			close(jobs)
			wg.Wait()
			return
		case jobs <- job{index: i, file: result.Files[i]}:
		}
	}
	close(jobs)
	wg.Wait()
}

// isExcluded reports whether a path matches an exclude pattern.
//
// The patterns are matched against the path relative to its root, with the
// separators as they are on the platform.
func isExcluded(path, root string, patterns []string) bool {
	if len(patterns) == 0 {
		return false
	}
	rel, err := filepath.Rel(root, path)
	if err != nil {
		rel = path
	}
	// Both forms are tried: the relative path with the platform
	// separator, and with a forward slash, so a pattern written with
	// forward slashes works on Windows too.
	relSlash := filepath.ToSlash(rel)

	name := filepath.Base(path)
	for _, pattern := range patterns {
		if pattern == "" {
			continue
		}
		if ok, _ := filepath.Match(pattern, rel); ok {
			return true
		}
		if ok, _ := filepath.Match(pattern, relSlash); ok {
			return true
		}
		// A pattern that matches a directory name excludes
		// everything under it.
		for _, part := range strings.Split(relSlash, "/") {
			if ok, _ := filepath.Match(pattern, part); ok {
				return true
			}
		}
		if ok, _ := filepath.Match(pattern, name); ok {
			return true
		}
	}
	return false
}

// expandPath resolves a leading ~ and makes the path absolute.
func expandPath(path string) string {
	if strings.HasPrefix(path, "~") {
		if home, err := os.UserHomeDir(); err == nil {
			path = filepath.Join(home, strings.TrimPrefix(path, "~"))
		}
	}
	if abs, err := filepath.Abs(path); err == nil {
		return abs
	}
	return path
}

// Group classifies the scanned files into movies and series.
//
// A directory that holds episode files, or season folders, is a series.
// Everything else is a movie.
type Group struct {
	// Kind is "movie" or "series".
	Kind string

	// Path is the directory the group came from, or the file for a
	// loose movie.
	Path string

	// Title is the group's title.
	Title string

	// Year is the release year, when it is known.
	Year int

	// Files are the media files in the group.
	Files []ScannedFile

	// Seasons maps a season number to its episodes.
	Seasons map[int][]ScannedFile
}

// GroupFiles organises the scanned files into movies and series.
func GroupFiles(files []ScannedFile) []Group {
	// A series is a directory that contains episodes, directly or in
	// season folders.
	episodeDirs := map[string]bool{}
	for _, f := range files {
		if f.Name.Kind != KindEpisode {
			continue
		}
		dir := filepath.Dir(f.Path)
		episodeDirs[dir] = true
		// A season folder is one level below the series.
		if SeasonFromFolder(filepath.Base(dir)) >= 0 {
			episodeDirs[filepath.Dir(dir)] = true
		}
	}

	// Collect the files per directory.
	byDir := map[string][]ScannedFile{}
	for _, f := range files {
		dir := filepath.Dir(f.Path)
		byDir[dir] = append(byDir[dir], f)
	}

	var groups []Group

	// The series are the directories that hold episodes. A season
	// folder holds episodes too, but it belongs to the series above
	// it, so the season folder is not a series in its own right.
	seriesDirs := map[string]bool{}
	for dir := range episodeDirs {
		if isSeasonFolder(dir) && episodeDirs[filepath.Dir(dir)] {
			// The parent is the series.
			continue
		}
		seriesDirs[dir] = true
	}

	// Build the series groups.
	for dir := range seriesDirs {
		g := Group{
			Kind:    "series",
			Path:    dir,
			Seasons: map[int][]ScannedFile{},
		}
		g.Title = filepath.Base(dir)

		// The files are in this directory and in its season
		// subdirectories.
		for _, f := range files {
			fdir := filepath.Dir(f.Path)
			if fdir != dir && filepath.Dir(fdir) != dir {
				continue
			}
			season := 1
			if fdir != dir {
				season = SeasonFromFolder(filepath.Base(fdir))
				if season < 0 {
					season = 1
				}
			}
			g.Seasons[season] = append(g.Seasons[season], f)
			g.Files = append(g.Files, f)
			if g.Year == 0 {
				g.Year = f.Name.Year
			}
		}
		sortFiles(g.Files)
		for s := range g.Seasons {
			sortFiles(g.Seasons[s])
		}
		groups = append(groups, g)
	}

	// The movies: files in a directory that is not part of a series.
	for dir, dirFiles := range byDir {
		if episodeDirs[dir] {
			continue
		}
		if episodeDirs[filepath.Dir(dir)] {
			continue
		}
		// A loose file in a series directory is an episode that
		// was not recognised, so it is left out of the movie
		// list.
		if seriesDirs[dir] {
			continue
		}

		// Group the alternate versions of one film: the files that
		// share a title.
		byTitle := map[string][]ScannedFile{}
		var order []string
		for _, f := range dirFiles {
			key := f.Name.Title
			if key == "" {
				key = strings.TrimSuffix(filepath.Base(f.Path), filepath.Ext(f.Path))
			}
			if _, seen := byTitle[key]; !seen {
				order = append(order, key)
			}
			byTitle[key] = append(byTitle[key], f)
		}
		sort.Strings(order)

		for _, title := range order {
			versions := byTitle[title]
			sortFiles(versions)
			g := Group{
				Kind:  "movie",
				Path:  dir,
				Title: title,
				Files: versions,
				Year:  versions[0].Name.Year,
			}
			groups = append(groups, g)
		}
	}

	sort.Slice(groups, func(i, j int) bool {
		if groups[i].Kind != groups[j].Kind {
			return groups[i].Kind < groups[j].Kind
		}
		return strings.ToLower(groups[i].Title) < strings.ToLower(groups[j].Title)
	})
	return groups
}

// isSeasonFolder reports whether a directory is a season folder.
func isSeasonFolder(dir string) bool {
	return SeasonFromFolder(filepath.Base(dir)) >= 0
}

// sortFiles orders files by season, then episode.
func sortFiles(files []ScannedFile) {
	sort.Slice(files, func(i, j int) bool {
		if files[i].Name.Season != files[j].Name.Season {
			return files[i].Name.Season < files[j].Name.Season
		}
		if files[i].Name.Episode != files[j].Name.Episode {
			return files[i].Name.Episode < files[j].Name.Episode
		}
		return files[i].Path < files[j].Path
	})
}
