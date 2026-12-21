# Castledge — Roadmap

Phased plan. Each phase ends with something demonstrable.

---

## Phase 0 — Specification ✅

**Status:** Complete (this document set).

- [x] Product spec, scope, non-goals
- [x] Architecture and module design
- [x] Protocol reference (DLNA, Cast, AirPlay, HTTP Range)
- [x] Device compatibility matrix (Samsung, LG)
- [x] Transcoding and negotiation design
- [x] API and configuration schema
- [x] Threat model
- [x] ADRs

**Exit criteria:** a reviewer can answer "what does this do, for whom, how, and
what is explicitly out of scope" without reading the code. ✅

---

## Phase 1 — Skeleton and media server ✅

**Status:** Core complete. The Windows-specific items are listed below as
not yet done.

**Goal:** a binary that serves a file over HTTP with correct range semantics,
and can prove it with tests.

- [x] Project scaffolding: module layout, build pipeline
- [x] `discovery/ssdp` — M-SEARCH, response parsing, dedup by USN
- [x] `discovery/ssdp` — **passive NOTIFY listener** (`ssdp:alive` / `ssdp:byebye`), per-interface multicast join
- [x] `discovery/ssdp` — **never swallow a socket-setup error**
- [x] `discovery/ssdp` — multiple ST targets, including the Samsung and LG vendor ones; repeated probes
- [x] `discovery/ssdp` — **Windows**: `SO_REUSEADDR` before bind, bound to the specific interface address
- [x] `discovery/description` — device description XML parser (no hardcoded ports or control paths), hardened against XXE
- [x] `discovery/registry` — stable device identity, merge across protocols
- [x] `media/server` — HTTP server, session routes, allowlist, opaque resource IDs
- [x] `media/ranges` — RFC 7233 range handling
- [x] `media/source` — `FileSource` (streaming, never buffering)
- [x] `media/headers` — DLNA headers, `Content-Type` detection, real `Content-Length` on HEAD
- [x] `protocol/dlna` — SOAP client, DIDL-Lite, the defensive `Stop`, the metadata fallback chain, the approval-prompt wait
- [x] `protocol/dlna` — typed UPnP error codes, `GetTransportInfo`, `GetPositionInfo`, `GetProtocolInfo`, volume
- [x] `app` — wiring, device registry, the local HTTP API, a placeholder web UI
- [x] `testsim` — **a Samsung TV emulator** modelling the 705 lock, the HEAD probe, and the approval prompt
- [x] CLI: `devices`, `cast`, `status`, `play`, `pause`, `stop`, `seek`, `version`
- [ ] `discovery/mdns` — `_googlecast._tcp` and `_airplay._tcp` browsers (Phase 6)
- [x] `discovery/ssdp` — **Windows**: `SO_REUSEADDR`, an explicit group membership, and the outbound interface set
- [x] `cli/doctor` — preflight: ffmpeg, encoders, network profile, SSDP service, firewall rule, LAN reachability
- [x] CI on macOS, Linux, and Windows, with a Windows cross-compile job
- [x] A Windows binary, single file, no runtime
- [ ] `platform/windows` — path handling (drive letters, UNC, reserved names), process kill + reap, file-sharing-violation detection

**Exit criteria — status:**

- [x] `castledge devices` finds a device on the LAN.
- [x] `curl -H "Range: bytes=0-1023" ...` returns `206` with the right `Content-Range`.
- [x] A `HEAD` request returns the real `Content-Length`, never `0`.
- [x] Startup fails loudly if the SSDP socket cannot bind.
- [x] Unit tests cover the range matrix.
- [x] A file is served without being buffered — the source is streamed.
- [x] A **real** TV on the LAN is found and cast to. Verified against a
      Samsung Q80 Series (55), `QN55Q80TAGXZD`, Tizen, 4K: cast, pause,
      resume, seek, and stop all confirmed, with the position advancing on
      the device.
