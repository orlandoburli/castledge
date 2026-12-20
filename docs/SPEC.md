# StreamCast — Product Specification

**Version:** 0.1 (draft)
**Status:** For review
**License:** MIT

---

## 1. Problem statement

People have large local media libraries on a computer and want to watch them on
a modern smart TV. The TVs already contain a capable media player and a network
interface. What is missing is a reliable, open, vendor-neutral way to tell the
TV *which* file to play and to *control* it once playing.

Today's options all leave a gap:

| Option | Gap |
|---|---|
| Jellyfin / Plex | Full media-server infrastructure: databases, metadata scraping, user accounts, transcoding tiers. Heavy for "I just want to play this file on the TV." Plex is proprietary. |
| Kodi / VLC | A media player that must be installed *on the TV* (or a heavy local install), not a sender. |
| Vendor casting (Smart View, AirPlay, Cast) | Locked to one ecosystem; inconsistent behaviour; the phone must run a proprietary app. |
| CLI tools (`castig`, `dapple`, `go2tv`) | Do the job, but the UX is a terminal; some are single-purpose, some are unmaintained, few have a browsable library. |
| Desktop cast apps (`nullPlayer`) | Tied to a specific media player with its own GPL/licensing baggage. |

**StreamCast** is a focused sender: discover renderers on the LAN, serve local
files over HTTP with correct range semantics, hand the URL to the TV via a
standard protocol, and expose playback control. When a file uses a codec the
target TV cannot decode, transcode it on the fly — and only then.

## 2. Goals

### G1 — Works on the TVs people actually own
Samsung and LG smart TVs from 2015 onward are the primary target. Both support
DLNA/UPnP AV as Digital Media Renderer, which is the one protocol that covers
essentially the whole installed base regardless of brand.

### G2 — Minimal friction
From "I have a file" to "it's playing on the TV" in as few interactions as
possible. No account, no TV-side app install, no pairing ceremony beyond what
the TV itself demands.

### G3 — Honest about codecs
Never promise to play something the TV cannot decode. Detect the target's real
capabilities, decide direct-play vs. transcode, and tell the user which one
happened and why. Where a capability is genuinely ambiguous — DTS on LG, for
example — assume the conservative answer and say so.

### G4 — A library you can actually browse
The user has a folder of files with no useful names. StreamCast turns it into
a poster grid with descriptions, genres, ratings, and IMDb links — matched via
TMDB and TVmaze — and lets them organise it into collections. This is what
makes the app pleasant to use daily; a file browser is not.

The library layer is deliberately bounded: it indexes and presents local
files. It does not stream remote content, and it does not reimplement
Jellyfin's account and sync systems. See [`LIBRARY.md`](LIBRARY.md).

### G5 — Open and forkable
MIT license, no proprietary SDKs, no required cloud services, no telemetry by
default. Built on public standards (UPnP AV, Google Cast v2, AirPlay) and
`ffmpeg`.

### G6 — Runs on the user's own hardware
**Windows is the primary target.** The binary runs natively — not in a
container — because SSDP and mDNS multicast do not survive Docker's bridge
network on Docker Desktop for Windows, and multicast discovery is exactly how
Samsung TVs are found. macOS and Linux remain supported, but Windows-specific
behaviour is designed in rather than retrofitted. See
[`WINDOWS.md`](WINDOWS.md).

### G7 — Knows the quirks
The difference between "it usually works" and "it works" is knowing that
Samsung TVs ignore SSDP probes, that a locked transport needs a defensive
`Stop`, that a zero-length `HEAD` breaks playback, and that DTS is gone from
both brands. Those facts are compiled into a maintained compatibility corpus
rather than rediscovered per user.

### G8 — Subtitles that actually show up

Subtitles are not a "attach a file and hope" feature. There is no UPnP verb
for selecting a subtitle track, each vendor has its own non-standard
extension, and several device generations cannot display sidecar files at
all.

StreamCast's job is to **work out, per device and per protocol, the delivery
method that will actually display** — and to fall back to one that always
does. The order is: native track (Cast) → sidecar with the right headers →
remux with the subtitle embedded → burn-in. The user is told which one is
happening and why.

See [`SUBTITLES.md`](SUBTITLES.md).

### G9 — A defensible position in the ecosystem
Capable tools already exist — most notably `go2tv` (MIT), `anycast` (MIT), and
`dapple` (MIT). StreamCast's position is the intersection that is currently
empty: **permissively licensed, macOS-native, video-file-first, DLNA-first,
with tested Samsung and LG support.** See [`LANDSCAPE.md`](LANDSCAPE.md).

## 3. Non-goals

These are explicitly out of scope. They are listed so the boundary is clear and
so scope creep can be rejected with a citation.

