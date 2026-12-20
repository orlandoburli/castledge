# StreamCast — Architecture

**Status:** Draft for review.

---

## 1. Design principles

1. **The TV pulls. Always.** Every protocol in scope works the same way: the
   renderer is given a URL and fetches the bytes itself. StreamCast is a
   *server* that also acts as a *control point*. There is no push path to
   maintain. This single constraint shapes the entire architecture.

2. **Adapters are isolated.** Protocol quirks are endemic. Each protocol lives
   behind an interface with no knowledge of the others, so a Samsung quirk can
   never break a Cast session.

3. **Capabilities are data.** What a TV can decode is a table, not code. Device
   profiles are declarative and user-overridable.

4. **Never buffer a file.** A 4 GB file and a 4 MB file must cost the same
   memory. This is a correctness requirement, not an optimisation.

5. **Degrade, don't fail.** A renderer that rejects one metadata form gets
   another. A device that errors is isolated and reported; the app keeps
   working.

6. **No hidden state.** No database, no daemon requirement, no background
   service. Run it, use it, stop it.

7. **Native Windows first.** Windows is the primary deployment target. The
   binary runs natively — not in a container — because SSDP and mDNS
   multicast do not survive Docker's bridge network on Docker Desktop for
   Windows. See [`WINDOWS.md`](WINDOWS.md).

8. **Open URLs, not paths.** The media server addresses resources by opaque
   ID (`/m/<token>/<id>`), never by filename. This sidesteps URL encoding,
   Windows path separators, UNC paths, reserved device names, and traversal
   bugs in one decision.

## 2. System overview

```
┌──────────────────────────────────────────────────────────────────────┐
│                           StreamCast host process                     │
│                                                                      │
│  ┌────────────┐   ┌──────────────┐   ┌────────────────────────────┐  │
│  │   Web UI   │   │     CLI      │   │   Local HTTP API           │  │
│  │ (SPA/SSR)  │   │  (cobra-ish) │   │  (REST + SSE events)       │  │
│  └─────┬──────┘   └──────┬───────┘   └──────────┬─────────────────┘  │
│        │                 │                      │                    │
│        └─────────────────┴──────────┬───────────┘                    │
│                                     │                                │
│                            ┌────────▼─────────┐                      │
│                            │   Session Manager│  device registry,    │
│                            │                  │  active session      │
│                            └────────┬─────────┘                      │
│                                     │                                │
│         ┌───────────────────────────┼───────────────────────────┐    │
│         │                           │                           │    │
│  ┌──────▼──────┐            ┌───────▼────────┐          ┌───────▼─────┐│
│  │  Discovery  │            │  Capability    │          │   Protocol  ││
│  │  SSDP/mDNS  │            │  Negotiator    │          │  Adapters   ││
│  │             │            │  ffprobe +     │          │             ││
│  │             │            │  device table  │          │ ┌─────────┐ ││
│  └─────────────┘            └───────┬────────┘          │ │ DLNA    │ ││
│                                     │                   │ ├─────────┤ ││
│  ┌─────────────┐            ┌───────▼────────┐          │ │ Cast    │ ││
│  │ Media Server│◄───────────┤  Transcode     │          │ ├─────────┤ ││
│  │  HTTP +     │            │  Pipeline      │          │ │ AirPlay │ ││
│  │  Range      │            │  ffmpeg        │          │ └─────────┘ ││
│  └──────▲──────┘            └───────▲────────┘          └─────────────┘│
│         │                           │                                │
│  ┌──────┴───────────────────────────┴──────────────────────────┐     │
│  │  Library                                                   │     │
│  │   scanner → index (SQLite) → metadata → artwork             │     │
│  │   libraries · collections · watch state · search            │     │
│  └─────────────────────────────────────────────────────────────┘     │
└──────────────────────────────────────────────────────────────────────┘
            │                                              │
            │  HTTP GET (Range)                           │  SOAP / TLS
            ▼                                              ▼
     ┌────────────────────────────────────────────────────────────┐
     │                    Samsung / LG TV (DMR)                   │
     └────────────────────────────────────────────────────────────┘
```

