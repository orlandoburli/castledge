package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/orlandoburli/castledge/internal/library"
)

// runScan walks the media roots and writes the index.
//
// Usage:
//
//	castledge scan <directory> [flags]
//	castledge scan --config config.yaml
//
// Flags:
//
//	-json        print the result as JSON
//	-no-probe    skip ffprobe, which is the slow part of a scan
//	verbose      print every file
type scanOptions struct {
	roots   []string
	asJSON  bool
	noProbe bool
	verbose bool
	timeout time.Duration
}

// runScan is the CLI entry point for a scan.
func runScan(ctx context.Context, args []string) error {
	fs := parseFlags(args, map[string]bool{"json": true, "no-probe": true, "verbose": true})

	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	applyFlags(&cfg, fs)

	roots := cfg.Media.Roots
	if len(args) > 0 && !strings.HasPrefix(args[0], "--") {
		roots = []string{args[0]}
		// Any further positional arguments are more roots.
		for _, extra := range args[1:] {
			if !strings.HasPrefix(extra, "--") {
				roots = append(roots, extra)
			}
		}
	}
	if len(roots) == 0 {
		return fmt.Errorf("no media roots configured; pass a directory or set media.roots")
	}

	opts := library.ScanOptions{
		Roots:   roots,
		Exclude: cfg.Media.Exclude,
	}

	// The prober, unless it is turned off.
	var prober *library.Prober
	if !fs.bool("no-probe") {
		prober = library.NewProber()
		if !prober.Available() {
			fmt.Fprintln(os.Stderr, "warning: ffprobe was not found; the scan will not record the codecs. Install ffmpeg for the full index.")
			prober = nil
		} else {
			opts.Probe = prober.Probe
		}
	}

	opts.Log = func(format string, args ...any) {
		if fs.bool("verbose") {
			fmt.Fprintf(os.Stderr, format+"\n", args...)
		}
	}

	result, err := library.Scan(ctx, opts)
	if err != nil {
		return err
	}

	if fs.bool("json") {
		return printJSON(scanSummary(result, len(result.Files)))
	}

	fmt.Printf("Scanned %d video files in %s\n", len(result.Files), strings.Join(roots, ", "))
	fmt.Printf("  time:     %s\n", result.Duration.Round(time.Millisecond))
	if result.Skipped > 0 {
		fmt.Printf("  skipped:  %d\n", result.Skipped)
	}
	if len(result.Errors) > 0 {
		fmt.Printf("  errors:   %d\n", len(result.Errors))
	}
	fmt.Println()

	groups := library.GroupFiles(result.Files)
	var movies, series int
	for _, g := range groups {
		switch g.Kind {
		case "movie":
			movies++
		case "series":
			series++
		}
	}
	fmt.Printf("  movies:   %d\n", movies)
	fmt.Printf("  series:   %d\n\n", series)

	for _, g := range groups {
		if g.Kind == "series" {
			fmt.Printf("%s\n", g.Title)
			seasons := make([]int, 0, len(g.Seasons))
			for s := range g.Seasons {
				seasons = append(seasons, s)
			}
			sort.Ints(seasons)
			for _, s := range seasons {
				eps := g.Seasons[s]
				fmt.Printf("    season %d: %d episodes\n", s, len(eps))
				if fs.bool("verbose") {
					for _, e := range eps {
						fmt.Printf("        %s\n", filepath.Base(e.Path))
					}
				}
			}
			fmt.Println()
			continue
		}

		fmt.Printf("%s\n", g.Title)
		fmt.Printf("    year: %d", g.Year)
		if len(g.Files) > 1 {
			fmt.Printf("   versions: %d", len(g.Files))
		}
		fmt.Println()
		if fs.bool("verbose") {
			for _, f := range g.Files {
				fmt.Printf("        %s\n", filepath.Base(f.Path))
			}
		}
		fmt.Println()
	}

	return nil
}

// scanSummary is the JSON shape of a scan result.
func scanSummary(result *library.ScanResult, count int) map[string]any {
	groups := library.GroupFiles(result.Files)

	var movies, series []map[string]any
	for _, g := range groups {
		entry := map[string]any{
			"kind":  g.Kind,
			"title": g.Title,
			"year":  g.Year,
			"files": len(g.Files),
		}
		if g.Kind == "series" {
			seasons := map[string]int{}
			for s, eps := range g.Seasons {
				seasons[fmt.Sprintf("%d", s)] = len(eps)
			}
			entry["seasons"] = seasons
			series = append(series, entry)
		} else {
			movies = append(movies, entry)
		}
	}

	return map[string]any{
		"files":    count,
		"skipped":  result.Skipped,
		"errors":   len(result.Errors),
		"duration": result.Duration.String(),
		"movies":   movies,
		"series":   series,
	}
}
