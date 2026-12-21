package library

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"time"
)

// Indexer writes a scan into the database.
//
// The index is incremental: a file whose size and modification time are
// unchanged keeps what is already stored, including its metadata and its
// watch state. Only a changed or new file is re-read.
type Indexer struct {
	db *DB

	// Now is the clock, so the tests can control the timestamps.
	Now func() time.Time
}

// NewIndexer returns an indexer for the database.
func NewIndexer(db *DB) *Indexer {
	return &Indexer{db: db, Now: time.Now}
}

// IndexResult summarises what an index run did.
type IndexResult struct {
	// Added is the number of new items.
	Added int

	// Updated is the number of changed items.
	Updated int

	// Unchanged is the number of files that were already indexed and
	// had not changed.
	Unchanged int

	// Removed is the number of items whose file has disappeared.
	Removed int

	// Duration is how long the index run took.
	Duration time.Duration
}

// Index writes the scan results into the database.
//
// The whole run is one transaction, so a failure part way through leaves the
// index as it was rather than half-written.
func (ix *Indexer) Index(ctx context.Context, result *ScanResult) (*IndexResult, error) {
	start := ix.Now()
	out := &IndexResult{}

	tx, err := ix.db.sql.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin index transaction: %w", err)
	}
	defer tx.Rollback()

	now := ix.Now().Unix()

	// The libraries.
	libIDs := map[string]int64{}
	for _, root := range uniqueRoots(result.Files) {
		id, err := ensureLibrary(ctx, tx, root)
		if err != nil {
			return nil, err
		}
		libIDs[root] = id
	}

	// The files, and their state.
	seenPaths := map[string]bool{}
	for _, f := range result.Files {
		seenPaths[f.Path] = true

		state, err := loadFileState(ctx, tx, f.Path)
		if err != nil {
			return nil, err
		}

		if state != nil && state.Size == f.Size && state.ModTime == f.ModTime.UnixNano() {
			out.Unchanged++
			continue
		}

		// The file changed, or is new.
		existed, err := ix.upsertFile(ctx, tx, f, libIDs[f.Root], now)
		if err != nil {
			return nil, err
		}
		if existed {
			out.Updated++
		} else {
			out.Added++
		}
	}

	// The files that have gone.
	removed, err := removeMissingFiles(ctx, tx, seenPaths)
	if err != nil {
		return nil, err
	}
	out.Removed = removed

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit index transaction: %w", err)
	}

	out.Duration = ix.Now().Sub(start)
	return out, nil
}

// upsertFile writes one file into the index.
//
// It reports whether the file was already indexed, so the caller can tell an
// addition from an update.
func (ix *Indexer) upsertFile(ctx context.Context, tx *sql.Tx, f ScannedFile, libraryID int64, now int64) (bool, error) {
	// Whether the file was already in the index.
	var existed int
	err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM file_state WHERE path = ?`, f.Path).Scan(&existed)
	if err != nil {
		return false, fmt.Errorf("check file state for %s: %w", f.Path, err)
	}
	wasThere := existed > 0

	// The file state, so the next scan can tell it has not changed.
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO file_state (path, size_bytes, mod_time, probed_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(path) DO UPDATE SET
			size_bytes = excluded.size_bytes,
			mod_time = excluded.mod_time,
			probed_at = excluded.probed_at`,
		f.Path, f.Size, f.ModTime.UnixNano(), now); err != nil {
		return false, fmt.Errorf("write file state for %s: %w", f.Path, err)
	}

	switch f.Name.Kind {
	case KindEpisode:
		if err := ix.upsertEpisode(ctx, tx, f, libraryID, now); err != nil {
			return false, err
		}
	default:
		if err := ix.upsertMovie(ctx, tx, f, libraryID, now); err != nil {
			return false, err
		}
	}

	// The technical details.
	if _, err := tx.ExecContext(ctx, `
		UPDATE media_version
		SET size_bytes = ?, duration = ?, width = ?, height = ?,
		    video_codec = ?, audio_codec = ?
		WHERE path = ?`,
		f.Size, f.Info.DurationSeconds, f.Info.Width, f.Info.Height,
		f.Info.VideoCodec, f.Info.AudioCodec, f.Path); err != nil {
		return false, fmt.Errorf("update media version for %s: %w", f.Path, err)
	}

	return wasThere, nil
}