## 3. Module breakdown

### 3.1 `discovery`

**Responsibility:** find renderers on the LAN and keep the registry fresh.

| Component | Detail |
|---|---|
| `ssdp` | UDP M-SEARCH to `239.255.255.250:1900` for `upnp:rootdevice`, `urn:schemas-upnp-org:device:MediaRenderer:1`, `ssdp:all`. Handles `MX` randomisation, response dedup by USN, and NOTIFY (`ssdp:alive` / `ssdp:byebye`). |
| `mdns` | mDNS browser for `_googlecast._tcp` (Cast) and `_airplay._tcp` (AirPlay). |
| `description` | Fetch and parse device description XML; extract `UDN`, `friendlyName`, `manufacturer`, `modelName`, `iconList`, and the `AVTransport` / `RenderingControl` / `ConnectionManager` service control URLs + SCPDs. |
| `registry` | The device registry. Merges results from all discovery sources into `Device` records keyed by stable identity. Owns device state (idle / playing / paused), last-seen timestamps, and favourite/user-aliased names. |

**Key design decision:** identity is the UDN for DLNA and the Cast device ID
for Cast. A device that answers to both is merged into one `Device` with a
primary adapter and a list of alternates. Never key by IP.

#### 3.1.1 Platform-specific socket behaviour

The SSDP socket is the most platform-sensitive part of the codebase.

| Platform | Behaviour | Requirement |
|---|---|---|
| **Windows** | Multicast datagrams are delivered to **every** socket bound to the group+port on the same interface — better than Linux, where only one socket receives each datagram. | Set `SO_REUSEADDR` before `bind()`. Bind to the **specific interface address**, not the wildcard, to avoid conflicting with the Windows SSDP Discovery Service. |
| **Windows** | The built-in *SSDP Discovery* service binds UDP 1900 and **drains** NOTIFY messages. | Detect the conflict at startup and print the exact remediation command. |
| **Linux** | Only one socket per (group, port) receives a given datagram. | `SO_REUSEPORT` is required for a second listener. |
| **macOS** | `SO_REUSEPORT` required for multiple listeners. | |

