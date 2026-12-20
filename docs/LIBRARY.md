# StreamCast — Library & Metadata

How StreamCast turns a folder of files into a browsable, searchable catalog
with artwork, descriptions, and IMDb links.

---

## 1. Scope

This is the **library manager** layer: scanning, indexing, metadata matching,
artwork, and the catalog data model.

| In scope | Out of scope |
|---|---|
| Scanning configured media roots | Streaming from the internet |
| Movie / series / season / episode detection | Live TV, IPTV, tuner capture |
| Metadata matching via TMDB + TVmaze | Subtitle downloading (out of v1) |
| Subtitle discovery (sidecar + embedded tracks) | Subtitle rendering (see [`SUBTITLES.md`](SUBTITLES.md)) |
| Artwork fetching and caching | Scraping arbitrary web pages |
| Collections (user-defined groupings) | Transcoding (see [`TRANSCODE.md`](TRANSCODE.md)) |
| Watched state, resume positions | Multi-user accounts with separate libraries |
| Search, filter, sort | Recommendations, "similar titles" |

**This does not change what StreamCast is.** It remains a *sender* that plays
local files on a TV. The library layer makes it easy to *find* the file to
send. See [ADR-022](DECISIONS.md#adr-022-a-library-manager-is-now-in-scope).

---

## 2. Metadata sources

| Source | Used for | Auth | Rate limit |
|---|---|---|---|
| **TMDB** | Movies, TV series, seasons, episodes, people, collections | API key (v3) or read token (v4) | ~40 req/s, 20 concurrent; `429` with `Retry-After` |
| **TVmaze** | TV series fallback, episode titles, cast, images | **None** | 20 calls / 10 s per IP |

**Why both.** TMDB has better movie coverage and better artwork. TVmaze needs
no API key, has excellent episode metadata, and is the fallback when the user
has not configured a TMDB key. A user with no API key still gets a working
catalog for TV.

### 2.1 The TMDB API key

TMDB requires an API key. This is the one piece of configuration that needs
the user to act.

**Design decisions:**

- **The key is optional.** Without it: TV shows still resolve via TVmaze, and
  movies fall back to filename-derived metadata only. The app must not refuse
  to start.
- **The user supplies their own key.** StreamCast does not ship a shared key.
  A shared key in an open-source project gets rate-limited by everyone and
  revoked by TMDB.
- **The key is stored locally**, in the config file or the OS keychain, and
  is never transmitted anywhere but to TMDB.
- **The setup flow links to the key request page** and explains why a key is
  needed.

```yaml
metadata:
  tmdb_api_key: ""          # or set STREAMCAST_TMDB_API_KEY
  tmdb_language: en-US
  providers:
    movies: tmdb
    shows: [tmdb, tvmaze]  # tried in order
  artwork:
    enabled: true
    cache_dir: ""           # defaults to the app cache dir
    sizes: [w342, w500, w780]
```

### 2.2 TMDB attribution — a legal requirement

TMDB's API terms require **both** the TMDB logo and this notice, prominently:

> This product uses the TMDB API but is not endorsed or certified by TMDB.

This is **not optional** and must be satisfied:

| Requirement | Implementation |
|---|---|
| The notice | Displayed in the web UI (library footer, and the metadata panel) and in the `about` output. |
| The TMDB logo | Displayed in the web UI next to the notice. The logo file must be bundled in the binary (not hotlinked — TMDB requires a local copy). |

The logo and notice are bundled as embedded assets. If TMDB metadata is
disabled or unconfigured, the notice still appears in the about/licences
panel, because the application ships the integration.

**TVmaze** requires attribution too:

> This product uses the TVmaze API but is not endorsed or certified by TVmaze.

---

## 3. Scanning and detection

### 3.1 Scan model

```
root path
  └── directory tree
        └── files
              └── classify → movie | episode | unknown
                    └── group → movie | series → season → episode
```

The scanner walks the configured roots, skipping excluded patterns, and
classifies every video file.

**Performance:** a full scan of a large library (50 000 files) must complete
in under a minute on a spinning disk, and the UI must show progress. The
scan runs in a background worker; the UI is never blocked.

**Incremental scanning:** a rescan must only re-examine what changed. The
index stores `size` and `mtime` per file; a file whose size and mtime are
unchanged is skipped without being re-probed. This makes the common case
(a nightly rescan) fast.

### 3.2 File classification

| Kind | Detection |
|---|---|
| **Episode** | The filename matches a season/episode pattern. |
| **Movie** | A video file that is not an episode, and is not inside a season folder. |
| **Unknown** | A video file in a `Season N` folder whose name does not parse. Shown as a loose file, never dropped. |

**Episode patterns** (a practical subset of Jellyfin's, which is the de facto
standard):

```
S01E02        S01.E02        S01_E02
S1E2          s01e02         1x02
Season 1 Episode 2
```

Regex sketch:

```regex
(?:^|[\s._-])(?:S(?<season>\d{1,3})[ ._-]*)?(?:E(?<episode>\d{1,4})|x(?<episode2>\d{1,4}))(?![0-9])
```

Plus a separate multi-episode form `S01E01E02` → episodes 1 and 2.

**Season folder names:** `Season 1`, `Season 01`, `Season 1`, `S1`, `Specials`,
`Extras`. Jellyfin's convention (`Season 1`, zero-padded) is the target.

**Never drop a file.** Anything unclassified is still indexed and playable.
A strict scanner that silently omits files is worse than a loose one.

### 3.3 Series detection

A directory containing episode files is a series. Its name is the series name.

```text
D:\Series\Breaking Bad\
    Season 01\
        Breaking Bad S01E01.mkv
        Breaking Bad S01E02.mkv
```

**Ambiguity:** a directory of movies is not a series. The rule is: a
directory is a series if it contains episode files, or contains season
folders. Otherwise it is a folder of movies.

**Episodes in the series root** (no `Season` folder) are treated as season 1.

**Alternate series layouts** to support:

| Layout | Handling |
|---|---|
| `Show/Season 01/Show S01E01.mkv` | Standard |
| `Show/Show S01E01.mkv` | Season 1, episodes in the root |
| `Show/Season 1/...` (unpadded) | Supported |
| `Show/1/...` (numeric folder) | Treated as a season folder |
| `Show/Specials/...` | Season 0 |
| `Show/Extras/...` | Extras, shown separately |

### 3.4 Movie detection

A video file not classified as an episode, and not inside a season folder.

**Multi-file movies** — `film.mkv`, `film.mp4` in the same folder — are
treated as one movie with alternate versions. Jellyfin's convention:

```text
D:\Movies\Arrival (2016)\
    Arrival (2016).mkv          ← primary
    Arrival (2016) - 1080p.mkv  ← alternate version
```

The first file alphabetically, or the one with the highest resolution, becomes
primary.

**Multi-part movies** — `film.part1.mkv`, `film.part2.mkv` — are grouped and
played in sequence. This is a nice-to-have; detect it but treat it as a
single item with parts.

---

## 4. Matching files to metadata

### 4.1 The matching problem

A file named `Arrival (2016) 2160p.mkv` should match the movie *Arrival*
(2016). A file named `breaking.bad.s01e01.1080p.mkv` should match the series
*Breaking Bad*, season 1, episode 1.

**Parse first, then search.** The filename yields a cleaned title and hints
(year, season, episode). The search uses those hints to pick the right
candidate.

**Title cleaning** — strip, in order:

1. Resolution tokens: `2160p`, `1080p`, `720p`, `4K`, `UHD`, `HD`.
2. Codec/quality tokens: `x264`, `x265`, `H.264`, `H265`, `HEVC`, `AV1`,
   `VP9`, `10bit`, `8bit`, `HDR`, `DV`, `Dolby Vision`, `Atmos`, `TrueHD`,
   `DTS`, `DTS-HD`, `AAC`, `FLAC`.
3. Source/quality groups: `BluRay`, `Blu-Ray`, `BDRip`, `BRRip`, `WEB-DL`,
   `WEBDL`, `WEBRip`, `REMUX`, `HDTV`, `DVDRip`, `CAM`, `TS`.
4. Release groups: a trailing `-[A-Za-z0-9]+` group.
5. Edition tags: `Extended`, `Uncut`, `Director's Cut`, `Remastered`, `IMAX`.
6. Technical tags: `10-bit`, `HDR10`, `SDR`, `MULTI`, `DUAL`.
7. The year, in parentheses or brackets: `(2016)`, `[2016]`.
8. Separators: `.`, `_`, `-` → spaces.

**Keep** the year — it is the single most useful disambiguator.

### 4.2 Search and candidate selection

```
cleaned title + year  →  TMDB /search/movie  →  candidates
                                                     │
                            score(candidate, hints) ─┴─→ best match
```

**Scoring.** Each candidate is scored; the best above a threshold wins.

| Signal | Weight |
|---|---|
| Title matches after normalisation | required |
| Year matches | strong |
| Year is absent from the file | neutral |
| Year differs | disqualifying, unless it is within ±1 (release-date drift) |
| Popularity / vote count | tie-breaker |

**Normalisation for comparison:** lowercase, strip punctuation, collapse
spaces, and strip leading articles (`the`, `a`, `an`).

**Confidence thresholds:**

| Confidence | Behaviour |
|---|---|
| High (≥ 0.85) | Auto-apply the match. |
| Medium (0.5–0.85) | Apply, but show it in the UI as "guessed" with an undo. |
| Low (< 0.5) | Leave unmatched; offer suggestions in the UI. |

### 4.3 Manual matching

Auto-matching will be wrong sometimes. The user must be able to fix it:

- The metadata panel has a **"Change match"** action that opens a search
  dialog.
- Results are shown with poster, year, and overview.
- Selecting one re-binds the item.
- The user's choice **overrides** the automatic match and is remembered.

**Unmatched items** are shown with a clear state, not hidden. An item with no
metadata is still playable — it just shows its filename.

### 4.4 Series matching

Series matching is easier — the series name comes from the directory, not
from a filename, so it is usually exact.

1. Search TVmaze and TMDB for the series name.
2. Score candidates on name similarity and the original air date range.
3. Fetch the episode list and map `SxxEyy` → episode metadata (title,
   overview, air date, still image).
4. Episodes with no local file show as **missing** — useful, and it tells the
   user which episode to fetch.

---

## 5. Data model

### 5.1 Entities

```sql
-- A configured media root.
CREATE TABLE library (
  id           INTEGER PRIMARY KEY,
  name         TEXT NOT NULL,
  root_path    TEXT NOT NULL UNIQUE,
  kind         TEXT NOT NULL,        -- movies | shows | mixed
  last_scan_at INTEGER,
  created_at   INTEGER NOT NULL
);

-- A movie.
CREATE TABLE movie (
  id            INTEGER PRIMARY KEY,
  library_id    INTEGER NOT NULL REFERENCES library(id) ON DELETE CASCADE,
  path          TEXT NOT NULL UNIQUE,   -- primary file
  tmdb_id       INTEGER,
  title         TEXT NOT NULL,
  sort_title    TEXT NOT NULL,
  original_title TEXT,
  year          INTEGER,
  overview      TEXT,
  tagline       TEXT,
  runtime_min   INTEGER,
  rating        REAL,                   -- 0..10
  genres        TEXT,                   -- JSON array
  imdb_id       TEXT,
  tmdb_rating   REAL,
  poster_path   TEXT,                   -- TMDB relative path
  fanart_path   TEXT,                   -- TMDB relative path
  matched_confidence REAL,
  matched_manually INTEGER NOT NULL DEFAULT 0,
  created_at    INTEGER NOT NULL,
  updated_at    INTEGER NOT NULL
);

-- A TV series.
CREATE TABLE series (
  id            INTEGER PRIMARY KEY,
  library_id    INTEGER NOT NULL REFERENCES library(id) ON DELETE CASCADE,
  path          TEXT NOT NULL UNIQUE,   -- the series directory
  tmdb_id       INTEGER,
  tvmaze_id     INTEGER,
  title         TEXT NOT NULL,
  sort_title    TEXT NOT NULL,
  original_title TEXT,
  year          INTEGER,
  end_year      INTEGER,
  overview      TEXT,
  status        TEXT,                   -- Continuing | Ended
  network       TEXT,
  genres        TEXT,                   -- JSON array
  imdb_id       TEXT,
  poster_path   TEXT,
  fanart_path   TEXT,
  matched_confidence REAL,
  matched_manually INTEGER NOT NULL DEFAULT 0,
  created_at    INTEGER NOT NULL,
  updated_at    INTEGER NOT NULL
);

CREATE TABLE season (
  id         INTEGER PRIMARY KEY,
  series_id  INTEGER NOT NULL REFERENCES series(id) ON DELETE CASCADE,
  season_num INTEGER NOT NULL,          -- 0 = specials
  name       TEXT,
  overview   TEXT,
  poster_path TEXT,
  tmdb_id    INTEGER,
  tvmaze_id  INTEGER,
  UNIQUE(series_id, season_num)
);

CREATE TABLE episode (
  id           INTEGER PRIMARY KEY,
  season_id    INTEGER NOT NULL REFERENCES season(id) ON DELETE CASCADE,
  path         TEXT UNIQUE,             -- NULL if the file is missing
  tmdb_id      INTEGER,
  tvmaze_id    INTEGER,
  episode_num  INTEGER NOT NULL,
  title        TEXT,
  overview     TEXT,
  air_date     TEXT,
  runtime_min  INTEGER,
  still_path   TEXT,
  rating       REAL,
  UNIQUE(season_id, episode_num)
);

-- An alternate version of a movie (a different file for the same movie).
CREATE TABLE media_version (
  id         INTEGER PRIMARY KEY,
  movie_id   INTEGER NOT NULL REFERENCES movie(id) ON DELETE CASCADE,
  path       TEXT NOT NULL UNIQUE,
  size_bytes INTEGER,
  duration   REAL,
  width      INTEGER,
  height     INTEGER,
  video_codec TEXT,
  audio_codec TEXT,
  is_primary INTEGER NOT NULL DEFAULT 0
);

-- A user-defined grouping.
CREATE TABLE collection (
  id         INTEGER PRIMARY KEY,
  name       TEXT NOT NULL,
  description TEXT,
  artwork_path TEXT,
  created_at INTEGER NOT NULL
);

CREATE TABLE collection_item (
  collection_id INTEGER NOT NULL REFERENCES collection(id) ON DELETE CASCADE,
  item_type     TEXT NOT NULL,          -- movie | series
  item_id       INTEGER NOT NULL,
  sort_order    INTEGER,
  PRIMARY KEY (collection_id, item_type, item_id)
);

-- Per-item user state.
CREATE TABLE user_state (
  item_type   TEXT NOT NULL,            -- movie | series
  item_id     INTEGER NOT NULL,
  watched     INTEGER NOT NULL DEFAULT 0,
  watched_at  INTEGER,
  resume_position REAL,                 -- seconds
  resume_updated_at INTEGER,
  last_played_at INTEGER,
  PRIMARY KEY (item_type, item_id)
);

-- Cached remote images and their local copies.
CREATE TABLE artwork (
  id          INTEGER PRIMARY KEY,
  kind        TEXT NOT NULL,            -- poster | fanart | still | logo
  remote_path TEXT NOT NULL,            -- TMDB/TVmaze relative path
  source      TEXT NOT NULL,            -- tmdb | tvmaze
  local_path  TEXT,                     -- cached file
  width       INTEGER,
  height      INTEGER,
  checksum    TEXT,
  fetched_at  INTEGER,
  UNIQUE(kind, source, remote_path)
);

-- A subtitle track available for an item.
CREATE TABLE subtitle (
  id            INTEGER PRIMARY KEY,
  item_type     TEXT NOT NULL,         -- movie | episode
  item_id       INTEGER NOT NULL,
  source        TEXT NOT NULL,         -- sidecar | embedded
  path          TEXT,                  -- sidecar file path; NULL if embedded
  stream_index  INTEGER,               -- embedded track index
  format        TEXT NOT NULL,         -- srt | vtt | ass | ssa | sub | ttml | pgs | vobsub
  language      TEXT,                  -- BCP-47, e.g. "en", "pt-BR"
  title         TEXT,                  -- e.g. "English (SDH)"
  is_forced     INTEGER NOT NULL DEFAULT 0,
  is_default    INTEGER NOT NULL DEFAULT 0,
  is_external   INTEGER NOT NULL DEFAULT 0,   -- fetched from the internet
  created_at    INTEGER NOT NULL,
  UNIQUE(item_type, item_id, path, stream_index)
);

-- Which items have been matched and when.
CREATE TABLE match_queue (
  id          INTEGER PRIMARY KEY,
  item_type   TEXT NOT NULL,
  item_id     INTEGER NOT NULL,
  attempts    INTEGER NOT NULL DEFAULT 0,
  last_error  TEXT,
  next_retry_at INTEGER,
  resolved    INTEGER NOT NULL DEFAULT 0
);
```

### 5.2 Why SQLite

- It is a single file — no server, no daemon, no configuration.
- It handles concurrent readers while a scan writes.
- It is available in every language, with no runtime dependency worth
  mentioning. In Go, `modernc.org/sqlite` is a pure-Go implementation (no
  cgo, so cross-compilation to Windows stays trivial). `mattn/go-sqlite3`
  requires cgo and would break the single-static-binary goal — **use
  `modernc.org/sqlite`**.

**Schema migrations** must be versioned and applied automatically at startup.

---

## 6. Scanning pipeline

```
  ┌────────────┐
  │ walk roots │  skip excluded patterns
  └─────┬──────┘
        ▼
  ┌────────────┐
  │ classify   │  episode regex → episode; else movie
  └─────┬──────┘
        ▼
  ┌────────────┐
  │ group      │  series/season from directory structure
  └─────┬──────┘
        ▼
  ┌────────────┐
  │ probe      │  ffprobe — cached by (path, size, mtime)
  └─────┬──────┘
        ▼
  ┌────────────┐
  │ subtitles  │  sidecar discovery + embedded tracks
  └─────┬──────┘
        ▼
  ┌────────────┐
  │ upsert     │  SQLite, incremental (skip unchanged)
  └─────┬──────┘
        ▼
  ┌────────────┐
  │ enqueue    │  unmatched items → match_queue
  └─────┬──────┘
        ▼
  ┌────────────┐
  │ match      │  TMDB / TVmaze, rate-limited, background worker
  └─────┬──────┘
        ▼
  ┌────────────┐
  │ artwork    │  fetch + cache images
  └────────────┘
```

**The scan and the match are separate stages.** A scan populates the catalog
immediately with filename-derived data, so the user can browse right away.
Metadata matching runs in the background and enriches it progressively. The
UI shows an item as "matching…" and fills in when it lands.

**ffprobe during a scan** is the expensive part. It is parallelised across a
worker pool (bounded by CPU count) and results are cached by
`(path, size, mtime)` so a rescan does not re-probe unchanged files.

**Metadata requests** go through a single rate-limited client:

| Source | Limit | Implementation |
|---|---|---|
| TMDB | ~40 req/s | Token bucket, plus honour `Retry-After` on `429` |
| TVmaze | 20 / 10 s | Token bucket (2 req/s) |

**Offline behaviour.** If the network is down, matching fails gracefully: the
catalog still works with filename-derived metadata, and the queue retries later
with exponential backoff. **The app must work fully offline once indexed.**

---

## 7. Artwork

### 7.1 Image sources

| Kind | TMDB | TVmaze |
|---|---|---|
| Poster | `/poster_path` | `image.original` |
| Fanart / backdrop | `/backdrop_path` | `image.original` |
| Still (per episode) | `/still_path` | `image.original` |
| Logo | `/logo_path` | — |
| Profile (cast) | `/profile_path` | `image.medium` |

### 7.2 URL construction

```
https://image.tmdb.org/t/p/{size}{path}
```

Sizes: `w92`, `w154`, `w185`, `w342`, `w500`, `w780`, `original`.

TVmaze images are absolute URLs and are fetched as-is.

### 7.3 Caching

- Images are downloaded once and stored locally under the cache directory.
- The local path is stored in `artwork.local_path`; the remote path is kept
  so the cache can be rebuilt.
- **On-disk cache layout:** `<cache>/artwork/<kind>/<hash-prefix>/<hash>.jpg`
  — hashed by the remote path, so there is no filename-collision problem.
- Images are resized to the requested display sizes? **No.** Fetch the size
  the UI needs and cache that size. The UI requests `w342` for a grid thumbnail
  and `w500` for a poster panel. A second size is a second download.
- Cache size is bounded by the same LRU mechanism as the transcode cache.

### 7.4 Missing artwork

Items without artwork show a **generated placeholder**, not a broken image:
a tile with the title and a film-strip or series glyph. The placeholder is
drawn in CSS/SVG, so there is no image file to generate.

---

## 8. Catalog browsing API

### 8.1 Browse

```http
GET /api/v1/library
```

```json
{
  "libraries": [
    { "id": 1, "name": "Movies", "rootPath": "D:\\Movies", "kind": "movies",
      "itemCount": 1420, "lastScanAt": "2026-12-20T22:10:00Z" }
  ]
}
```

```http
GET /api/v1/items?type=movie&sort=title&order=asc&page=1&pageSize=48
```

```json
{
  "total": 1420,
  "items": [
    {
      "type": "movie",
      "id": 812,
      "title": "Arrival",
      "year": 2016,
      "overview": "Taking place after alien crafts land around the world…",
      "runtimeMinutes": 116,
      "rating": 7.9,
      "genres": ["Drama", "Science Fiction"],
      "imdbId": "tt2543164",
      "posterUrl": "/api/v1/artwork/poster/w342/abc123.jpg",
      "fanartUrl": "/api/v1/artwork/fanart/w780/def456.jpg",
      "watched": false,
      "resumePosition": null,
      "versions": [
        { "id": 1, "label": "1080p", "width": 1920, "height": 1080,
          "videoCodec": "h264", "audioCodec": "eac3", "sizeBytes": 8400000000 }
      ],
      "matched": true,
      "matchConfidence": 0.97
    }
  ]
}
```

### 8.2 Series detail

```http
GET /api/v1/series/42
```

```json
{
  "type": "series",
  "id": 42,
  "title": "Breaking Bad",
  "year": 2008,
  "endYear": 2013,
  "status": "Ended",
  "network": "AMC",
  "overview": "A high-school chemistry teacher…",
  "genres": ["Crime", "Drama"],
  "imdbId": "tt0903747",
  "posterUrl": "/api/v1/artwork/poster/w342/xyz.jpg",
  "seasons": [
    { "seasonNumber": 0, "name": "Specials", "episodeCount": 4,
      "presentCount": 2 },
    { "seasonNumber": 1, "name": "Season 1", "episodeCount": 7,
      "presentCount": 7,
      "episodes": [
        { "id": 501, "episodeNumber": 1, "title": "Pilot",
          "overview": "…", "airDate": "2008-01-20",
          "runtimeMinutes": 58, "stillUrl": "/api/v1/artwork/still/w342/…",
          "present": true, "path": "D:\\Series\\Breaking Bad\\Season 01\\…",
          "watched": false, "resumePosition": null }
      ] }
  ]
}
```

### 8.3 Search

```http
GET /api/v1/search?q=arrival&type=movie,series
```

Searches the local index (SQLite FTS5) first. When the query looks like a
person's name, also query TMDB's `/search/person` for cast and crew.

**FTS5** is the right tool and is available in `modernc.org/sqlite`. A
fallback to `LIKE` is needed if the SQLite build lacks FTS5.

### 8.4 Collections

```http
GET    /api/v1/collections
POST   /api/v1/collections          { "name": "Friday night", "itemIds": [...] }
PATCH  /api/v1/collections/{id}     rename, reorder, remove items
DELETE /api/v1/collections/{id}
```

Collections are user-defined groupings — "Friday night", "With the kids",
"Kevin Spacey movies" — with an optional name, description, and artwork.

**Collections are not folders.** A collection is a virtual view over items
that live anywhere in the library. A movie can be in several collections.

**Auto-collections** are a natural extension: a saved filter that is
evaluated at browse time — "all sci-fi from the last 5 years", "all 4K
movies". Stored as a serialised filter, not a materialised list.

### 8.5 User state

```http
POST /api/v1/state
{ "itemType": "movie", "itemId": 812, "watched": true }

POST /api/v1/state
{ "itemType": "episode", "itemId": 501, "resumePosition": 1832.5 }
```

Resume positions are updated by the playback controller as playback progresses,
throttled to once every ~15 seconds and on pause/stop/end.

---

## 9. Library UI

The web UI gains a **Library** view alongside Devices and Player.

```
┌──────────────────────────────────────────────────────────────────────┐
│  StreamCast                                    ● 2 devices   [⬚]     │
├──────────────────────────────────────────────────────────────────────┤
│  [ Devices ]  [ Library ]  [ Player ]                                │
├──────────────────────────────────────────────────────────────────────┤
│                                                                       │
│  🔍 Search movies and shows…            All ▾  Genre ▾  Year ▾      │
│                                                                       │
│  ┌────────┐ ┌────────┐ ┌────────┐ ┌────────┐ ┌────────┐             │
│  │ poster │ │ poster │ │ poster │ │ poster │ │ poster │             │
│  │        │ │        │ │        │ │        │ │        │             │
│  │ Arrival│ │ Blade… │ │ Dune   │ │ Arrival│ │ Heat   │             │
│  │ 2016   │ │ 2017   │ │ 2021   │ │ 1997  │ │ 1995   │             │
│  │ ▶ 1:56 │ │ ▶ 2:44 │ │ ▶ 2:35 │ │ ▶ 1:57 │ │ ▶ 2:58 │             │
│  └────────┘ └────────┘ └────────┘ └────────┘ └────────┘             │
│                                                                       │
│  Continue watching ─────────────────────────────────────             │
│  ┌────────┐ ┌────────┐                                               │
│  │ Breaking Bad S01E03 │ │ Arrival (58% watched)                    │
│  └────────┘ └────────┘                                               │
│                                                                       │
│  This product uses the TMDB API but is not endorsed or certified     │
│  by TMDB.  [TMDB logo]                                                │
└──────────────────────────────────────────────────────────────────────┘
```

**Key interactions:**

| Action | Result |
|---|---|
| Click a poster | Opens the detail panel (metadata, versions, play). |
| Click a poster's play button | Casts immediately to the selected device. |
| Right-click / long-press | Context menu: play, mark watched, add to collection, change match, show in folder. |
| Drag a poster onto a device | Casts it there. |
| "Continue watching" row | Resume from the stored position. |

**Mobile:** a single column, larger tap targets, the player as a bottom sheet.

---

## 10. Failure modes

| Failure | Behaviour |
|---|---|
| No TMDB API key | TV still matches via TVmaze; movies get filename-derived metadata only. A banner explains how to add a key. |
| TMDB rate-limited (429) | Honour `Retry-After`; back off; the queue retries later. Not a user-facing error. |
| Network down | The catalog works fully from the local index. Matching queues and retries with backoff. |
| TMDB returns a wrong match | The user can re-match manually; the manual choice is sticky. |
| A file disappears | The item is marked missing, not deleted. It stays visible with a "file not found" state. |
| A file is renamed | Detected as delete + add. The metadata is re-matched; the user state is preserved by content hash where possible. |
| Two libraries contain the same file | Deduplicated by canonical path. |
| `ffprobe` fails on a file | The file is still indexed and playable; the codec fields are unknown. |
| A file is locked by another program | Reported as an actionable error, not a crash. |
| The artwork cache is deleted | Rebuild it from the stored remote paths; no re-matching needed. |

---

## 11. Performance targets

| Operation | Target |
|---|---|
| Full scan, 5 000 files, first run | < 60 s |
| Incremental rescan, 5 000 files | < 10 s |
| Browse a page of 48 items | < 100 ms |
| Search (FTS5) | < 50 ms |
| Metadata match for one item | < 2 s (network-bound) |
| Artwork fetch, cached | < 50 ms |
| Artwork fetch, uncached | < 1 s |

The UI must remain responsive during a scan and during background matching.
Scanning and matching run in background workers; the API stays fast.

---

## 12. Attribution and licensing

| Item | Requirement |
|---|---|
| TMDB | The logo and the notice *"This product uses the TMDB API but is not endorsed or certified by TMDB."* must be displayed prominently. |
| TVmaze | The notice *"This product uses the TVmaze API but is not endorsed or certified by TVmaze."* |
| Artwork | The images belong to TMDB/TVmaze and their respective rights holders. They are cached locally for personal use; they are not redistributed by StreamCast. |

The notices are **not** hidden behind an "about" dialog — they appear in the
library footer where the artwork is displayed, as required.

---

## 13. What this does not become

The library layer stops here. Deliberately **not** in scope:

- Subtitle downloading and matching.
- Recommendations or "similar titles".
- Multi-user accounts with separate libraries or watch state.
- Sync of watch state between devices.
- Transcoding (that is the casting layer's job).
- Any streaming of remote content — this is still a *local* library.