// upsertMovie writes a movie and its versions.
func (ix *Indexer) upsertMovie(ctx context.Context, tx *sql.Tx, f ScannedFile, libraryID int64, now int64) error {
	// The movie row is keyed by the path of its primary file.
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO movie (library_id, path, title, sort_title, year, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(path) DO UPDATE SET
			title = excluded.title,
			sort_title = excluded.sort_title,
			year = excluded.year,
			updated_at = excluded.updated_at`,
		libraryID, f.Path, f.Name.Title, f.Name.SortTitle, f.Name.Year, now, now); err != nil {
		return fmt.Errorf("write movie %s: %w", f.Path, err)
	}

	var movieID int64
	if err := tx.QueryRowContext(ctx, `SELECT id FROM movie WHERE path = ?`, f.Path).Scan(&movieID); err != nil {
		return fmt.Errorf("read movie id for %s: %w", f.Path, err)
	}

	// The version: one row per file, with the primary flagged.
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO media_version (movie_id, path, size_bytes, duration, width, height,
		                           video_codec, audio_codec, is_primary, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, 1, ?)
		ON CONFLICT(path) DO UPDATE SET
			size_bytes = excluded.size_bytes,
			duration = excluded.duration,
			width = excluded.width,
			height = excluded.height,
			video_codec = excluded.video_codec,
			audio_codec = excluded.audio_codec`,
		movieID, f.Path, f.Size, f.Info.DurationSeconds, f.Info.Width, f.Info.Height,
		f.Info.VideoCodec, f.Info.AudioCodec, now); err != nil {
		return fmt.Errorf("write media version for %s: %w", f.Path, err)
	}

	// Only one version is primary.
	if _, err := tx.ExecContext(ctx,
		`UPDATE media_version SET is_primary = 0 WHERE movie_id = ? AND path != ?`,
		movieID, f.Path); err != nil {
		return fmt.Errorf("clear primary version for %s: %w", f.Path, err)
	}

	ix.writeSubtitles(ctx, tx, "movie", movieID, f, now)
	return nil
}

// upsertEpisode writes an episode, creating its series and season as needed.
func (ix *Indexer) upsertEpisode(ctx context.Context, tx *sql.Tx, f ScannedFile, libraryID int64, now int64) error {
	// The series is the directory above the season folder, or the
	// directory itself when the episode is not in one.
	dir := filepath.Dir(f.Path)
	season := 1
	seriesDir := dir
	if s := SeasonFromFolder(filepath.Base(dir)); s >= 0 {
		season = s
		seriesDir = filepath.Dir(dir)
	}

	seriesTitle := filepath.Base(seriesDir)

	// The series.
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO series (library_id, path, title, sort_title, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(path) DO UPDATE SET updated_at = excluded.updated_at`,
		libraryID, seriesDir, seriesTitle, SortKey(seriesTitle), now, now); err != nil {
		return fmt.Errorf("write series %s: %w", seriesDir, err)
	}
	var seriesID int64
	if err := tx.QueryRowContext(ctx, `SELECT id FROM series WHERE path = ?`, seriesDir).Scan(&seriesID); err != nil {
		return fmt.Errorf("read series id for %s: %w", seriesDir, err)
	}

	// The season.
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO season (series_id, season_num, name) VALUES (?, ?, ?)
		ON CONFLICT(series_id, season_num) DO NOTHING`,
		seriesID, season, seasonName(season)); err != nil {
		return fmt.Errorf("write season %d for %s: %w", season, seriesDir, err)
	}
	var seasonID int64
	if err := tx.QueryRowContext(ctx,
		`SELECT id FROM season WHERE series_id = ? AND season_num = ?`,
		seriesID, season).Scan(&seasonID); err != nil {
		return fmt.Errorf("read season id for %s: %w", seriesDir, err)
	}

	// The episode.
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO episode (season_id, path, episode_num, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(path) DO UPDATE SET
			episode_num = excluded.episode_num,
			updated_at = excluded.updated_at`,
		seasonID, f.Path, f.Name.Episode, now, now); err != nil {
		return fmt.Errorf("write episode %s: %w", f.Path, err)
	}

	ix.writeSubtitles(ctx, tx, "episode", 0, f, now)
	return nil
}

// writeSubtitles records the embedded subtitle tracks of a file.
func (ix *Indexer) writeSubtitles(ctx context.Context, tx *sql.Tx, itemType string, itemID int64, f ScannedFile, now int64) {
	for _, t := range f.Info.SubtitleTracks {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO subtitle (item_type, item_id, source, stream_index, format,
			                      language, title, created_at)
			VALUES (?, ?, 'embedded', ?, ?, ?, ?, ?)
			ON CONFLICT(item_type, item_id, path, stream_index) DO UPDATE SET
				format = excluded.format,
				language = excluded.language,
				title = excluded.title`,
			itemType, itemID, t.Index, t.Codec, t.Language, t.Title, now); err != nil {
			continue
		}
	}
}

