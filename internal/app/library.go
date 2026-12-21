package app

import (
	"context"
	"fmt"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/orlandoburli/castledge/internal/library"
)

// libraryState holds the catalogue for the running application.
type libraryState struct {
	db      *library.DB
	indexer *library.Indexer
	prober  *library.Prober
}

// openLibrary opens the catalogue database and creates it if it does not
// exist.
func openLibrary(path string) (*libraryState, error) {
	db, err := library.Open(path)
	if err != nil {
		return nil, err
	}
	return &libraryState{
		db:      db,
		indexer: library.NewIndexer(db),
		prober:  library.NewProber(),
	}, nil
}

// close closes the catalogue.
func (l *libraryState) close() error {
	if l == nil || l.db == nil {
		return nil
	}
	return l.db.Close()
}

// scan walks the media roots and writes the index.
func (l *libraryState) scan(ctx context.Context, roots, exclude []string) (*library.ScanResult, *library.IndexResult, error) {
	opts := library.ScanOptions{
		Roots:   roots,
		Exclude: exclude,
	}
	if l.prober.Available() {
		opts.Probe = l.prober.Probe
	}

	result, err := library.Scan(ctx, opts)
	if err != nil {
		return nil, nil, err
	}

	indexed, err := l.indexer.Index(ctx, result)
	if err != nil {
		return result, nil, err
	}
	return result, indexed, nil
}

// item is the API shape of a catalogue item.
type item struct {
	Type        string   `json:"type"`
	ID          int64    `json:"id"`
	Title       string   `json:"title"`
	SortTitle   string   `json:"sortTitle,omitempty"`
	Year        int      `json:"year,omitempty"`
	Overview    string   `json:"overview,omitempty"`
	Genres      []string `json:"genres,omitempty"`
	Rating      float64  `json:"rating,omitempty"`
	IMDbID      string   `json:"imdbId,omitempty"`
	PosterURL   string   `json:"posterUrl,omitempty"`
	Watched     int      `json:"-"`
	Resume      float64  `json:"resumePosition,omitempty"`
	Path        string   `json:"path,omitempty"`
	Versions    int      `json:"versions,omitempty"`
	SeasonCount int      `json:"seasonCount,omitempty"`
	EpisodeCnt  int      `json:"episodeCount,omitempty"`
}

// handleLibraryItems lists the catalogue.
func (a *App) handleLibraryItems(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w, http.MethodGet)
		return
	}
	if a.lib == nil {
		writeJSON(w, http.StatusOK, map[string]any{"items": []item{}})
		return
	}

	q := r.URL.Query()
	itemType := q.Get("type")
	search := strings.ToLower(strings.TrimSpace(q.Get("q")))
	genre := strings.ToLower(strings.TrimSpace(q.Get("genre")))
	sortBy := q.Get("sort")
	page, pageSize := pagination(r)

	rows, err := a.lib.db.SQL().QueryContext(r.Context(), `
		SELECT 'movie', m.id, m.title, m.sort_title, m.year, m.overview, m.genres,
		       m.rating, m.imdb_id, m.poster_path, m.path,
		       (SELECT COUNT(*) FROM media_version v WHERE v.movie_id = m.id),
		       COALESCE((SELECT watched FROM user_state s
		                 WHERE s.item_type = 'movie' AND s.item_id = m.id), 0),
		       COALESCE((SELECT resume_position FROM user_state s
		                 WHERE s.item_type = 'movie' AND s.item_id = m.id), 0)
		FROM movie m
		UNION ALL
		SELECT 'series', s.id, s.title, s.sort_title, s.year, s.overview, s.genres,
		       NULL, s.imdb_id, s.poster_path, s.path,
		       0,
		       COALESCE((SELECT watched FROM user_state u
		                 WHERE u.item_type = 'series' AND u.item_id = s.id), 0),
		       COALESCE((SELECT resume_position FROM user_state u
		                 WHERE u.item_type = 'series' AND u.item_id = s.id), 0)
		FROM series s`)
	if err != nil {
		a.log.Error("read the library", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"error": map[string]any{"code": "library_unavailable", "message": err.Error()},
		})
		return
	}
	defer rows.Close()

	var all []item
	for rows.Next() {
		var it item
		var genres, overview, imdb, poster sqlNullString
		var rating, resume sqlNullFloat
		var year sqlNullInt
		if err := rows.Scan(&it.Type, &it.ID, &it.Title, &it.SortTitle, &year,
			&overview, &genres, &rating, &imdb, &poster, &it.Path,
			&it.Versions, &it.Watched, &resume); err != nil {
			a.log.Debug("skipping a catalogue row", "error", err)
			continue
		}
		it.Year = year.Int()
		it.Overview = overview.String()
		it.Rating = rating.Float()
		it.IMDbID = imdb.String()
		it.Resume = resume.Float()
		it.Genres = splitGenres(genres.String())
		it.PosterURL = posterURL(poster.String())

		if itemType != "" && it.Type != itemType {
			continue
		}
		if search != "" && !strings.Contains(strings.ToLower(it.Title), search) {
			continue
		}
		if genre != "" && !hasGenre(it.Genres, genre) {
			continue
		}
		all = append(all, it)
	}

	sortItems(all, sortBy)

	total := len(all)
	start := (page - 1) * pageSize
	if start > total {
		start = total
	}
	end := start + pageSize
	if end > total {
		end = total
	}

	for i := range all {
		if all[i].Watched != 0 {
			all[i].Watched = 1
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"total":    total,
		"page":     page,
		"pageSize": pageSize,
		"items":    all[start:end],
	})
}

