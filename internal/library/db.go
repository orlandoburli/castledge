// Package library holds the catalogue: the index of what exists on disk, and
// the metadata attached to it.
//
// The index is a local SQLite database. It is a cache as much as a database:
// it can be deleted and rebuilt from the filesystem, though the watch state
// would be lost with it.
package library

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

// DB wraps the SQLite connection.
type DB struct {
	sql *sql.DB
}

// Open opens or creates the database at the given path.
//
// The parent directory is created if it does not exist, because the
// platform's application-data directory is often absent on a fresh
// machine.
func Open(path string) (*DB, error) {
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("create %s: %w", dir, err)
		}
	}

	// The write-ahead log lets a reader run while the scanner writes,
	// which matters because the UI polls while a scan is in progress.
	dsn := path + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)"
	sqlDB, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}

	// SQLite does not benefit from a connection pool for writes, and
	// more connections means more "database is locked" errors.
	sqlDB.SetMaxOpenConns(1)

	db := &DB{sql: sqlDB}
	if err := db.migrate(context.Background()); err != nil {
		sqlDB.Close()
		return nil, err
	}
	return db, nil
}

// Close closes the database.
func (d *DB) Close() error { return d.sql.Close() }

// SQL exposes the underlying connection for callers that need it.
func (d *DB) SQL() *sql.DB { return d.sql }

// migration is one schema step.
type migration struct {
	// Version is the schema version this migration produces.
	Version int

	// Name describes the change, for the migration log.
	Name string

	// Statements are executed in order.
	Statements []string
}