// ensureLibrary returns the id of the library for a root, creating it if
// needed.
func ensureLibrary(ctx context.Context, tx *sql.Tx, root string) (int64, error) {
	var id int64
	err := tx.QueryRowContext(ctx, `SELECT id FROM library WHERE root_path = ?`, root).Scan(&id)
	if err == nil {
		return id, nil
	}
	if err != sql.ErrNoRows {
		return 0, fmt.Errorf("read library %s: %w", root, err)
	}

	name := filepath.Base(root)
	res, err := tx.ExecContext(ctx,
		`INSERT INTO library (name, root_path, kind, created_at) VALUES (?, ?, 'mixed', ?)`,
		name, root, time.Now().Unix())
	if err != nil {
		return 0, fmt.Errorf("create library %s: %w", root, err)
	}
	return res.LastInsertId()
}

// fileState is what is stored about a file between scans.
type fileState struct {
	Size    int64
	ModTime int64
}

// loadFileState returns the stored state of a file, or nil when it is not
// indexed.
func loadFileState(ctx context.Context, tx *sql.Tx, path string) (*fileState, error) {
	var st fileState
	err := tx.QueryRowContext(ctx,
		`SELECT size_bytes, mod_time FROM file_state WHERE path = ?`, path).
		Scan(&st.Size, &st.ModTime)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read file state for %s: %w", path, err)
	}
	return &st, nil
}

// removeMissingFiles marks the files that have gone.
//
// The item is kept rather than deleted: the file may be on a drive that is
// temporarily unavailable, and the watch state is worth preserving.
func removeMissingFiles(ctx context.Context, tx *sql.Tx, seen map[string]bool) (int, error) {
	rows, err := tx.QueryContext(ctx, `SELECT path FROM file_state`)
	if err != nil {
		return 0, fmt.Errorf("read file states: %w", err)
	}
	defer rows.Close()

	var missing []string
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			return 0, fmt.Errorf("scan file state: %w", err)
		}
		if !seen[path] {
			missing = append(missing, path)
		}
	}
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("iterate file states: %w", err)
	}

	for _, path := range missing {
		if _, err := tx.ExecContext(ctx, `DELETE FROM file_state WHERE path = ?`, path); err != nil {
			return 0, fmt.Errorf("remove file state for %s: %w", path, err)
		}
	}
	return len(missing), nil
}

// uniqueRoots returns the distinct roots the files came from.
func uniqueRoots(files []ScannedFile) []string {
	seen := map[string]bool{}
	var out []string
	for _, f := range files {
		if !seen[f.Root] {
			seen[f.Root] = true
			out = append(out, f.Root)
		}
	}
	return out
}

// seasonName returns the display name of a season.
func seasonName(n int) string {
	if n == 0 {
		return "Specials"
	}
	return fmt.Sprintf("Season %d", n)
}