// handleLibraryScan triggers a scan.
func (a *App) handleLibraryScan(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, http.MethodPost)
		return
	}
	if a.lib == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"error": map[string]any{"code": "no_library", "message": "no library is configured"},
		})
		return
	}

	roots := a.cfg.Media.Roots
	if len(roots) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": map[string]any{"code": "no_roots", "message": "no media roots are configured"},
		})
		return
	}

	result, indexed, err := a.lib.scan(r.Context(), roots, a.cfg.Media.Exclude)
	if err != nil {
		a.log.Error("scan", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"error": map[string]any{"code": "scan_failed", "message": err.Error()},
		})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"files":     len(result.Files),
		"skipped":   result.Skipped,
		"errors":    len(result.Errors),
		"duration":  result.Duration.String(),
		"added":     indexed.Added,
		"updated":   indexed.Updated,
		"unchanged": indexed.Unchanged,
		"removed":   indexed.Removed,
	})
}

// handleLibraryItem returns one item with its seasons and episodes.
func (a *App) handleLibraryItem(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w, http.MethodGet)
		return
	}
	if a.lib == nil {
		http.NotFound(w, r)
		return
	}

	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/v1/items/"), "/")
	if len(parts) != 2 {
		http.NotFound(w, r)
		return
	}
	id, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}

	switch parts[0] {
	case "movie":
		a.writeMovie(w, r, id)
	case "series":
		a.writeSeries(w, r, id)
	default:
		http.NotFound(w, r)
	}
}

// writeMovie returns a movie with its versions.
func (a *App) writeMovie(w http.ResponseWriter, r *http.Request, id int64) {
	var it item
	var genres, overview, imdb, poster sqlNullString
	var rating sqlNullFloat
	var year sqlNullInt
	err := a.lib.db.SQL().QueryRowContext(r.Context(), `
		SELECT 'movie', m.id, m.title, m.sort_title, m.year, m.overview, m.genres,
		       m.rating, m.imdb_id, m.poster_path, m.path
		FROM movie m WHERE m.id = ?`, id).
		Scan(&it.Type, &it.ID, &it.Title, &it.SortTitle, &year, &overview,
			&genres, &rating, &imdb, &poster, &it.Path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	it.Year = year.Int()
	it.Overview = overview.String()
	it.Rating = rating.Float()
	it.IMDbID = imdb.String()
	it.Genres = splitGenres(genres.String())
	it.PosterURL = posterURL(poster.String())

	versions := []map[string]any{}
	rows, err := a.lib.db.SQL().QueryContext(r.Context(), `
		SELECT path, size_bytes, duration, width, height, video_codec, audio_codec, is_primary
		FROM media_version WHERE movie_id = ? ORDER BY is_primary DESC, width DESC`, id)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var path, vc, ac string
			var size int64
			var duration float64
			var width, height, primary int
			if rows.Scan(&path, &size, &duration, &width, &height, &vc, &ac, &primary) != nil {
				continue
			}
			versions = append(versions, map[string]any{
				"path":       path,
				"sizeBytes":  size,
				"duration":   duration,
				"width":      width,
				"height":     height,
				"videoCodec": vc,
				"audioCodec": ac,
				"isPrimary":  primary != 0,
			})
		}
	}
	it.Versions = len(versions)

	writeJSON(w, http.StatusOK, map[string]any{"item": it, "versions": versions})
}

