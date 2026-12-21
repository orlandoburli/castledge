// Command scanname reports how the library parser reads the filenames in a
// directory.
//
// It is a diagnostic tool for the library layer: it walks a directory,
// parses each filename the way the indexer does, and prints the result. It
// does not touch the database and does not fetch any metadata, so it can be
// run against a large library to see how the naming rules behave before
// committing to them.
//
// Usage:
//
//	scanname <directory> [flags]
//
// Flags:
//
//	-json       print the results as JSON
//	-limit N    stop after N files (default 0, meaning no limit)
//	verbose     also print the release tags that were detected
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/orlandoburli/castledge/internal/library"
)

// videoExtensions are the extensions treated as media.
var videoExtensions = map[string]bool{
	".mp4": true, ".m4v": true, ".mkv": true, ".avi": true, ".mov": true,
	".webm": true, ".wmv": true, ".flv": true, ".ts": true, ".m2ts": true,
	".mts": true, ".mpg": true, ".mpeg": true, ".vob": true, ".3gp": true,
	".ogv": true, ".asf": true,
}

// result is one parsed filename.
type result struct {
	Path      string   `json:"path"`
	Kind      string   `json:"kind"`
	Title     string   `json:"title"`
	SortTitle string   `json:"sortTitle"`
	Year      int      `json:"year,omitempty"`
	Season    int      `json:"season,omitempty"`
	Episode   int      `json:"episode,omitempty"`
	Group     string   `json:"releaseGroup,omitempty"`
	Quality   []string `json:"quality,omitempty"`
	Audio     []string `json:"audio,omitempty"`
	Edition   string   `json:"edition,omitempty"`
}

func main() {
	var (
		asJSON  = flag.Bool("json", false, "print the results as JSON")
		limit   = flag.Int("limit", 0, "stop after N files (0 means no limit)")
		verbose = flag.Bool("verbose", false, "also print the detected release tags")
	)
	flag.Parse()

	if flag.NArg() < 1 {
		fmt.Fprintln(os.Stderr, "usage: scanname <directory> [flags]")
		os.Exit(2)
	}
	root := flag.Arg(0)

	files, err := collect(root, *limit)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}

	results := make([]result, 0, len(files))
	for _, path := range files {
		base := filepath.Base(path)
		ext := filepath.Ext(base)
		stem := strings.TrimSuffix(base, ext)

		n := library.ParseName(stem)
		r := result{
			Path:      path,
			Kind:      string(n.Kind),
			Title:     n.Title,
			SortTitle: n.SortTitle,
			Year:      n.Year,
			Season:    n.Season,
			Episode:   n.Episode,
			Group:     n.ReleaseGroup,
			Quality:   n.Quality,
			Audio:     n.Audio,
			Edition:   n.Edition,
		}
		results = append(results, r)
	}

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(results); err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			os.Exit(1)
		}
		return
	}

	// A summary by kind, then the detail.
	var movies, episodes, unknown int
	for _, r := range results {
		switch r.Kind {
		case "movie":
			movies++
		case "episode":
			episodes++
		default:
			unknown++
		}
	}

	fmt.Printf("Scanned %d video files in %s\n\n", len(results), root)
	fmt.Printf("  movies:   %d\n", movies)
	fmt.Printf("  episodes: %d\n", episodes)
	if unknown > 0 {
		fmt.Printf("  unknown:  %d\n", unknown)
	}
	fmt.Println()

	// Group by title so a series with many episodes is not a wall of
	// near-identical lines.
	byTitle := map[string][]result{}
	order := []string{}
	for _, r := range results {
		key := r.Title
		if r.Kind == "episode" {
			key = fmt.Sprintf("%s (S%02d)", r.Title, r.Season)
		}
		if _, seen := byTitle[key]; !seen {
			order = append(order, key)
		}
		byTitle[key] = append(byTitle[key], r)
	}
	sort.Strings(order)

	for _, key := range order {
		group := byTitle[key]
		first := group[0]
		fmt.Printf("%s\n", key)
		fmt.Printf("    kind: %s", first.Kind)
		if first.Year > 0 {
			fmt.Printf("   year: %d", first.Year)
		}
		if first.Kind == "episode" {
			fmt.Printf(" season: %d", first.Season)
		}
		if first.Group != "" {
			fmt.Printf("   group: %s", first.Group)
		}
		fmt.Println()
		if *verbose {
			if len(first.Quality) > 0 {
				fmt.Printf("    quality: %s\n", strings.Join(first.Quality, ", "))
			}
			if len(first.Audio) > 0 {
				fmt.Printf("    audio:   %s\n", strings.Join(first.Audio, ", "))
			}
			if first.Edition != "" {
				fmt.Printf("    edition: %s\n", first.Edition)
			}
		}
		if len(group) == 1 {
			fmt.Printf("    file:    %s\n", filepath.Base(first.Path))
		} else {
			fmt.Printf("    files:   %d\n", len(group))
			for _, r := range group {
				fmt.Printf("             %s\n", filepath.Base(r.Path))
			}
		}
		fmt.Println()
	}
}

// collect walks the directory and returns the video files it finds.
func collect(root string, limit int) ([]string, error) {
	var out []string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			// A directory that cannot be read is skipped rather than
			// failing the whole scan.
			if d != nil && d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if !videoExtensions[strings.ToLower(filepath.Ext(path))] {
			return nil
		}
		out = append(out, path)
		if limit > 0 && len(out) >= limit {
			return filepath.SkipAll
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(out)
	return out, nil
}