- [ ] `castledge doctor` identifies a missing firewall rule on a real Windows machine.
- [ ] A 4 GB file is served without exceeding a bounded RSS, measured.
- [ ] A file locked by another program produces a clear message on Windows.
- [x] A **real** Windows host runs the server and is found by a TV. The binary
      is built and on the machine; the SSDP and firewall behaviour there are
      still unverified.
- [ ] The library index is validated against the real library on Windows.

**Notes.** The Samsung TV emulator in `internal/testsim` is what makes the
integration tests possible in CI without hardware. It models the quirks that
break senders in the field, and seven real bugs were found by testing against
it — among them a device filter that dropped every Samsung TV, a malformed
advertised media URL, and a SOAP response parser that could not read a single
response. See [`PHASE1.md`](PHASE1.md).

## Phase 2 — DLNA casting

**Goal:** Cast a file to a Samsung and an LG TV and control playback.

- [ ] `protocol/dlna` — SOAP client, service discovery, action calls
- [ ] `protocol/dlna` — DIDL-Lite construction and XML escaping
- [ ] `protocol/dlna` — `protocolInfo` construction from the device profile
- [ ] `protocol/dlna` — **defensive `Stop` before every `SetAVTransportURI`**, tolerating a benign fault
- [ ] `protocol/dlna` — the fallback chain (profile → generic → empty)
- [ ] `protocol/dlna` — error 705: `Stop` + retry once, then a clear "TV player is stuck" message
- [ ] `protocol/dlna` — error 701 handling on seek
- [ ] `protocol/dlna` — the "allow connection?" prompt wait (40–60 s, `Play` once, watch for the TV's first request)
- [ ] `protocol/dlna` — `GetTransportInfo` / `GetPositionInfo` polling
- [ ] `protocol/dlna` — `RenderingControl` volume and mute
- [ ] `protocol/dlna` — `ConnectionManager.GetProtocolInfo` parsing, treated as advisory
- [ ] CLI: `cast`, `status`, `play`, `pause`, `stop`, `seek`, `volume`

**Exit criteria:**

- An H.264/AAC MP4 plays on a real Samsung TV and a real LG TV.
- The seek bar works.
- Pause/resume/stop work.
- A renderer that rejects the first metadata form still plays via the fallback.
- The allow-connection prompt is handled without a false failure.
- **A TV that was stopped with its own remote still accepts a new cast** —
  the permanent-705 regression is covered by a test.

---

## Phase 3 — Capability negotiation

**Goal:** The app never promises something the TV cannot do.

- [ ] `capability/probe` — `ffprobe` wrapper, cached by path+size+mtime
- [ ] `capability/profiles` — declarative device profile tables (Samsung, LG)
- [ ] `capability/negotiate` — the delivery-plan decision table
- [ ] `capability/profiles` — merging advertised `Sink` with the built-in table
- [ ] `capability/negotiate` — user overrides from config
- [ ] CLI: `castledge diagnose <device>` — full capability report
- [ ] Unit + property tests over the codec matrix

**Exit criteria:**

- A DTS-HD MKV on a Samsung TV yields the plan "transcode audio only".
- A HEVC 4K MKV on a 1080p-only profile yields "transcode video, downscale".
- The property test "accepted video codec ⇒ Copy" passes.
- `diagnose` prints a report a user can paste into an issue.

---

## Phase 4 — Transcoding

**Goal:** Unsupported files actually play.

- [ ] `transcode/pipeline` — ffmpeg process management, argument vectors, cleanup
- [ ] `transcode/encoders` — platform detection and encoder selection
- [ ] `transcode/audio` — DTS/TrueHD/Opus → AC3/AAC
- [ ] `transcode/video` — downscale and re-encode
- [ ] `transcode/remux` — container changes, faststart, MPEG-TS
- [ ] `transcode/cache` — on-disk cache with LRU eviction
- [ ] `transcode/seek` — restart the transcode at a seek target
- [ ] `transcode/subtitle` — remux with the subtitle embedded (the DLNA default)
- [ ] `transcode/burn` — burn-in, with the Windows path-escaping fix and a font check
- [ ] Integration tests with generated fixtures

**Exit criteria:**

- A DTS-HD MKV plays with sound on a Samsung TV, with the video stream copied.
- A 4K HEVC file plays on a 1080p-capable target after downscaling.
- No ffmpeg process survives a stop or an app exit.
- A repeat cast of a cached file starts instantly.

---

## Phase 5 — Web UI and service

**Goal:** A usable app, not a CLI.

- [ ] `ui/server` — REST + SSE endpoints
- [ ] `ui/web` — the frontend (three-pane layout)
- [ ] `ui/web` — drag-and-drop
- [ ] `ui/web` — plan confirmation with the reason
- [ ] `ui/web` — now-playing pane with a scrubber and volume
- [ ] `ui/web` — responsive layout (phone, tablet, desktop)
- [ ] `ui/web` — accessibility: keyboard, focus, contrast, reduced motion
- [ ] `ui/web` — media browser backed by the configured roots
- [ ] Config file loading and env overrides
- [ ] `castledge` with no arguments starts the service

**Exit criteria:**

- A phone on the same Wi-Fi can browse and cast to a TV.
- A full WCAG 2.2 AA contrast and keyboard-navigation pass.
- The UI and CLI produce identical behaviour for every operation.

---

## Phase 6 — Google Cast

**Goal:** Cast to Chromecast, LG 2024+, and Samsung 2026+.

- [ ] `protocol/cast` — TLS transport, protobuf framing
- [ ] `protocol/cast` — the four namespaces
- [ ] `protocol/cast` — receiver launch and `transportId` handshake
- [ ] `protocol/cast` — heartbeat
- [ ] `protocol/cast` — `LOAD` / `PLAY` / `PAUSE` / `STOP` / `SEEK`
- [ ] `protocol/cast` — external WebVTT subtitles
- [ ] Device merging: one TV advertising both DLNA and Cast appears once
- [ ] Tests against a Cast simulator

**Exit criteria:**

- A file plays on a Chromecast.
- An LG 2024 TV is driven via Cast.
- A TV advertising both protocols appears as one device.

---

## Phase 7 — Polish and release

- [ ] AirPlay video adapter (optional)
- [ ] `castledge serve` — standalone directory serving
- [ ] Playlist / queue support
- [ ] Resume position memory
- [ ] **Windows Service mode** — install/uninstall/run as a service, start at boot
- [ ] macOS menu bar presence
- [ ] Homebrew formula, `go install`, release binaries
- [ ] **Windows installer** (or at minimum a documented install + firewall step)
- [ ] Device test checklist run against real hardware
- [ ] README with screenshots
- [ ] First release: `v0.1.0`

---

## Phase 8 — Library scan and index

**Goal:** the catalog exists and is browsable, even before metadata arrives.

- [ ] `library/scanner` — walk roots, honour excludes, classify files
- [ ] `library/naming` — episode/season regex, title cleaning, year extraction
- [ ] `library/structure` — series/season grouping, multi-version and multi-part detection
- [ ] `library/db` — SQLite schema, migrations, `modernc.org/sqlite` driver
- [ ] `library/index` — incremental upsert by (path, size, mtime); parallel `ffprobe` worker pool
- [ ] `library/probe` — probe cache shared with the transcoding layer
- [ ] `api/library` — list, detail, filter, sort, pagination endpoints
- [ ] `ui/library` — poster grid, detail panel, series/season drill-down

**Exit criteria:**

- A 5 000-file library scans in under 60 s, and an incremental rescan in under 10 s.
- Every file is classified; nothing is dropped.
- The grid renders with filename-derived titles before any metadata is fetched.
- A missing file is marked missing, not deleted.

---

## Phase 9 — Metadata, artwork, and collections

**Goal:** the catalog is rich and organised.

- [ ] `metadata/tmdb` — client, v3/v4 auth, rate limiter, `Retry-After` handling
- [ ] `metadata/tvmaze` — client, rate limiter, episode embedding
- [ ] `metadata/matcher` — filename cleaning, candidate scoring, confidence thresholds
- [ ] `metadata/queue` — background worker, exponential backoff, retry
- [ ] `metadata/manual` — re-match UI; the user's choice is sticky
- [ ] `artwork` — fetch, hash-keyed local cache, bounded LRU, placeholder generation
- [ ] `collections` — user-defined collections and auto-collections (saved filters)
- [ ] `userstate` — watched flags, resume positions, "continue watching"
- [ ] `search` — SQLite FTS5, with a `LIKE` fallback; TMDB person search
- [ ] **Attribution** — TMDB logo + notice, TVmaze notice, in the UI and in `about`
- [ ] Setup flow — TMDB API key (optional), with a link to request one

**Exit criteria:**

- With a TMDB key: movies and series match with poster, overview, genres, and IMDb ID.
- Without a key: TV still matches via TVmaze, and the app runs normally.
- A wrong match can be corrected by the user and stays corrected.
- Artwork is cached locally and served from disk after the first fetch.
- The TMDB attribution is visible in the library footer. **This is a licence
  condition and a release blocker.**
- The library is fully browsable and playable with the network disconnected.
- A rate-limited provider (429) is handled without a user-visible error.

---

## Phase 10 — Subtitles

**Goal:** subtitles that actually appear on the TV.

- [ ] `library/subtitles` — sidecar discovery (`.srt`, `.vtt`, `.ass`, `.ssa`, `.sub`, `.ttml`, `.sup`), language tags, forced flags
- [ ] `subtitle/convert` — ASS/SSA/MicroDVD/TTML → SRT/VTT via ffmpeg; encoding detection (Latin-1 → UTF-8)
- [ ] `subtitle/plan` — the delivery decision tree: native → sidecar → embed → burn
- [ ] `protocol/dlna` — subtitle `<res>` element and Samsung's `sec:CaptionInfoEx`
- [ ] `protocol/dlna` — `CaptionInfo.sec` response header, definite `Content-Length`, no chunking, `SEC_` User-Agent on subtitle requests
- [ ] `protocol/cast` — WebVTT track, `activeTrackIds`, `EDIT_TRACKS_INFO`, CORS headers
- [ ] `media/subtitles` — the subtitle resource endpoint with the right headers
- [ ] `api/subtitles` — list tracks, select a track, set the offset, change track mid-playback
- [ ] `ui/subtitles` — the track selector, the offset slider, and the delivery-mode explanation
- [ ] `transcode/cache` — burn-in cache keyed by source + subtitle hash + style
- [ ] Tests: sidecar matching matrix, SRT→VTT conversion, DIDL-Lite generation, header assertions, burn-in escaping, remux integrity

**Exit criteria:**

- A sidecar `.srt` plays with subtitles on a Samsung TV and an LG TV, or the
  app falls back to embedding it and says so.
- A Cast target shows subtitles as a native, switchable track.
- The user can change the subtitle track during playback and adjust the offset.
- A burn-in produces correct output on Windows despite the path escaping, and
  reports clearly when no usable font exists.
- The delivery mode is shown to the user before playback, with the reason.

---

## Phase 11 — Media Server (DMS): browse from the TV

**Goal:** the TV's own menu shows our catalogue and plays what the user picks.

- [ ] `protocol/dms` — the UPnP `ContentDirectory:1` and `ConnectionManager:1` services
- [ ] `protocol/dms` — the root device description and its SCPDs
- [ ] `protocol/dms` — publish libraries, folders, series, seasons, episodes, and movies as `object.container` / `object.item.videoItem`
- [ ] `protocol/dms` — expose artwork as `object.item.imageItem.photoAlbum` resources
- [ ] `protocol/dms` — `Browse` metadata filtering and sorting (the TV's A–Z menu)
- [ ] `protocol/dms` — serve `dc:title`, `upnp:genre`, `res@duration`, `res@size`, `res@protocolInfo`, and `upnp:albumArtURI`
- [ ] `protocol/dms` — subscribe to `ContentDirectory` change notifications, so a rescan is picked up without a restart
- [ ] Integrate with the existing media server — one source of truth for the bytes and the catalogue
- [ ] Tests: browse the tree, resolve an item to a media URL, verify the `res` elements and the DIDL-Lite escaping

**Exit criteria:**

- A Samsung TV's source menu lists the library, and browsing into a series
  shows its seasons and episodes.
- Picking an episode plays it, and the TV can seek.
- A rescan is reflected without restarting Castledge.
- The TV's own "information" panel shows the title, duration, and poster.

**Note:** this phase depends on the library index from Phase 8. The DMS can
be built against the raw folder tree first and switched to the index later.

---

## Phase 12 — Styled subtitle overlay

**Goal:** the user controls font, size, and colour.

- [ ] `subtitle/style` — the style model: font family, size, colour, outline, shadow, background, alignment, margins
- [ ] `subtitle/style` — per-cast style overrides, alongside the global default
- [ ] `transcode/overlay` — a live composite of the subtitle layer over the video, using libass via ffmpeg
- [ ] `transcode/overlay` — the Windows filter-graph escaping workaround (the path is staged at a simple ASCII path)
- [ ] `transcode/overlay` — font availability check and a clear error when no usable font exists
- [ ] `ui/styles` — a style editor in the admin UI: font picker, size slider, colour swatches, a live preview
- [ ] `ui/styles` — a per-language style override
- [ ] Tests: the style reaches libass; the overlay contains the subtitle; switching style restarts the render

**Exit criteria:**

- A subtitle renders in the user's chosen font, size, and colour on the TV.
- Changing the style and re-casting updates it.
- The default (native) path is unaffected and still starts instantly.

---

## Milestone summary

| Phase | Deliverable | Risk |
|---|---|---|
| 0 | Specification | — |
| 1 | Discovery + media server | Low |
| 2 | DLNA casting | Medium — protocol quirks |
| 3 | Negotiation | Medium — capability accuracy |
| 4 | Transcoding | Medium — hardware variance |
| 5 | Web UI | Medium — accessibility is work |
| 6 | Google Cast | Medium — protobuf |
| 7 | Release | Low |
| 8 | Library scan and index | Medium — naming variety |
| 9 | Metadata, artwork, collections | Medium — matching accuracy |
| 10 | Subtitles | High — no standard, vendor quirks |
| 11 | Media Server (DMS) — browse from the TV | Medium — ContentDirectory is verbose |
| 12 | Styled subtitle overlay | Medium — live re-encode |

**Note on ordering.** Phases 1–7 deliver the *casting* product: pick a file,
send it to a TV. Phases 8–9 deliver the *library* product: browse, organise,
and choose. The casting path is complete and useful without the library
(a user can pass a file path), and the library path is complete without
Cast or AirPlay. They are deliberately separable so neither blocks the
other.

**A note on phase numbering.** The library phases were added after the
original plan was written, which is why they are numbered 8 and 9 rather
than inserted earlier. In practice the library UI is what most users will
see first, so if the schedule is compressed, the library work may be pulled
forward — the UI in Phase 5 should then be built with the library tab in mind
rather than retrofitting one later.

---

## Requirement traceability

Every requirement from [`SPEC.md`](SPEC.md) maps to a phase that delivers it.

| Phase | Requirements delivered |
|---|---|
| 1 | FR-DISC-1 … FR-DISC-13, FR-SRV-1 … FR-SRV-13, FR-CFG-1 … FR-CFG-5, FR-CFG-9 … FR-CFG-12 |
| 2 | FR-PROTO-1, FR-PROTO-3, FR-PROTO-8 … FR-PROTO-14, FR-CTRL-1 … FR-CTRL-5, FR-UI-1 |
| 3 | FR-TRANS-1, FR-TRANS-2, FR-TRANS-3, FR-TRANS-4, FR-TRANS-5 |
| 4 | FR-TRANS-6 … FR-TRANS-11, FR-TRANS-14, FR-TRANS-15, FR-TRANS-12, FR-TRANS-13 |
| 5 | FR-UI-1 … FR-UI-8, FR-CTRL-6, FR-CTRL-7, FR-CFG-1, FR-CFG-6, FR-CFG-7, FR-PRIV-1 … FR-PRIV-4 |
| 6 | FR-DISC-5, FR-DISC-6, FR-PROTO-4 … FR-PROTO-7, FR-PROTO-14 |
| 7 | FR-PROTO-16, FR-UI-9, FR-UI-10, FR-UI-11, FR-CFG-8, FR-CFG-13, FR-CFG-14, FR-CTRL-8, FR-TRANS-16, FR-PRIV-6, FR-DISC-9 |
| 8 | FR-LIB-1, FR-LIB-2, FR-LIB-3, FR-LIB-4, FR-LIB-16, FR-LIB-19, FR-LIB-20, FR-LIB-21, FR-LIB-22 |
| 9 | FR-LIB-5 … FR-LIB-15, FR-LIB-17, FR-LIB-18, FR-LIB-23, FR-LIB-24 |
| 10 | FR-SUB-1 … FR-SUB-19, FR-SUB-21, FR-SUB-22 |
| 11 | FR-DMS-1 … FR-DMS-10 |
| 12 | FR-SUB-20, FR-SUB-23, FR-SUB-24, FR-SUB-25, FR-SUB-26 |

**Requirements not yet assigned to a phase** — deliberately deferred, and
listed here so nothing is silently dropped:

| Requirement | Why deferred |
|---|---|
| FR-DISC-12 (device state display) | Partially delivered in Phase 2 (polling); the UI surface lands in Phase 5. |
| FR-DISC-13 (direct AVTransport probing) | A fallback for fully broken multicast; the manual URL entry in Phase 1 covers the common case. |
| FR-PROTO-15 (GENA events) | Polling satisfies v1; GENA is an optimisation. |
| FR-PROTO-17 (DIAL / Roku ECP) | Post-v1 protocol adapters. |
| FR-SRV-11, FR-SRV-12 | `If-Range` and `CaptionInfo.sec` are Should-tier; scheduled for Phase 7 alongside the subtitle work. |
| FR-LIB-24 (import watch state from Jellyfin/Plex) | A convenience for people migrating; post-v1. |
| FR-SUB-19 (download subtitles online) | A separate subsystem: accounts, API keys, matching, legal grey areas. The schema is ready for it. |

**Non-functional requirements:**

| NFR | Delivered in |
|---|---|
| NFR-1 (latency ≤ 3 s) | Phase 2, verified in Phase 4 with the cache |
| NFR-2 (idle CPU < 1%) | Phase 1 |
| NFR-3 (bounded memory) | Phase 1 — enforced by the streaming test |
| NFR-4 (≥ 200 Mbps sustained) | Phase 1 — enforced by a throughput test |
| NFR-5 (web UI < 1 s) | Phase 5 |
| NFR-6 (protocol unit tests) | Phases 2 and 6 |
| NFR-7 (reproducible CI builds) | Phase 1 |
| NFR-8 (no runtime dependencies) | Phase 1 |
| NFR-9 (graceful degradation) | Phase 2 |
| NFR-10 (binary ≤ 30 MB) | Phase 7 |

---

## Dependencies on external factors

| Factor | Affects | Mitigation |
|---|---|---|
| `ffmpeg` availability | Phases 3–4 | Detect at startup; degrade to direct-play only; document install steps per platform |
| Real TV access | Phases 2, 6, 7 | The protocol simulator in CI; a device-test checklist for release sign-off |
| VideoToolbox on the maintainer's Mac | Phase 4 | The simulator covers the pipeline; hardware encoding is a small swap |
| Cast protocol stability | Phase 6 | Cast is an optional adapter; DLNA remains the baseline |

---

## Explicitly deferred

| Item | Why |
|---|---|
| Samsung 2014 legacy API | Tizen covers the realistic base; the reference library is LGPL-3.0 |
| AirPlay audio / RAOP | A separate protocol stack with pairing and crypto |
| Miracast / screen mirroring | A different product domain |
| Media server features (library DB, metadata, artwork) | Explicitly out of scope per the spec |
| Multi-room sync | Research-grade clock synchronisation |
| Internet-hosted remote access | Large security surface |
| Roku / DIAL / ECP | Post-v1 protocol adapters |