// writeSeries returns a series with its seasons and episodes.
func (a *App) writeSeries(w http.ResponseWriter, r *http.Request, id int64) {
	var it item
	var genres, overview, imdb, poster sqlNullString
	var year sqlNullInt
	err := a.lib.db.SQL().QueryRowContext(r.Context(), `
		SELECT 'series', s.id, s.title, s.sort_title, s.year, s.overview, s.genres,
		       s.imdb_id, s.poster_path, s.path
		FROM series s WHERE s.id = ?`, id).
		Scan(&it.Type, &it.ID, &it.Title, &it.SortTitle, &year, &overview,
			&genres, &imdb, &poster, &it.Path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	it.Year = year.Int()
	it.Overview = overview.String()
	it.IMDbID = imdb.String()
	it.Genres = splitGenres(genres.String())
	it.PosterURL = posterURL(poster.String())

	type episodeRow struct {
		Number   int    `json:"episodeNumber"`
		Title    string `json:"title,omitempty"`
		Overview string `json:"overview,omitempty"`
		AirDate  string `json:"airDate,omitempty"`
		Path     string `json:"path,omitempty"`
		Present  bool   `json:"present"`
		Runtime  int    `json:"runtimeMinutes,omitempty"`
	}
	type seasonRow struct {
		Number   int          `json:"seasonNumber"`
		Name     string       `json:"name"`
		Episodes []episodeRow `json:"episodes"`
	}

	seasons := []seasonRow{}
	rows, err := a.lib.db.SQL().QueryContext(r.Context(), `
		SELECT se.season_num, se.name, e.episode_num, e.title, e.overview,
		       e.air_date, e.path, e.runtime_min
		FROM season se
		LEFT JOIN episode e ON e.season_id = se.id
		WHERE se.series_id = ?
		ORDER BY se.season_num, e.episode_num`, id)
	if err == nil {
		defer rows.Close()
		bySeason := map[int]*seasonRow{}
		var order []int
		for rows.Next() {
			var sn int
			var name string
			var en int
			var title, overview, airDate, path sqlNullString
			var runtime sqlNullInt
			if rows.Scan(&sn, &name, &en, &title, &overview, &airDate, &path, &runtime) != nil {
				continue
			}
			se, ok := bySeason[sn]
			if !ok {
				se = &seasonRow{Number: sn, Name: name, Episodes: []episodeRow{}}
				bySeason[sn] = se
				order = append(order, sn)
			}
			ep := episodeRow{
				Number:   en,
				Title:    title.String(),
				Overview: overview.String(),
				AirDate:  airDate.String(),
				Path:     path.String(),
				Present:  path.valid,
				Runtime:  runtime.Int(),
			}
			se.Episodes = append(se.Episodes, ep)
			it.EpisodeCnt++
		}
		for _, sn := range order {
			seasons = append(seasons, *bySeason[sn])
		}
	}
	it.SeasonCount = len(seasons)

	writeJSON(w, http.StatusOK, map[string]any{"item": it, "seasons": seasons})
}

// pagination reads the page and page size from the query.
func pagination(r *http.Request) (int, int) {
	page := 1
	pageSize := 48
	if v := r.URL.Query().Get("page"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			page = n
		}
	}
	if v := r.URL.Query().Get("pageSize"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 200 {
			pageSize = n
		}
	}
	return page, pageSize
}