| Non-goal | Why |
|---|---|
| Multi-user accounts with separate libraries, watch state, or parental controls | This is a single-user, self-hosted tool. Jellyfin does this properly; duplicating it adds enormous surface for little value. |
| Syncing watch state between devices or installations | Requires a server and an account — the same reason as above. |
| Streaming remote content (IPTV, live streams, YouTube) | This is still a *local* library. Casting a plain `http(s)://` URL to a device is in scope and cheap; building a remote-content pipeline is a separate product. |
| Subtitle downloading and matching | A real feature, but a separate subsystem: accounts, API keys, matching, legal grey areas. Local sidecar and embedded subtitles are fully supported. |
| Screen mirroring (Miracast/WFD, screen capture, live desktop) | Different product. Live streaming of a display is a separate technical domain from sending a file. |
| Live camera / webcam streaming to TV | Same reason. |
| DRM playback (Widevine, PlayReady) | Out of scope and legally fraught. StreamCast plays files the user already has. |
| Transcoding DRM content | Not applicable. |
| DRM/encrypted local media | Not applicable. |
| Streaming from the internet (YouTube, Netflix, live HLS) as a first-class feature | A separate domain (stream extraction, DRM, legal grey areas). Casting a plain `http(s)://` URL to a device is in scope and cheap; extracting streams from sites is not. |
| Native TV-side receiver app (Tizen app, webOS app) | StreamCast is a sender. TV-side apps are what we're avoiding. |
| AirPlay *audio* / RAOP | Audio-only AirPlay is a different protocol stack with pairing/crypto. Video-over-AirPlay is a much narrower surface. |
| Multi-room synchronized playback | Requires precise clock sync across renderers — a research-grade problem. |
| Account-based remote access over the internet | Security surface is enormous. LAN only for v1. |
| "Universal" support for every device imaginable | Generic ≠ universal. Cover DLNA broadly and Cast; make adding protocols easy. |
| Docker as the primary deployment | On Docker Desktop for Windows, multicast does not cross the bridge, and multicast discovery is exactly how Samsung TVs are found. Native binary is the recommended path. See [ADR-019](DECISIONS.md#adr-019-native-windows-binary-not-docker). |

## 4. Users

### Primary — "The library owner"
Has a Mac with a folder of movies and shows. Has a Samsung QLED and an LG C3 in
different rooms. Wants to pick a file and watch it on either. Will accept
ffmpeg being installed. Does not want to run a database-backed server.

### Secondary — "The technical tinkerer"
Runs Linux, wants a single static binary, wants a CLI, wants to script it, wants
to add a protocol.

### Tertiary — "The household sharer"
Wants to cast from a laptop in the same room. Uses the web UI.

## 5. Core user journeys

### J1 — Browse the library and cast to a TV (the 90% path)

```
1. User runs:  streamcast
2. StreamCast starts, scans the configured media roots, and opens the
   library: a poster grid of movies and series, with artwork, descriptions,
   genres, and IMDb links.
3. StreamCast discovers renderers on the LAN and lists them.
4. User picks an item (click a poster, or drag one onto a device).
5. StreamCast probes the file, asks the TV what it accepts, and decides:
       direct play  (copy bytes, TV decodes)
   or   transcode   (ffmpeg converts to something the TV accepts)
6. StreamCast serves the file over HTTP on the LAN and tells the TV the URL.
7. TV plays. StreamCast shows the seek bar and transport controls.
8. User pauses, seeks, or stops. StreamCast relays it to the TV.
9. Watch state and the resume position are remembered.
```

**Acceptance:** works with a Samsung Tizen TV (2015+) and an LG webOS TV
(2014+), from a Windows, macOS, or Linux host, for H.264/AAC and HEVC/AAC MP4
and MKV files, with seek. The library shows artwork and descriptions fetched
from TMDB and TVmaze.

### J1b — Cast a single file directly (the quick path)

```
streamcast cast "D:\Movies\Arrival (2016).mkv" --device "Living Room"
```

The library is the default experience, but a direct path is a first-class
alternative for someone who already knows what they want.

### J2 — Play an incompatible file

```
User picks film.mkv with DTS-HD audio on a Samsung TV.
StreamCast reports: "This TV cannot decode DTS-HD. Transcoding audio to AC-3."
User confirms. StreamCast transcodes on the fly (NVENC/QSV/AMF or
VideoToolbox for video if needed, native AAC/AC-3 for audio) and casts.
Video passes through untouched if the TV accepts the video codec.
```

**Acceptance:** the TV plays the file with audio. The user is told before and
during. No silent failure.

> The same applies to LG. DTS support there is per-model-year — absent on all
> 2020 models, restored on some 2023+ — so StreamCast assumes it is absent
> unless the device proves otherwise.

### J3 — Control playback

```
User presses space → pause. StreamCast sends SOAP Pause to AVTransport.
User drags the seek bar → StreamCast sends Seek with a time or byte range.
User stops → StreamCast sends Stop and tears down the server session.
```

**Acceptance:** TV state follows the remote within ~500 ms. If the TV's own
remote is used instead, StreamCast's UI reflects the change (polling +
GENA events where supported).

### J4 — Organise the catalog

```
User opens the Library tab. Movies and series are shown as a poster grid
with artwork, descriptions, genres, ratings, and IMDb links.

User right-clicks a title -> "Add to collection" -> creates "Friday night".
The collection appears in a Collections view, alongside the items.

User creates an auto-collection: "Sci-fi, last 5 years" -- evaluated live.
```

**Acceptance:** the user can create, rename, reorder, and delete
collections of movies and series; collections may contain items from any
library and an item may be in several. Auto-collections are saved filters.

