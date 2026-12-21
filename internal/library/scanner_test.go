package library

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// writeFile creates an empty file with the given name.
func writeFile(t *testing.T, dir, name string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
	return path
}

// buildLibrary creates a directory tree that looks like a real library.
func buildLibrary(t *testing.T) string {
	t.Helper()
	root := t.TempDir()

	// Movies, in a flat directory.
	movies := filepath.Join(root, "Filmes")
	writeFile(t, movies, "Alien.Covenant.2017.1080p.BluRay.C3.6CH.MkvCage.mkv")
	writeFile(t, movies, "Alien.Covenant.2017.1080p.BluRay.C3.6CH.MkvCage.srt")
	writeFile(t, movies, "IT.2017.1080p.HC.HDRip.x264.avi")
	writeFile(t, movies, "Avengers Endgame (2019) [2160p] [4K] [BluRay] [5.1] [YTS.MX].mkv")
	writeFile(t, movies, "Sausage.Party.2016.1080p.BluRay.6CH.ShAaNiG.mkv")

	// Alternate versions of one film.
	writeFile(t, movies, "Atomic.Blonde.2017.1080p.WEB-DL.DD5.1.H264-FGT.mkv")
	writeFile(t, movies, "Atomic.Blonde.2017.1080p.BluRay.x264-AMIABLE.mkv")

	// A series, in season folders.
	series := filepath.Join(root, "Series", "Breaking Bad")
	writeFile(t, series, "Season 01/Breaking.Bad.S01E01.1080p.x264.mkv")
	writeFile(t, series, "Season 01/Breaking.Bad.S01E02.1080p.x264.mkv")
	writeFile(t, series, "Season 02/Breaking.Bad.S02E01.1080p.x264.mkv")
	writeFile(t, series, "Season 02/Breaking.Bad.S02E02.1080p.x264.mkv")
	writeFile(t, series, "Specials/Breaking.Bad.S00E01.720p.mkv")

	// A series with the episodes in the root.
	flat := filepath.Join(root, "Series", "The Wire")
	writeFile(t, flat, "The.Wire.S01E01.1080p.mkv")
	writeFile(t, flat, "The.Wire.S01E02.1080p.mkv")

	return root
}

// TestScanFindsMedia checks the scan finds the video files and ignores the
// rest.
func TestScanFindsMedia(t *testing.T) {
	root := buildLibrary(t)

	result, err := Scan(context.Background(), ScanOptions{
		Roots: []string{root},
	})
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}

	// 4 movies + 2 alternate versions + 5 Breaking Bad episodes
	// + 2 The Wire episodes = 13 video files. The .srt is not one.
	if len(result.Files) != 13 {
		t.Errorf("found %d files, want 13", len(result.Files))
	}
	for _, f := range result.Files {
		if filepath.Ext(f.Path) == ".srt" {
			t.Errorf("the subtitle file was treated as media: %s", f.Path)
		}
	}
}

// TestScanHonoursExcludes checks the exclude patterns.
func TestScanHonoursExcludes(t *testing.T) {
	root := buildLibrary(t)

	result, err := Scan(context.Background(), ScanOptions{
		Roots:   []string{root},
		Exclude: []string{"*.srt"},
	})
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	// The .srt was never a video file, so excluding it changes nothing.
	if len(result.Files) != 13 {
		t.Errorf("found %d files, want 13", len(result.Files))
	}

	// Excluding a directory excludes everything under it.
	result, err = Scan(context.Background(), ScanOptions{
		Roots:   []string{root},
		Exclude: []string{"Season 02"},
	})
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if len(result.Files) != 11 {
		t.Errorf("found %d files, want 11 after excluding a season", len(result.Files))
	}
}

// TestGroupFilesSeries checks a directory of episodes becomes a series.
func TestGroupFilesSeries(t *testing.T) {
	root := buildLibrary(t)
	result, err := Scan(context.Background(), ScanOptions{Roots: []string{root}})
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}

	groups := GroupFiles(result.Files)

	var series *Group
	var movies, seriesCount int
	for i := range groups {
		switch groups[i].Kind {
		case "series":
			seriesCount++
			if groups[i].Title == "Breaking Bad" {
				series = &groups[i]
			}
		case "movie":
			movies++
		}
	}

	if seriesCount != 2 {
		t.Errorf("found %d series, want 2 (Breaking Bad and The Wire)", seriesCount)
	}
	if series == nil {
		t.Fatal("Breaking Bad was not recognised as a series")
	}
	if len(series.Seasons) != 3 {
		t.Errorf("Breaking Bad has %d seasons, want 3 (1, 2, specials)", len(series.Seasons))
	}
	if len(series.Seasons[1]) != 2 {
		t.Errorf("season 1 has %d episodes, want 2", len(series.Seasons[1]))
	}
	if len(series.Seasons[0]) != 1 {
		t.Errorf("the specials season has %d episodes, want 1", len(series.Seasons[0]))
	}

	// The Wire has its episodes in the series root, so they are season 1.
	var wire *Group
	for i := range groups {
		if groups[i].Kind == "series" && groups[i].Title == "The Wire" {
			wire = &groups[i]
		}
	}
	if wire == nil {
		t.Fatal("The Wire was not recognised as a series")
	}
	if len(wire.Seasons[1]) != 2 {
		t.Errorf("The Wire season 1 has %d episodes, want 2", len(wire.Seasons[1]))
	}
}