// splitGenres splits the stored genre list.
func splitGenres(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// hasGenre reports whether the genres contain the given one.
func hasGenre(genres []string, want string) bool {
	for _, g := range genres {
		if strings.EqualFold(g, want) {
			return true
		}
	}
	return false
}

// posterURL turns a stored poster path into a URL.
func posterURL(path string) string {
	if path == "" {
		return ""
	}
	return "/api/v1/artwork/poster/" + path
}

// sortItems orders the catalogue.
func sortItems(items []item, by string) {
	switch by {
	case "year":
		for i := 1; i < len(items); i++ {
			for j := i; j > 0 && items[j].Year < items[j-1].Year; j-- {
				items[j], items[j-1] = items[j-1], items[j]
			}
		}
	case "rating":
		for i := 1; i < len(items); i++ {
			for j := i; j > 0 && items[j].Rating < items[j-1].Rating; j-- {
				items[j], items[j-1] = items[j-1], items[j]
			}
		}
	case "added":
		// The index order is the scan order, which is the path order.
	default:
		for i := 1; i < len(items); i++ {
			for j := i; j > 0 && strings.ToLower(items[j].SortTitle) < strings.ToLower(items[j-1].SortTitle); j-- {
				items[j], items[j-1] = items[j-1], items[j]
			}
		}
	}
}

// sqlNullString is a nullable string.
type sqlNullString struct {
	s     string
	valid bool
}

// Scan reads the value.
func (n *sqlNullString) Scan(value any) error {
	if value == nil {
		n.s, n.valid = "", false
		return nil
	}
	switch v := value.(type) {
	case string:
		n.s, n.valid = v, true
	case []byte:
		n.s, n.valid = string(v), true
	default:
		return fmt.Errorf("cannot scan %T into a string", value)
	}
	return nil
}

// String returns the value.
func (n sqlNullString) String() string { return n.s }

// Valid reports whether the value was set.
func (n sqlNullString) Valid() bool { return n.valid }

// sqlNullInt is a nullable integer.
type sqlNullInt struct {
	n     int
	valid bool
}

// Scan reads the value.
func (n *sqlNullInt) Scan(value any) error {
	if value == nil {
		n.n, n.valid = 0, false
		return nil
	}
	switch v := value.(type) {
	case int64:
		n.n, n.valid = int(v), true
	case int:
		n.n, n.valid = v, true
	case float64:
		n.n, n.valid = int(v), true
	default:
		return fmt.Errorf("cannot scan %T into an int", value)
	}
	return nil
}

// Int returns the value.
func (n sqlNullInt) Int() int { return n.n }

// Valid reports whether the value was set.
func (n sqlNullInt) Valid() bool { return n.valid }

// sqlNullFloat is a nullable float.
type sqlNullFloat struct {
	f     float64
	valid bool
}

// Scan reads the value.
func (n *sqlNullFloat) Scan(value any) error {
	if value == nil {
		n.f, n.valid = 0, false
		return nil
	}
	switch v := value.(type) {
	case float64:
		n.f, n.valid = v, true
	case int64:
		n.f, n.valid = float64(v), true
	case int:
		n.f, n.valid = float64(v), true
	default:
		return fmt.Errorf("cannot scan %T into a float", value)
	}
	return nil
}

// Float returns the value.
func (n sqlNullFloat) Float() float64 { return n.f }

// Valid reports whether the value was set.
func (n sqlNullFloat) Valid() bool { return n.valid }

// libraryPath returns where the catalogue database lives.
func libraryPath(dataDir string) string {
	return filepath.Join(dataDir, "castledge.db")
}

// registerLibraryAPI wires the catalogue endpoints onto a mux.
func (a *App) registerLibraryAPI(mux *http.ServeMux) {
	mux.HandleFunc("/api/v1/items", a.handleLibraryItems)
	mux.HandleFunc("/api/v1/items/", a.handleLibraryItem)
	mux.HandleFunc("/api/v1/library/scan", a.handleLibraryScan)
}