### J5 — Search and filter

```
User types "arrival" in the search box. Results show the 2016 film and the
1997 one, with artwork. Typing an actor's name also surfaces films they
appear in.

The user filters by genre, year, resolution, and watched state.
```

**Acceptance:** search is fast (FTS5 over the local index) and also queries
TMDB for people.

### J6 — Resume watching

```
User stops a film halfway. Later, the "Continue watching" row shows it with
a progress bar. Clicking it resumes from that position.
```

**Acceptance:** the resume position survives a restart of StreamCast. Marking
an item watched is possible and reversible.

### J7 — Script it

```
streamcast devices --json
streamcast cast film.mkv --device "Living Room TV" --json
streamcast status --device "Living Room TV"
streamcast pause / play / seek 90 / stop
```

**Acceptance:** every CLI verb has a `--json` mode with a stable schema.

## 6. Functional requirements

Numbering is `FR-<area>-<n>`. "Must" = v1 release blocker.

### 6.1 Discovery — FR-DISC

| ID | Requirement |
|---|---|
| FR-DISC-1 | **Must** discover DLNA Media Renderers via SSDP `M-SEARCH` on `239.255.255.250:1900`. |
| FR-DISC-2 | **Must** passively listen for SSDP `NOTIFY` advertisements (`ssdp:alive` / `ssdp:byebye`) for the life of the process. Samsung TVs do not answer `M-SEARCH`; NOTIFY is the primary discovery path for them. |
| FR-DISC-3 | **Must** bind the SSDP socket and join the multicast group **per local interface**, and **must not swallow a socket-setup failure**. Discovery that silently fails to bind is the most likely cause of "it doesn't work". |
| FR-DISC-4 | **Must** fetch and parse each renderer's device description XML over HTTP and extract friendly name, manufacturer, model, UDN, and service endpoints (AVTransport, RenderingControl, ConnectionManager). Control URLs and ports must never be hardcoded — LG's are UUID-scoped and its DMR port varies by model. |
| FR-DISC-5 | **Must** discover Google Cast receivers via mDNS `_googlecast._tcp` for devices that support Cast but not (or in addition to) DLNA. |
| FR-DISC-6 | **Must** deduplicate devices that advertise under both DLNA and Cast, presenting them as one device with one preferred protocol plus alternates. |
| FR-DISC-7 | **Must** let the user select the network interface to use for discovery and for the media server, and default to the interface that owns the default route. |
| FR-DISC-8 | **Must** re-run discovery periodically (default 30 s) and expose a manual refresh. Because Samsung NOTIFY is periodic rather than instant, a Samsung TV may take minutes to appear after power-on; the UI must show a "searching" state rather than an empty list. |
| FR-DISC-9 | **Must** allow devices to be added manually by description URL or IP, for networks where multicast is blocked. |
| FR-DISC-10 | **Must** key devices by stable identity (UDN for DLNA, Cast device ID for Cast) — never by IP address, which changes and can differ between interfaces. |
| FR-DISC-11 | **Must** discover and serve over IPv4 only. See [ADR-015](DECISIONS.md#adr-015-ipv4-only-for-discovery-and-media-urls). |
| FR-DISC-12 | Should | detect and display a renderer's state (idle / playing / paused) when the protocol supports it. |
| FR-DISC-13 | Could | probe a guessed AVTransport control URL directly, so discovery works even when SSDP is entirely unavailable. |

### 6.2 Media server — FR-SRV

| ID | Requirement |
|---|---|
| FR-SRV-1 | **Must** serve local files over HTTP with correct `Content-Length`, `Content-Type`, and `Accept-Ranges: bytes` support. |
| FR-SRV-2 | **Must** honour HTTP `Range` requests, returning `206 Partial Content` with a correct `Content-Range` header. This is what enables the TV's seek bar. |
| FR-SRV-3 | **Must** support `HEAD` requests, returning the same headers as `GET` including the **real** `Content-Length` (never `0`). Samsung firmware probes the URL with HEAD before accepting `SetAVTransportURI`; a missing or zero-length HEAD response causes UPnP error 716 and a "cannot play" failure. |
| FR-SRV-4 | **Must** stream bytes to the client without buffering the whole file in memory. A 4 GB file must not be loaded into RAM. |
| FR-SRV-5 | **Must** serve over chunked transfer encoding when the content length is unknown (transcoding sessions). |
| FR-SRV-6 | **Must** bind the media server to the LAN interface the TV can actually reach, and advertise a URL using that interface's address. |
| FR-SRV-7 | **Must** include the DLNA request headers `transferMode.dlna.org: Streaming` and `contentFeatures.dlna.org` with a correct profile. |
| FR-SRV-8 | **Must** expose each cast session under a unique, unguessable path. |
| FR-SRV-9 | **Must** enforce a per-session allowlist: only files explicitly registered for that session are reachable. No directory traversal, no arbitrary path serving. Resources are addressed by **opaque ID**, never by filename, so that Windows path separators, UNC paths, reserved device names, and URL-encoding issues cannot arise. See [ADR-021](DECISIONS.md#adr-021-resource-urls-use-opaque-ids-never-filenames). |
| FR-SRV-10 | **Must** tear down session routes when the session ends, so the URL stops working. |
| FR-SRV-11 | Should | support HTTP `If-Range` and `ETag`/`Last-Modified` so the TV's caching heuristics work correctly. |
| FR-SRV-12 | Should | emit the `CaptionInfo.sec` HTTP header when a sidecar subtitle is attached, for Samsung compatibility. |
| FR-SRV-13 | Must | stop serving and terminate any ffmpeg child process when the session is stopped or the app exits. |

### 6.3 Protocol adapters — FR-PROTO

| ID | Requirement |
|---|---|
| FR-PROTO-1 | **Must** implement a DLNA/UPnP AV control point: `SetAVTransportURI`, `Play`, `Pause`, `Stop`, `Seek`, `GetPositionInfo`, `GetTransportInfo`, `GetCurrentTransportActions`, `GetVolume`, `SetVolume`, `SetMute`. |
| FR-PROTO-2 | **Must** construct and send `DIDL-Lite` metadata with `dc:title`, `upnp:class`, and a `res` element carrying the correct `protocolInfo`. |
| FR-PROTO-3 | **Must** query `ConnectionManager.GetProtocolInfo` to learn the renderer's advertised `Sink` capabilities before deciding on a delivery mode. |
| FR-PROTO-4 | **Must** implement a Google Cast v2 sender: TLS on port 8009, protobuf framing (4-byte big-endian length prefix), and the connection / heartbeat / receiver / media namespaces. |
| FR-PROTO-5 | **Must** launch the Default Media Receiver (appId `CC1AD845`) and handle the `RECEIVER_STATUS` handshake to obtain a `transportId`. |
| FR-PROTO-6 | **Must** issue `PING` every 5 s and handle `PONG`. |
| FR-PROTO-7 | **Must** implement media commands over Cast: `LOAD`, `PLAY`, `PAUSE`, `STOP`, `SEEK`, `GET_STATUS`. |
| FR-PROTO-8 | **Must** send a defensive `Stop` before every `SetAVTransportURI`, tolerating a benign SOAP fault on the `Stop`. A renderer left in a locked state by the user stopping playback with the TV's own remote answers 705 permanently, and every later cast fails. |
| FR-PROTO-9 | **Must** on a 705 response send `Stop` and retry once; if it persists, report clearly that the TV's DLNA player is stuck and the user should exit the TV's media player or restart the TV. |
| FR-PROTO-10 | **Must** implement a compatibility fallback chain for `SetAVTransportURI`: DIDL-Lite with a specific profile → generic `video/mpeg` profile → empty metadata. Some renderers reject one form and accept another. |
| FR-PROTO-11 | **Must** verify playback actually started after `SetAVTransportURI`, by polling `GetTransportInfo` and by watching the media server for the renderer's first request. "No SOAP error" is not "playing". |
| FR-PROTO-12 | **Must** detect the renderer's on-screen approval prompt: poll `GetTransportInfo` with a 40–60 s budget, send `Play` **once** (never spam it), and tell the user to accept on the TV. LG does not prompt for DLNA pushes, so this wait applies to Samsung only. |
| FR-PROTO-13 | **Must** correctly XML-escape DIDL-Lite when embedding it in the SOAP body. |
| FR-PROTO-14 | Must | define a `ProtocolAdapter` interface so a new protocol can be added without touching the core. |
| FR-PROTO-15 | Should | support GENA event subscription (`LastChange`) to receive transport state changes instead of polling. |
| FR-PROTO-16 | Should | support AirPlay video (mDNS `_airplay._tcp` discovery + a minimal video playback handshake). |
| FR-PROTO-17 | Could | support DIAL (Roku, Google TV) and Roku ECP. |

### 6.3a Subtitles — FR-SUB

See [`SUBTITLES.md`](SUBTITLES.md) for the full design.

| ID | Requirement |
|---|---|
| FR-SUB-1 | **Must** discover sidecar subtitle files next to the media (`basename.srt`, `basename.en.srt`, `basename.pt-BR.srt`, `basename.en.forced.srt`) and associate them with the correct media item. |
| FR-SUB-2 | **Must** list the **embedded** subtitle tracks of a media file, with their language, title, and codec, and let the user select one. |
| FR-SUB-3 | **Must** support SubRip (`.srt`) and WebVTT (`.vtt`) as native inputs, and convert ASS/SSA, MicroDVD, TTML, and PJS via ffmpeg. |
| FR-SUB-4 | **Must** handle non-UTF-8 sidecar files (Latin-1, Windows-1252) and always serve UTF-8. |
| FR-SUB-5 | **Must** deliver subtitles to **Google Cast** as a WebVTT track with `trackContentType: "text/vtt"`, the correct `activeTrackIds`, and **CORS headers** on the subtitle resource. |
| FR-SUB-6 | **Must** deliver subtitles over **DLNA** using a subtitle `<res>` element with `protocolInfo` of `text/srt` (or `application/x-srt`), **and** Samsung's non-standard `sec:CaptionInfoEx` element with the `sec` namespace declared. |
| FR-SUB-7 | **Must** serve the subtitle resource with `Content-Type`, a **correct non-zero `Content-Length`**, `Accept-Ranges: bytes`, and the `CaptionInfo.sec` response header. The response must **not** be chunked. |
| FR-SUB-8 | **Must** send a `User-Agent` containing `SEC_` on subtitle requests — some Samsung renderers branch on it. |
| FR-SUB-9 | **Must** offer a **remux that embeds the subtitle into the container** as the default DLNA strategy. It is fast, lossless, and works on far more TVs than sidecar delivery. |
| FR-SUB-10 | **Must** offer **burn-in** as the universal fallback, rendering the subtitle into the video. |
| FR-SUB-11 | **Must** never burn in when a remux will work. The decision tree is: native track → sidecar → embedded remux → burn-in. |
| FR-SUB-12 | **Must** report the chosen delivery mode and the reason for it in the plan shown to the user before playback. |
| FR-SUB-13 | **Must** support a user-adjustable subtitle **offset** (±0.5 s steps), applied when the subtitle is prepared so it works for sidecar delivery too. |
| FR-SUB-14 | **Must** handle the Windows path-escaping problem in the `subtitles` filter — a path containing `:` or `\` must be escaped or, preferably, staged at a simple ASCII path. |
| FR-SUB-15 | **Must** verify a usable font exists before a burn-in, and report clearly when none is available. |
| FR-SUB-16 | **Must** cache burn-in results, keyed by source, subtitle content hash, style, and encoder. |
| FR-SUB-17 | **Must** let the user change the subtitle track during playback. On Cast this is instant; on DLNA it restarts playback at the current position. |
| FR-SUB-18 | Must | support image-based subtitles (PGS, VobSub) via burn-in, since they cannot be muxed as text. |
| FR-SUB-19 | Could | download subtitles from an online provider. Deferred; the schema is ready. |
| FR-SUB-20 | **Must** offer a **styled overlay** mode: StreamCast composites the subtitle layer into a live video stream using the user's font, size, and colour settings, because a DLNA renderer draws subtitles with its own styling and offers no protocol-level control over it. |
| FR-SUB-21 | **Must** default to native rendering (fast, no re-encode) and treat styled overlay as an explicit opt-in, stating its cost before the cast starts. |
| FR-SUB-22 | **Must** carry the style settings in the cast request, not as a global preference, so different casts can be styled differently. |
| FR-SUB-23 | **Must** apply the style as libass `force_style` overrides, with colours stored as `0xAARRGGBB`. |
| FR-SUB-24 | **Must** verify a usable font is available before rendering a styled overlay, and report clearly when none is. |
| FR-SUB-25 | Must | support a per-language style override. |
| FR-SUB-26 | Must | provide a live preview of the style in the admin UI. |

### 6.4 Capability negotiation and transcoding — FR-TRANS

| ID | Requirement |
|---|---|
| FR-TRANS-1 | **Must** probe the source file with `ffprobe` and record container, video codec, audio codec, resolution, bitrate, and subtitle tracks. |
| FR-TRANS-2 | **Must** determine the target's effective capabilities from (a) the renderer's advertised `Sink` protocolInfo — treated as **advisory only**, since renderers routinely mislist formats — and (b) a built-in device-profile table for known brands and model years. |
| FR-TRANS-3 | **Must** classify a delivery mode: **Direct**, **Remux**, **Transcode**, or **Unsupported**, and show it to the user before playback starts. |
| FR-TRANS-4 | **Must** prefer Direct. Only remux when the container is the problem; only transcode when a codec is the problem. Video bitstreams must not be re-encoded when the TV accepts the video codec. |
| FR-TRANS-5 | **Must** treat DTS/DTS-HD/DTS:X as **unsupported by default on both Samsung and LG**, and transcode it to AC-3 unless there is positive per-device evidence otherwise. LG's DTS support is per-model-year (absent on all 2020 models, restored on some 2023+), and Samsung has had none since ~2017/18. |
| FR-TRANS-6 | **Must** use hardware encoding when available: NVENC → QSV → AMF on **Windows**, `h264_videotoolbox`/`hevc_videotoolbox` on macOS, with a `libx264`/`libx265` software fallback. A hardware encoder that fails at runtime must fall back rather than abort the cast. |
| FR-TRANS-7 | **Must** never transcode video when only the audio track is unsupported — re-encode audio only and copy the video stream. |
| FR-TRANS-8 | **Must** serve a transcoded stream with an unknown content length via chunked encoding, and support seeking by restarting the transcode at the target offset. |
| FR-TRANS-9 | **Must** treat UPnP error 701 (transition not available) during Seek as "seek not supported in this mode", and fall back gracefully rather than erroring out. |
| FR-TRANS-10 | **Must** terminate ffmpeg cleanly on stop, seek, and app exit. |
| FR-TRANS-11 | **Must** return the real file size in the `Content-Length` header of a `HEAD` response. A zero length is a known cause of Samsung TVs reporting "cannot play" on a file that otherwise works. |
| FR-TRANS-12 | Should | support external sidecar subtitles (`.srt`, `.vtt`) by burning them in, since DLNA renderers generally cannot display external subtitles. |
| FR-TRANS-13 | Should | support embedded subtitle track selection. |
| FR-TRANS-14 | Should | detect Dolby Vision Profile 5 (no HDR10 fallback) and offer an HDR→SDR tone-map transcode. |
| FR-TRANS-15 | Should | cache remuxed output to disk keyed by source hash + target profile, so a repeat cast does not redo work. |
| FR-TRANS-16 | Could | support a "convert once, cache, then cast as Direct" workflow for files needing transcode. |

### 6.5 Playback control and state — FR-CTRL

| ID | Requirement |
|---|---|
| FR-CTRL-1 | **Must** expose Play, Pause, Stop, Seek, Volume up/down, and Mute. |
| FR-CTRL-2 | **Must** poll the renderer's transport state at a configurable interval (default 2 s) and reflect it in the UI. |
| FR-CTRL-3 | **Must** reflect state changes made by the TV's own remote. |
| FR-CTRL-4 | **Must** show a progress bar with position and duration. |
| FR-CTRL-5 | **Must** stop cleanly when the media ends, and free the session resources. |
| FR-CTRL-6 | Should | restore the last playback position when re-casting the same file. |
| FR-CTRL-7 | Should | expose a queue of upcoming items. |
| FR-CTRL-8 | Could | support playback speed control where the renderer supports it. |

### 6.6 User interface — FR-UI

| ID | Requirement |
|---|---|
| FR-UI-1 | **Must** ship a CLI with all core verbs (devices, cast, status, play, pause, seek, stop, volume, serve, scan). |
| FR-UI-2 | **Must** ship a local web UI served by the app, reachable from the host and (opt-in) the LAN. |
| FR-UI-3 | **Must** support drag-and-drop of a file into the web UI to cast it. |
| FR-UI-4 | **Must** show connected devices, the active session, and transport controls in the web UI. |
| FR-UI-5 | **Must** show the decided delivery mode (Direct / Remux / Transcode) and the reason for it. |
| FR-UI-6 | **Must** be usable from a phone browser (responsive layout, touch-friendly controls). |
| FR-UI-7 | **Must** be keyboard-accessible, with visible focus, and meet WCAG 2.2 AA for contrast and target size. |
| FR-UI-8 | **Must** support `prefers-reduced-motion`. |
| FR-UI-9 | Should | remember the last-used device and pre-select it. |
| FR-UI-10 | Should | provide a system tray / menu bar presence on macOS. |
| FR-UI-11 | Could | ship a native desktop shell (Tauri/Electron) around the web UI. |

### 6.5a Media Server (DMS) — FR-DMS

The user browses the catalogue **from the TV**. See
[ADR-027](DECISIONS.md#adr-027-streamcast-is-a-media-server-dms-as-well-as-a-media-renderer-client).

| ID | Requirement |
|---|---|
| FR-DMS-1 | **Must** implement a UPnP `ContentDirectory:1` service so a TV can browse the catalogue using its own menus and remote. |
| FR-DMS-2 | **Must** publish libraries, folders, series, seasons, episodes, and movies as `object.container` and `object.item.videoItem` objects with correct `upnp:class` values. |
| FR-DMS-3 | **Must** serve the same catalogue the web UI shows — one source of truth. |
| FR-DMS-4 | **Must** include `dc:title`, `upnp:genre`, `upnp:albumArtURI`, and `res` elements carrying `duration`, `size`, and `protocolInfo`. |
| FR-DMS-5 | **Must** resolve a browsed item to a playable media URL served by the same media server the renderer client uses. |
| FR-DMS-6 | **Must** expose artwork so the TV renders poster art in its own menu. |
| FR-DMS-7 | **Must** support `Browse` metadata filtering and sorting, so the TV's A–Z menus work. |
| FR-DMS-8 | **Must** publish `ContentDirectory` change notifications, so a rescan is reflected without restarting StreamCast. |
| FR-DMS-9 | **Must** publish a root device description and the SCPDs the services need. |
| FR-DMS-10 | Must | allow the catalogue published to the TV to be restricted independently of the admin UI. |

### 6.6a Library, metadata, and catalog — FR-LIB

See [`LIBRARY.md`](LIBRARY.md) for the full design.

| ID | Requirement |
|---|---|
| FR-LIB-1 | **Must** scan the configured media roots, classify every video file as a movie, an episode, or an unknown, and **never silently drop a file**. |
| FR-LIB-2 | **Must** detect series, seasons, and episodes from the directory structure and filename patterns (`S01E02`, `S01.E02`, `Season 1`, numeric season folders, `Specials`). |
| FR-LIB-3 | **Must** maintain a local **SQLite** index of the library, with schema migrations applied automatically. |
| FR-LIB-4 | **Must** support incremental rescans: an unchanged file (same size and mtime) is not re-probed. |
| FR-LIB-5 | **Must** fetch metadata from **TMDB** (movies, series, seasons, episodes, people) and **TVmaze** (series, episodes, cast, images), with the provider configurable per media type. |
| FR-LIB-6 | **Must** work with **no TMDB API key**: TV still matches via TVmaze, and movies fall back to filename-derived metadata. The app must never refuse to start. |
| FR-LIB-7 | **Must** store the user's TMDB key locally and never transmit it anywhere except TMDB. StreamCast must not ship a shared key. |
| FR-LIB-8 | **Must** match files to entries by cleaning the filename and scoring candidates, using the year as the primary disambiguator. |
| FR-LIB-9 | **Must** let the user **change a match manually**, and the manual choice must override the automatic one permanently. |
| FR-LIB-10 | **Must** fetch, cache, and serve artwork locally (posters, fanart, episode stills), with a bounded cache and a generated placeholder for missing images. |
| FR-LIB-11 | **Must** display the TMDB logo and the notice *"This product uses the TMDB API but is not endorsed or certified by TMDB."* prominently, and the equivalent TVmaze notice. This is a licence condition, not a nicety. |
| FR-LIB-12 | **Must** support **collections**: user-defined groupings of movies and series, with create, rename, reorder, and delete. An item may be in several collections. |
| FR-LIB-13 | **Must** support **auto-collections** — saved filters evaluated at browse time. |
| FR-LIB-14 | **Must** store **watched state** and **resume positions**, surviving a restart. Resume positions must update during playback and be throttled. |
| FR-LIB-15 | **Must** provide full-text search over the local index (SQLite FTS5), and also query TMDB for people when the query looks like a name. |
| FR-LIB-16 | **Must** support filtering and sorting by title, year, genre, resolution, added date, and watched state. |
| FR-LIB-17 | **Must** work **fully offline** once indexed: the catalog is browsable, searchable, and playable with no network. Metadata matching queues and retries with backoff. |
| FR-LIB-18 | **Must** rate-limit metadata requests per provider (TMDB ~40 req/s, TVmaze 2 req/s) and honour `Retry-After` on `429`. |
| FR-LIB-19 | **Must** run the scan and the metadata matching in background workers; the UI must stay responsive and show progress. |
| FR-LIB-20 | **Must** mark an item whose file has disappeared as *missing* rather than deleting it. |
| FR-LIB-21 | Should | detect multi-version movies (alternate files for one title) and present them as versions of one item. |
| FR-LIB-22 | Should | detect multi-part movies and play them in sequence. |
| FR-LIB-23 | Should | show missing episodes in a series, so the user knows what to fetch. |
| FR-LIB-24 | Could | import watch state from Jellyfin or Plex via their export APIs. |

### 6.7 Configuration and platform — FR-CFG

| ID | Requirement |
|---|---|
| FR-CFG-1 | **Must** read configuration from a file (YAML or TOML) and from environment variables. |
| FR-CFG-2 | **Must** provide sensible defaults so that `streamcast` with no configuration does something useful immediately. |
| FR-CFG-3 | **Must** run on **Windows** (the primary target), macOS, and Linux. Windows is a first-class target, not a port — see [`WINDOWS.md`](WINDOWS.md) and [ADR-020](DECISIONS.md#adr-020-windows-is-the-primary-platform-not-just-a-port). |
| FR-CFG-4 | **Must** require only `ffmpeg`/`ffprobe` as an external runtime dependency (installed separately, detected at startup, with a clear error if missing). |
| FR-CFG-5 | **Must** ship as a single static binary per platform (Go and Rust both allow this). |
| FR-CFG-6 | Should | detect the LAN IP and offer a `--host` override for multi-homed machines. |
| FR-CFG-7 | Should | support a `--port` for the media server and web UI. On Windows this must default to a **fixed, documented port** so the firewall rule can be written once. |
| FR-CFG-8 | Could | install as a system service / launch agent. On Windows this means a Windows Service that starts at boot. |
| FR-CFG-9 | **Must** provide a `streamcast doctor` command that preflights the environment — ffmpeg, encoders, network profile, SSDP service conflict, firewall rule, and LAN reachability — and prints copy-pasteable fixes. |
| FR-CFG-10 | **Must** handle Windows paths correctly: drive letters, UNC paths (`\\NAS\share`), reserved device names, long paths, and case-insensitivity. |
| FR-CFG-11 | **Must** report a Windows file-sharing violation (a file open in another program) as a distinct, actionable error rather than a generic I/O failure. |
| FR-CFG-12 | **Must** require **no administrator privileges** for normal operation. Firewall and service setup are one-time steps the doctor reports, not steps the app performs silently. |
| FR-CFG-13 | Should | support running as a Windows Service with a least-privilege account. |
| FR-CFG-14 | Could | ship a Docker image. **Caveat:** on Docker Desktop for Windows, multicast discovery does not cross the bridge — manual device entry is required. See [ADR-019](DECISIONS.md#adr-019-native-windows-binary-not-docker). |

### 6.8 Privacy and telemetry — FR-PRIV

| ID | Requirement |
|---|---|
| FR-PRIV-1 | **Must** perform no telemetry. No analytics, no crash reporting, no phone-home of any kind. |
| FR-PRIV-2 | **Must** not require an account or sign-in. A TMDB API key is optional — without it the app still works, with reduced metadata coverage. |
| FR-PRIV-3 | **Must** only contact TMDB and TVmaze for metadata, and only when the metadata provider is enabled. No other outbound requests during normal operation. |
| FR-PRIV-4 | **Must** keep all state local to the machine: the index, the artwork cache, the transcode cache, and watch state. |
| FR-PRIV-5 | **Must** never send file paths, filenames, or watch history to TMDB or TVmaze. Only the cleaned title and the year are sent as a search query — the minimum needed to find a match. |
| FR-PRIV-6 | Should | allow optional, explicitly-disabled-by-default anonymous crash reports. |

## 7. Non-functional requirements

| ID | Requirement |
|---|---|
| NFR-1 | Cast-to-playback latency from command ≤ 3 s for a direct-play file (excluding ffmpeg probe time, which is cached). |
| NFR-2 | The app must idle at < 1% CPU with no active session. |
| NFR-3 | Memory usage must be bounded and independent of file size (streaming, never buffering). |
| NFR-4 | Sustained direct-play throughput ≥ 200 Mbps on gigabit LAN, so 4K remux is not throttled by the server. |
| NFR-5 | The web UI must render in < 1 s on a mid-range phone over Wi-Fi. |
| NFR-6 | All protocol code must be covered by unit tests against captured/simulated device responses. |
| NFR-7 | The project must build reproducibly from source in CI on macOS, Linux, and Windows. |
| NFR-8 | Zero runtime Go/Rust dependencies outside the standard library, except `ffmpeg`/`ffprobe` invoked as an external process. |
| NFR-9 | Graceful degradation: an unsupported protocol or a failed device must never crash the app or block other devices. |
| NFR-10 | The binary must be ≤ 30 MB per platform. |

## 8. Device support matrix (target)

| Brand | Platform | Model years | Protocol | Confidence |
|---|---|---|---|---|
| Samsung | Tizen | 2015+ | DLNA DMR | High |
| Samsung | Tizen | 2016+ | DLNA DMR + legacy AllShare (HTTP) | High |
| Samsung | Tizen | 2024+ (some) | Google Cast (update) | Medium |
| Samsung | Tizen | 2026+ | Google Cast (native) | Medium |
| Samsung | Legacy (2014) | 2014 | Samsung Legacy WebSocket API (port 8001) | Medium — optional |
| LG | webOS | 2014+ | DLNA DMR | High |
| LG | webOS | 2018+ | AirPlay 2 (video) | Medium |
| LG | webOS | 2022-23 | Google Cast (via firmware) | Medium |
| LG | webOS | 2024+ | Google Cast (native) | Medium |
| LG | webOS | 2014+ | LG netCast / SSAP (remote API) | Medium — optional |
| Any | Chromecast / Google TV | — | Google Cast v2 | High |
| Any | AirPlay receiver | — | AirPlay video | Medium |

See [`DEVICE-COMPATIBILITY.md`](DEVICE-COMPATIBILITY.md) for the detailed
capability matrices.

### 8.1 Host platform support

| Host | Status | Notes |
|---|---|---|
| **Windows** | **Primary** | Native binary. See [`WINDOWS.md`](WINDOWS.md). Hardware encoding via NVENC / QSV / AMF. |
| macOS | Supported | VideoToolbox hardware encoding. |
| Linux | Supported | NVENC / QSV / VAAPI. Docker works here with `network_mode: host`. |

**A note on the sender's own network:** Samsung TVs reject connections from
other subnets and VLANs entirely, and this is not fixable by relaying SSDP.
StreamCast and the TV must be on the same subnet. This is normal for a home
network but worth documenting.

## 9. Success criteria

The project is done when:

1. A user on macOS can cast any folder of H.264/HEVC MP4 or MKV files to a
   Samsung and an LG TV and have them play with a working seek bar.
2. A file with an unsupported audio codec plays via on-the-fly audio-only
   transcode, without the user needing to know why it was needed.
3. Both the CLI and the web UI are usable without reading documentation.
4. A contributor can add a new protocol adapter by implementing one interface.
5. The project is MIT-licensed with no copyleft dependencies in the core.

## 10. Risks

| Risk | Impact | Mitigation |
|---|---|---|
| Renderer quirks are endless and undocumented | High | Treat protocol behaviour as data, not code: device-profile tables, a fallback chain for every call, and a bug-report template that captures the exact SOAP traffic. |
| DLNA is a dying standard | Medium | It's already dying and yet still the most universal TV casting protocol. Adding Cast and AirPlay hedges the bet. |
| "Just a sender" is too small to be interesting | Medium | The interesting parts are real: codec negotiation, hardware transcode, multi-protocol device identity, and range-correct streaming. |
| Transcoding scope explodes | Medium | Hard rule: never re-encode video when the TV accepts the video codec. Enforce with a test. |
| VideoToolbox-only behaviour on macOS limits other platforms | Low | Abstract the encoder behind an interface; VideoToolbox is the fast path, libx264/libx265 the portable path. |
| TVs are on a different subnet / multicast blocked | Medium | Manual device entry by IP; unicast SSDP fallback. |
| Google Cast protocol could change or be blocked | Low | Cast is an optional adapter; DLNA is the baseline. |

## 11. Out of scope for v1 — explicitly

- Native Tizen / webOS receiver applications.
- Transcoding to DRM-protected formats.
- Internet-hosted media libraries with remote access.
- Multi-user accounts and per-user libraries.
- Live camera or screen streams.
- Synchronized multi-room playback.