These differences are why the socket code lives behind a small platform
interface rather than being written inline. See
[`WINDOWS.md` §2](WINDOWS.md#2-discovery-on-windows) and
[ADR-019](DECISIONS.md#adr-019-native-windows-binary-not-docker).

### 3.2 `protocol` (adapters)

**Responsibility:** translate intents into protocol operations.

```go
// ProtocolAdapter is the seam. Everything above this line is protocol-agnostic.
type ProtocolAdapter interface {
    Kind() ProtocolKind                    // "dlna", "cast", "airplay"
    Describe() DeviceDescription            // what this adapter knows about the device
    Capabilities() Capabilities             // codecs/containers the device accepts
    Cast(ctx, CastRequest) (Session, error) // begin playback
    Pause(ctx) error
    Play(ctx) error
    Stop(ctx) error
    Seek(ctx, target SeekTarget) error
    Volume(ctx, level int) error
    Mute(ctx, on bool) error
    State(ctx) (PlaybackState, error)       // poll
    Close() error
}
```

**`dlna`** — UPnP AV control point. SOAP over HTTP to the renderer's control
URL. Handles the fallback chain, error 705 retries, and the acceptance wait.
**`cast`** — Google Cast v2. TLS 8009, protobuf framing, four namespaces.
**`airplay`** — minimal video playback handshake over mDNS-discovered endpoint.

Each adapter owns its own quirks. No quirk leaks upward.

### 3.3 `media` (server)

**Responsibility:** serve bytes to the renderer.

| Component | Detail |
|---|---|
| `server` | HTTP server with per-session routes. |
| `routes` | `/{sessionToken}/{resourceId}` — a 128-bit unguessable token per session; only explicitly registered resources resolve under it. |
| `ranges` | RFC 7233 range parsing, `206` responses, `Content-Range`, `Accept-Ranges: bytes`, `If-Range`. |
| `source` | A `Source` is either a `FileSource` (local path, streamed) or a `ProcessSource` (an ffmpeg pipe). Both satisfy the same interface: `Open(ctx, offset) (io.ReadCloser, size int64, err error)`. |
| `headers` | Sets `Content-Type`, `Accept-Ranges`, `transferMode.dlna.org`, `contentFeatures.dlna.org`, and optionally `CaptionInfo.sec`. |
| `sessions` | Session lifecycle: create, register resources, tear down, and guarantee ffmpeg process cleanup. |

**Streaming guarantee:** `FileSource` opens the file and seeks to the requested
offset. It never reads the whole file. `ProcessSource` pipes ffmpeg stdout
directly to the socket. Neither ever materialises the full asset in memory.

### 3.4 `capability` (negotiation)

**Responsibility:** answer "can this device play this file, and how?"

```
SourceProbe (ffprobe)  ─┐
                         ├─► Negotiator ─► DeliveryPlan
DeviceProfile (table)  ─┘
```

`SourceProbe` yields container, video codec + profile + level + resolution +
bitrate, audio codec + channels + sample rate, and subtitle tracks.

`DeviceProfile` is a declarative table keyed by manufacturer + model-year range,
merged with what the device *advertises* (the renderer's `Sink` protocolInfo).
Advertised capability is authoritative when present; the table fills the gaps.

`DeliveryPlan` is one of:

| Mode | Meaning | Cost |
|---|---|---|
| `Direct` | Serve the file byte-for-byte. The TV decodes everything. | Zero CPU |
| `Remux` | Re-container without re-encoding (e.g. MKV→MP4, or audio track swap). | Low CPU, one pass |
| `Transcode` | Re-encode video and/or audio. | High CPU |
| `Unsupported` | Cannot be made to work. Tell the user why. | — |

`DeliveryPlan` is computed *before* playback and shown to the user. The rules:

- If the container is acceptable and every track is decodable → `Direct`.
- Else if only the container is wrong → `Remux`.
- Else if the video codec is wrong but audio is fine → transcode video only.
- Else if only audio is wrong → transcode audio only, copy video. **Never
  re-encode video when the TV accepts the video codec.** (Enforced by test
  NFR-6.)

### 3.5 `transcode` (pipeline)

**Responsibility:** produce a stream the TV can decode.

Wraps `ffmpeg` as an external process. Never via a shell — always an argument
vector — to avoid injection and quoting bugs.

**Encoder selection:**

| Platform | Video encoder | Notes |
|---|---|---|
| macOS (Apple silicon) | `h264_videotoolbox` / `hevc_videotoolbox` | Hardware. `-q:v 50–70`, or `-b:v` on Intel. |
| macOS (Intel) | `h264_videotoolbox` (H.264) | HEVC only on 2017+ Intel. |
| Linux + NVIDIA | `h264_nvenc` / `hevc_nvenc` | |
| Linux + Intel | `h264_qsv` / `hevc_qsv` | |
| Linux + AMD | `h264_vaapi` / `hevc_vaapi` | |
| Any | `libx264` / `libx265` | Portable fallback. `libx265` for quality; `libx264` for compatibility. |

**Audio encoder selection:** `aac` (universal), `ac3` (Samsung-friendly),
`eac3` (Dolby Digital Plus). Never re-encode video for an audio-only problem.

**Seeking in a transcoded stream:** ffmpeg is restarted with `-ss <target>`
before `-i` (fast input seek), so the stream begins at the requested position.

**Colour/HDR:** `scale_vt` for hardware scaling + tone mapping on macOS;
`zscale` for precise tonemapping. Dolby Vision Profile 5 requires tone-mapping
(Profile 7/8 have an HDR10 fallback and can be passed through).

**Caching:** a `Remux` or full `Transcode` result can be cached on disk, keyed
by `(source path, size, mtime, target profile)`. The cached artifact then
casts as `Direct`.

### 3.6 `session` (orchestration)

**Responsibility:** the flow from "user picked a file" to "TV is playing".

```
User picks (file, device)
        │
        ▼
  Registry lookup device ──► pick primary adapter
        │
        ▼
  ffprobe source (cached by path+mtime+size)
        │
        ▼
  Negotiator ──► DeliveryPlan
        │
        ├─ Unsupported ──► report, stop
        │
        ▼
  User confirms / auto-accept per policy
        │
        ▼
  Media server: create session, register resource
        │
        ▼
  Adapter.Cast(url, didl/metadata)
        │
        ├─ 705 → retry (bounded)
        ├─ rejected → next fallback in the chain
        └─ 701 during seek → degrade seek
        │
        ▼
  Poll state (2 s) + optional GENA subscription
        │
        ▼
  User presses Stop / media ends
        │
        ▼
  Adapter.Stop ─► session teardown ─► kill ffmpeg ─► release routes
```

### 3.7 `library` (scan, index, metadata)

**Responsibility:** turn folders of files into a browsable, searchable catalog.

| Component | Detail |
|---|---|
| `scanner` | Walks the configured roots, honouring exclude patterns. Never drops a file. |
| `naming` | Episode/season regex, title cleaning, year extraction, series detection from directory structure. |
| `db` | The SQLite index. Schema migrations applied at startup. Pure-Go driver, no cgo. |
| `index` | Incremental upsert keyed by (path, size, mtime). Parallel `ffprobe` worker pool. |
| `metadata` | Provider clients (TMDB, TVmaze) behind one interface, with a shared token-bucket rate limiter. |
| `matcher` | Cleans the filename, queries the providers, scores the candidates, applies a confidence threshold. |
| `artwork` | Downloads and caches images on disk, hash-keyed. Bounded by an LRU cap. |
| `collections` | User-defined groupings and saved filters (auto-collections). |
| `userstate` | Watched flags and resume positions. |

The scan and the metadata match are **separate stages**: a scan populates the
catalog immediately with filename-derived data so the user can browse right
away, and matching enriches it progressively in the background.

See [`LIBRARY.md`](LIBRARY.md).

### 3.7a `subtitle` (discovery, conversion, delivery)

**Responsibility:** find subtitle tracks, convert them, and decide how each
one will reach the TV.

| Component | Detail |
|---|---|
| `discovery` | Sidecar matching (exact, language-tagged, forced) and embedded track enumeration. Runs during the library scan. |
| `convert` | ASS/SSA/MicroDVD/TTML → SRT/VTT via ffmpeg. Encoding detection for non-UTF-8 files. |
| `plan` | The delivery decision: native track → sidecar → embedded remux → burn-in. Per device and per protocol. |
| `burn` | The burn-in pipeline, with the Windows path-escaping workaround and a font availability check. |

Delivery is protocol-specific and lives in the adapters: the DLNA adapter
emits the subtitle `<res>` and Samsung's `sec:CaptionInfoEx`; the Cast adapter
emits a WebVTT track. The subtitle module owns the *decision* and the
*content*; the adapters own the *wire format*.

See [`SUBTITLES.md`](SUBTITLES.md).

### 3.8 `ui` (web) and `cli`

- **`web`** — a local HTTP server exposing a REST API plus an SSE event stream.
  The frontend is a static bundle (vanilla TS or a light framework), served from
  the binary via `embed`. No CDN dependencies, no internet access at runtime.
- **`cli`** — a subcommand-based interface. Every verb supports `--json` with a
  stable, documented schema. The CLI and the web UI are both thin clients over
  the same core API, so behaviour cannot diverge.

## 4. Technology choice

**Recommendation: Go.**

| Criterion | Go | Rust | TypeScript | Python |
|---|---|---|---|---|
| Single static binary | Yes, trivial | Yes | Needs runtime + bundler | Needs runtime |
| Cross-compile macOS/Linux/Windows from CI | Trivial | Good | Awkward | Awkward |
| Concurrency for network servers | Excellent (goroutines) | Excellent (tokio) | Good (event loop) | Good (asyncio) |
| ffmpeg integration | Excellent (exec) | Excellent | Good | Excellent |
| UPnP/SOAP/XML handling | Stdlib `encoding/xml` | Crates (more deps) | Mature npm libs | Excellent (`async_upnp_client`) |
| Protocol/protobuf for Cast | Decent; hand-rolled framing is simple | Excellent | Some support | Awkward |
| Binary size | ~15–25 MB | ~5–10 MB | N/A | N/A |
| Build/dev speed | Fast | Slower | Fast | Fast |
| Contributor onboarding | Easiest | Steeper | Easiest | Easiest |

Go is the pragmatic choice: one static binary, trivial cross-platform builds,
no runtime dependencies, and a large enough ecosystem that protocol libraries
exist without being mandatory. Rust is the alternative if binary size and
memory footprint are priorities; `dapple` shows the protocol work is very
doable in Rust.

**Decision deferred to the first implementation milestone** — recorded in
[`DECISIONS.md`](DECISIONS.md#adr-001-implementation-language).

## 5. Data model

```go
type Device struct {
    ID          string          // stable: UDN or Cast device ID
    Name        string          // friendly name or user alias
    Manufacturer string
    Model       string
    Address     netip.Addr
    Adapters    []AdapterInfo   // dlna + cast + airplay
    Primary     ProtocolKind
    Profile     DeviceProfile   // resolved capability model
    LastSeen    time.Time
    Favourite   bool
}

type AdapterInfo struct {
    Kind     ProtocolKind
    Address  netip.Addr
    Port     int
    Endpoint string   // control URL for DLNA, cast host:port
    Extra    map[string]string
}

type SourceProbe struct {
    Container   string        // "matroska", "mov,mp4,m4a,3gp,3g2,mj2"
    Duration    time.Duration
    Video       []VideoStream
    Audio       []AudioStream
    Subtitles   []SubtitleStream
    SizeBytes   int64
}

type VideoStream struct {
    Codec      string  // h264, hevc, vp9, av1, mpeg4, vc1
    Profile    string
    Level      int
    Width      int
    Height     int
    FPS        float64
    Bitrate    int64
    HDR        bool
    DolbyVision string // "", "profile5", "profile7", "profile8"
}

type AudioStream struct {
    Codec     string // aac, ac3, eac3, dts, truehd, mp3, opus, flac
    Channels  int
    SampleRate int
    Bitrate   int64
}

type DeliveryPlan struct {
    Mode        DeliveryMode   // Direct | Remux | Transcode | Unsupported
    Reason      string         // human-readable explanation
    VideoAction Action         // Copy | Transcode
    AudioAction Action         // Copy | Transcode
    SubtitleAction SubtitleAction // None | Burn | Sidecar
    TargetProfile TargetProfile // codec/resolution/bitrate caps
    Warnings    []string
}

type Session struct {
    Token     string        // 128-bit, unguessable
    DeviceID  string
    Protocol  ProtocolKind
    Plan      DeliveryPlan
    Resources map[string]*Resource
    StartedAt time.Time
    State     PlaybackState
}
```

## 6. Cross-cutting concerns

### 6.1 Concurrency

- One goroutine (or task) per device for state polling; a single ticker per
  session rather than per command.
- The registry is mutex-guarded; reads are cheap and writes are rare.
- ffmpeg processes are owned by the session and killed via
  `Process.Kill` + `Wait` in a `defer`, with the process group killed so
  children die too.
- `context.Context` is threaded through every I/O path with explicit timeouts
  (SOAP action: 10 s; SSDP search: 3 s; device description fetch: 5 s).

### 6.2 Error handling

- Protocol errors are typed: `ErrTransportLocked`, `ErrTransitionNotAvailable`,
  `ErrResourceNotFound`, `ErrUnsupportedMedia`, `ErrNotAccepted`.
- The negotiator turns `ErrUnsupportedMedia` into a better plan (try remux,
  then transcode) rather than surfacing it.
- Device errors are logged and the device is marked degraded; it never takes
  down the process.

### 6.3 Logging

Structured logs with levels. Debug level logs raw SOAP and protobuf traffic —
essential for bug reports. Default level is `info`. A `--verbose` flag raises it
to `debug`. A `--diagnose <device>` command dumps everything known about a
device in one block for pasting into an issue.

### 6.4 Configuration

```yaml
# ~/.config/streamcast/config.yaml
media:
  roots:
    - ~/Movies
    - ~/Series
  exclude:
    - "**/.*"
    - "**/*.sample.*"
network:
  interface: en0        # or "auto"
  port: 0               # 0 = ephemeral
  discovery_interval: 30s
transcode:
  enabled: true
  video_encoder: auto   # auto | videotoolbox | nvenc | qsv | vaapi | libx264
  audio_encoder: auto
  cache_dir: ~/.cache/streamcast
  cache_max_size: 20GB
  max_resolution: 1920x1080
ui:
  bind: 127.0.0.1
  lan_access: false
log:
  level: info
```

Environment variables override file values: `STREAMCAST_PORT`,
`STREAMCAST_INTERFACE`, `STREAMCAST_LOG_LEVEL`, `STREAMCAST_CONFIG`.

## 7. Failure modes and behaviour

| Failure | Behaviour |
|---|---|
| `ffmpeg`/`ffprobe` missing | Warn at startup with the install hint; disable transcode; direct play still works. |
| TV never accepts the connection prompt | Time out after 60 s with a clear message: "The TV is showing an allow-connection prompt. Accept it to continue." |
| TV rejects the URL with 716 | Retry with the next metadata fallback; if all fail, report the HTTP response and the exact SOAP request. |
| ffmpeg dies mid-stream | Detect via exit status; report; offer to retry from the last position. |
| Router blocks multicast | Detect zero discoveries after 2 search cycles; suggest `--device` manual entry by IP. |
| Multiple LAN interfaces | Require an explicit `--interface` when the default route is ambiguous; show a warning listing all candidates. |
| Two devices share a name | Disambiguate by model + address in the UI. |
| TV plays at its own volume | Set the renderer's volume via RenderingControl; report actual volume from `GetVolume` when supported. |

## 8. Testing strategy

| Layer | Approach |
|---|---|
| Protocol units | Golden-file tests: recorded SOAP request/response fixtures from real Samsung and LG devices, replayed against the client. |
| Negotiation | Table-driven tests over the full codec matrix; a property test asserting "if the video codec is accepted, the plan's video action is Copy". |
| Media server | `httptest` against the range logic: single range, multi-range, suffix range, `If-Range`, invalid range, HEAD. |
| Transcode | Integration tests with small generated fixtures; assert the output codec/container and that the process is reaped. |
| End-to-end | A protocol simulator: a fake DMR that serves HTTP and speaks SOAP, used to test the full cast flow in CI without a TV. |
| Manual | A device-test checklist run against real hardware before each release, recorded in `docs/`. |

## 9. Deployment

Single binary. Install via Homebrew (macOS/Linux), a `.zip` on the Releases
page (Windows), or `go install`. No runtime dependencies beyond `ffmpeg`.

Optional: a `launchd` plist (macOS) or systemd unit (Linux) for people who want
it to start at login and keep a warm device registry.