// migrations are applied in order, and only those newer than the current
// version run.
//
// The schema is versioned rather than created from scratch so that an
// existing library is not lost when the schema grows.
var migrations = []migration{
	{
		Version: 1,
		Name:    "initial schema",
		Statements: []string{
			`CREATE TABLE IF NOT EXISTS library (
				id           INTEGER PRIMARY KEY,
				name         TEXT NOT NULL,
				root_path    TEXT NOT NULL UNIQUE,
				kind         TEXT NOT NULL DEFAULT 'mixed',
				last_scan_at INTEGER,
				created_at   INTEGER NOT NULL
			)`,

			`CREATE TABLE IF NOT EXISTS movie (
				id                 INTEGER PRIMARY KEY,
				library_id         INTEGER NOT NULL REFERENCES library(id) ON DELETE CASCADE,
				path               TEXT NOT NULL UNIQUE,
				tmdb_id            INTEGER,
				title              TEXT NOT NULL DEFAULT '',
				sort_title         TEXT NOT NULL DEFAULT '',
				original_title     TEXT,
				year               INTEGER,
				overview           TEXT,
				tagline            TEXT,
				runtime_min        INTEGER,
				rating             REAL,
				genres             TEXT,
				imdb_id            TEXT,
				tmdb_rating        REAL,
				poster_path        TEXT,
				fanart_path        TEXT,
				matched_confidence REAL,
				matched_manually   INTEGER NOT NULL DEFAULT 0,
				matched_at         INTEGER,
				created_at         INTEGER NOT NULL,
				updated_at         INTEGER NOT NULL
			)`,

			`CREATE TABLE IF NOT EXISTS series (
				id                 INTEGER PRIMARY KEY,
				library_id         INTEGER NOT NULL REFERENCES library(id) ON DELETE CASCADE,
				path               TEXT NOT NULL UNIQUE,
				tmdb_id            INTEGER,
				tvmaze_id          INTEGER,
				title              TEXT NOT NULL DEFAULT '',
				sort_title         TEXT NOT NULL DEFAULT '',
				original_title     TEXT,
				year               INTEGER,
				end_year           INTEGER,
				overview           TEXT,
				status             TEXT,
				network            TEXT,
				genres             TEXT,
				imdb_id            TEXT,
				poster_path        TEXT,
				fanart_path        TEXT,
				matched_confidence REAL,
				matched_manually   INTEGER NOT NULL DEFAULT 0,
				matched_at         INTEGER,
				created_at         INTEGER NOT NULL,
				updated_at         INTEGER NOT NULL
			)`,

			`CREATE TABLE IF NOT EXISTS season (
				id          INTEGER PRIMARY KEY,
				series_id   INTEGER NOT NULL REFERENCES series(id) ON DELETE CASCADE,
				season_num  INTEGER NOT NULL,
				name        TEXT,
				overview    TEXT,
				poster_path TEXT,
				tmdb_id     INTEGER,
				tvmaze_id   INTEGER,
				UNIQUE(series_id, season_num)
			)`,

			`CREATE TABLE IF NOT EXISTS episode (
				id           INTEGER PRIMARY KEY,
				season_id    INTEGER NOT NULL REFERENCES season(id) ON DELETE CASCADE,
				path         TEXT UNIQUE,
				tmdb_id      INTEGER,
				tvmaze_id    INTEGER,
				episode_num  INTEGER NOT NULL,
				title        TEXT,
				overview     TEXT,
				air_date     TEXT,
				runtime_min  INTEGER,
				still_path   TEXT,
				rating       REAL,
				matched_confidence REAL,
				created_at   INTEGER NOT NULL,
				updated_at   INTEGER NOT NULL,
				UNIQUE(season_id, episode_num)
			)`,

			`CREATE TABLE IF NOT EXISTS media_version (
				id          INTEGER PRIMARY KEY,
				movie_id    INTEGER NOT NULL REFERENCES movie(id) ON DELETE CASCADE,
				path        TEXT NOT NULL UNIQUE,
				size_bytes  INTEGER,
				duration    REAL,
				width       INTEGER,
				height      INTEGER,
				video_codec TEXT,
				audio_codec TEXT,
				is_primary  INTEGER NOT NULL DEFAULT 0,
				created_at  INTEGER NOT NULL
			)`,

			`CREATE TABLE IF NOT EXISTS subtitle (
				id           INTEGER PRIMARY KEY,
				item_type    TEXT NOT NULL,
				item_id      INTEGER NOT NULL,
				source       TEXT NOT NULL,
				path         TEXT,
				stream_index INTEGER,
				format       TEXT NOT NULL,
				language     TEXT,
				title        TEXT,
				is_forced    INTEGER NOT NULL DEFAULT 0,
				is_default   INTEGER NOT NULL DEFAULT 0,
				is_external  INTEGER NOT NULL DEFAULT 0,
				created_at   INTEGER NOT NULL,
				UNIQUE(item_type, item_id, path, stream_index)
			)`,

			`CREATE TABLE IF NOT EXISTS collection (
				id          INTEGER PRIMARY KEY,
				name        TEXT NOT NULL,
				description TEXT,
				artwork_path TEXT,
				filter      TEXT,
				created_at  INTEGER NOT NULL
			)`,

			`CREATE TABLE IF NOT EXISTS collection_item (
				collection_id INTEGER NOT NULL REFERENCES collection(id) ON DELETE CASCADE,
				item_type     TEXT NOT NULL,
				item_id       INTEGER NOT NULL,
				sort_order    INTEGER,
				PRIMARY KEY (collection_id, item_type, item_id)
			)`,

			`CREATE TABLE IF NOT EXISTS user_state (
				item_type          TEXT NOT NULL,
				item_id            INTEGER NOT NULL,
				watched            INTEGER NOT NULL DEFAULT 0,
				watched_at         INTEGER,
				resume_position    REAL,
				resume_updated_at  INTEGER,
				last_played_at     INTEGER,
				PRIMARY KEY (item_type, item_id)
			)`,

			`CREATE TABLE IF NOT EXISTS artwork (
				id          INTEGER PRIMARY KEY,
				kind        TEXT NOT NULL,
				remote_path TEXT NOT NULL,
				source      TEXT NOT NULL,
				local_path  TEXT,
				width       INTEGER,
				height      INTEGER,
				checksum    TEXT,
				fetched_at  INTEGER,
				UNIQUE(kind, source, remote_path)
			)`,

			`CREATE TABLE IF NOT EXISTS match_queue (
				id            INTEGER PRIMARY KEY,
				item_type     TEXT NOT NULL,
				item_id       INTEGER NOT NULL,
				attempts      INTEGER NOT NULL DEFAULT 0,
				last_error    TEXT,
				next_retry_at INTEGER,
				resolved      INTEGER NOT NULL DEFAULT 0,
				UNIQUE(item_type, item_id)
			)`,

			`CREATE TABLE IF NOT EXISTS file_state (
				path       TEXT PRIMARY KEY,
				size_bytes INTEGER NOT NULL,
				mod_time   INTEGER NOT NULL,
				item_type  TEXT,
				item_id    INTEGER,
				probed_at  INTEGER
			)`,

			`CREATE INDEX IF NOT EXISTS idx_movie_library ON movie(library_id)`,
			`CREATE INDEX IF NOT EXISTS idx_movie_title ON movie(sort_title)`,
			`CREATE INDEX IF NOT EXISTS idx_movie_year ON movie(year)`,
			`CREATE INDEX IF NOT EXISTS idx_series_library ON series(library_id)`,
			`CREATE INDEX IF NOT EXISTS idx_series_title ON series(sort_title)`,
			`CREATE INDEX IF NOT EXISTS idx_season_series ON season(series_id)`,
			`CREATE INDEX IF NOT EXISTS idx_episode_season ON episode(season_id)`,
			`CREATE INDEX IF NOT EXISTS idx_episode_path ON episode(path)`,
			`CREATE INDEX IF NOT EXISTS idx_version_movie ON media_version(movie_id)`,
			`CREATE INDEX IF NOT EXISTS idx_subtitle_item ON subtitle(item_type, item_id)`,
			`CREATE INDEX IF NOT EXISTS idx_state_item ON user_state(item_type, item_id)`,
			`CREATE INDEX IF NOT EXISTS idx_file_state_item ON file_state(item_type, item_id)`,
		},
	},
}

// migrate applies any migrations newer than the current schema version.
func (d *DB) migrate(ctx context.Context) error {
	if _, err := d.sql.ExecContext(ctx,
		`CREATE TABLE IF NOT EXISTS schema_version (version INTEGER NOT NULL)`); err != nil {
		return fmt.Errorf("create schema_version: %w", err)
	}

	current := 0
	if err := d.sql.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) FROM schema_version`).Scan(&current); err != nil {
		return fmt.Errorf("read schema version: %w", err)
	}

	for _, m := range migrations {
		if m.Version <= current {
			continue
		}
		tx, err := d.sql.BeginTx(ctx, nil)
		if err != nil {
			return fmt.Errorf("begin migration %d: %w", m.Version, err)
		}
		for _, stmt := range m.Statements {
			if _, err := tx.ExecContext(ctx, stmt); err != nil {
				tx.Rollback()
				return fmt.Errorf("migration %d (%s): %w\nstatement: %s", m.Version, m.Name, err, stmt)
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_version (version) VALUES (?)`, m.Version); err != nil {
			tx.Rollback()
			return fmt.Errorf("record migration %d: %w", m.Version, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit migration %d: %w", m.Version, err)
		}
	}
	return nil
}

// SchemaVersion returns the current schema version.
func (d *DB) SchemaVersion(ctx context.Context) (int, error) {
	var v int
	err := d.sql.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) FROM schema_version`).Scan(&v)
	return v, err
}