// TestGroupFilesMovies checks the movies are grouped by title.
func TestGroupFilesMovies(t *testing.T) {
	root := buildLibrary(t)
	result, err := Scan(context.Background(), ScanOptions{Roots: []string{root}})
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}

	groups := GroupFiles(result.Files)

	byTitle := map[string]*Group{}
	for i := range groups {
		if groups[i].Kind == "movie" {
			byTitle[groups[i].Title] = &groups[i]
		}
	}

	atomic, ok := byTitle["Atomic Blonde 2017"]
	if !ok {
		t.Fatalf("Atomic Blonde was not found; got %v", titles(byTitle))
	}
	if len(atomic.Files) != 2 {
		t.Errorf("Atomic Blonde has %d versions, want 2", len(atomic.Files))
	}

	if _, ok := byTitle["Alien Covenant 2017"]; !ok {
		t.Errorf("Alien Covenant was not found; got %v", titles(byTitle))
	}
}

// titles returns the group titles, for an error message.
func titles(m map[string]*Group) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

// TestIndexWritesToDatabase checks a scan is written into the index.
func TestIndexWritesToDatabase(t *testing.T) {
	root := buildLibrary(t)

	db, err := Open(filepath.Join(t.TempDir(), "castledge.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	defer db.Close()

	result, err := Scan(context.Background(), ScanOptions{Roots: []string{root}})
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}

	ix := NewIndexer(db)
	out, err := ix.Index(context.Background(), result)
	if err != nil {
		t.Fatalf("Index: %v", err)
	}
	if out.Added == 0 {
		t.Error("nothing was added")
	}

	// The counts.
	var movies, series, seasons, episodes int
	db.SQL().QueryRow(`SELECT COUNT(*) FROM movie`).Scan(&movies)
	db.SQL().QueryRow(`SELECT COUNT(*) FROM series`).Scan(&series)
	db.SQL().QueryRow(`SELECT COUNT(*) FROM season`).Scan(&seasons)
	db.SQL().QueryRow(`SELECT COUNT(*) FROM episode`).Scan(&episodes)

	if movies != 6 {
		t.Errorf("indexed %d movies, want 6", movies)
	}
	if series != 2 {
		t.Errorf("indexed %d series, want 2", series)
	}
	if episodes != 7 {
		t.Errorf("indexed %d episodes, want 7", episodes)
	}
	// Breaking Bad has seasons 1, 2 and specials; The Wire has season 1.
	if seasons != 4 {
		t.Errorf("indexed %d seasons, want 4", seasons)
	}

	// A movie's title.
	var title string
	if err := db.SQL().QueryRow(`SELECT title FROM movie WHERE title LIKE 'Alien%'`).Scan(&title); err != nil {
		t.Fatalf("read the movie: %v", err)
	}
	if title != "Alien Covenant 2017" {
		t.Errorf("title = %q", title)
	}
}

// TestIndexIsIncremental checks a second scan of an unchanged library does
// almost nothing.
func TestIndexIsIncremental(t *testing.T) {
	root := buildLibrary(t)

	db, err := Open(filepath.Join(t.TempDir(), "castledge.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	defer db.Close()

	ix := NewIndexer(db)

	first, err := Scan(context.Background(), ScanOptions{Roots: []string{root}})
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	out, err := ix.Index(context.Background(), first)
	if err != nil {
		t.Fatalf("Index: %v", err)
	}
	if out.Added == 0 {
		t.Error("the first index added nothing")
	}

	second, err := Scan(context.Background(), ScanOptions{Roots: []string{root}})
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	out, err = ix.Index(context.Background(), second)
	if err != nil {
		t.Fatalf("Index: %v", err)
	}
	if out.Added != 0 {
		t.Errorf("the second index added %d items, want 0", out.Added)
	}
	if out.Updated != 0 {
		t.Errorf("the second index updated %d items, want 0", out.Updated)
	}
	if out.Unchanged == 0 {
		t.Error("the second index did not report any unchanged files")
	}
}

// TestIndexDetectsAChangedFile checks a modified file is re-indexed.
func TestIndexDetectsAChangedFile(t *testing.T) {
	root := t.TempDir()
	path := writeFile(t, root, "Movie.2020.1080p.mkv")

	db, err := Open(filepath.Join(t.TempDir(), "castledge.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	defer db.Close()

	ix := NewIndexer(db)

	result, _ := Scan(context.Background(), ScanOptions{Roots: []string{root}})
	ix.Index(context.Background(), result)

	// Change the file.
	if err := os.WriteFile(path, []byte("changed content"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	// The modification time has to differ, so it is set explicitly.
	future := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(path, future, future); err != nil {
		t.Fatalf("chtimes: %v", err)
	}

	result, _ = Scan(context.Background(), ScanOptions{Roots: []string{root}})
	out, err := ix.Index(context.Background(), result)
	if err != nil {
		t.Fatalf("Index: %v", err)
	}
	if out.Updated != 1 {
		t.Errorf("the changed file was not re-indexed: %+v", out)
	}
}
