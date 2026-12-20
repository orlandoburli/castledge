# StreamCast — API & Configuration

---

## 1. CLI

```
streamcast [command] [flags]
```

### 1.1 Commands

| Command | Purpose |
|---|---|
| `streamcast` (no args) | Start the service: discovery + web UI + local API |
| `streamcast devices` | List discovered renderers |
| `streamcast cast <file>` | Cast a file to a device |
| `streamcast serve <dir>` | Serve a directory over HTTP (standalone mode) |
| `streamcast status` | Show the active session's state |
| `streamcast play` | Resume playback |
| `streamcast pause` | Pause playback |
| `streamcast stop` | Stop playback |
| `streamcast seek <position>` | Seek to a position |
| `streamcast volume <0-100>` | Set the renderer's volume |
| `streamcast subtitles <file>` | List the subtitle tracks available for a file |
| `streamcast mute` | Toggle mute |
| `streamcast scan` | Run one discovery pass and print the raw results |
| `streamcast diagnose <device>` | Dump everything known about a device |
| `streamcast doctor` | **Preflight the local setup** — ffmpeg, encoders, network profile, SSDP service, firewall, LAN reachability |
| `streamcast config` | Show the effective configuration |
| `streamcast version` | Print version, build info, and detected capabilities |

### 1.2 Global flags

| Flag | Default | Description |
|---|---|---|
| `--config <path>` | platform config path | Configuration file |
| `--interface <name>` | auto | Network interface for discovery and the media server |
| `--host <addr>` | auto | Address to advertise in media URLs |
| `--port <n>` | `0` (ephemeral) | Media server / web UI port |
| `--log-level <level>` | `info` | `debug`, `info`, `warn`, `error` |
| `--json` | off | JSON output (where supported) |
| `--no-transcode` | off | Disable transcoding entirely |
| `--timeout <dur>` | `10s` | SOAP/action timeout |

### 1.3 Examples

**List devices:**

```console
$ streamcast devices

NAME              MODEL          ADDRESS        PROTOCOL   STATE
[TV] Living Room  QN90B          192.168.1.50   dlna       idle
[TV] Bedroom      OLED65C9PUA    192.168.1.51   dlna       idle
Kitchen Display   Chromecast     192.168.1.60   cast       idle

$ streamcast devices --json
{
  "devices": [
    {
      "id": "uuid:8c8f9c52-1f3d-4e2a-9b77-2a5c9d1e4f30",
      "name": "[TV] Living Room",
      "manufacturer": "Samsung Electronics",
      "model": "QN90B",
      "address": "192.168.1.50",
      "protocol": "dlna",
      "protocols": ["dlna"],
      "state": "idle",
      "favourite": false,
      "lastSeen": "2026-12-20T21:14:03Z"
    }
  ]
}
```

**Cast a file:**

```console
$ streamcast cast ~/Movies/Arrival.mkv --device "Living Room"

▶ Arrival.mkv → [TV] Living Room

   Mode:      Direct
   Reason:    All tracks are supported by this TV.
   Video:     HEVC 3840×2160
   Audio:     E-AC3 5.1
   Subtitles: none

   Playing. [press Enter to detach]
```

**Cast with an explicit transcode:**

```console
$ streamcast cast ~/Movies/Arrival.mkv --device "Living Room" --force-transcode audio

   Mode:      Transcode (audio only)
   Reason:    Forced by --force-transcode.

$ streamcast cast ~/Movies/Arrival.mkv --device "Living Room" --subtitles burn

   Mode:      Transcode (video, subtitles burned)
   Reason:    Subtitles will be burned in.

$ streamcast cast ~/Movies/Arrival.mkv --device "Living Room" --start 01:23:45
```

**Control:**

```console
$ streamcast pause
$ streamcast play
$ streamcast seek 90            # 90 seconds
$ streamcast seek 1:30:00       # 1h30m
$ streamcast seek +30           # relative
$ streamcast seek -10
$ streamcast volume 30
$ streamcast stop
```

**Diagnostics:**

```console
$ streamcast diagnose "Living Room" --verbose

# StreamCast device report
# Generated 2026-12-20T21:20:11Z

## Identity
  UDN:          uuid:8c8f9c52-1f3d-4e2a-9b77-2a5c9d1e4f30
  Name:         [TV] Living Room
  Manufacturer: Samsung Electronics
  Model:        QN90B
  Address:      192.168.1.50
  Found via:    SSDP (M-SEARCH, urn:schemas-upnp-org:device:MediaRenderer:1)

## Endpoints
  AVTransport:    http://192.168.1.50:8200/AVTransport/Control
  RenderingControl: http://192.168.1.50:8200/RenderingControl/Control
  ConnectionManager: http://192.168.1.50:8200/ConnectionManager/Control

## Advertised Sink
  http-get:*:video/mp4:*
  http-get:*:video/x-matroska:*
  http-get:*:video/mpeg:*
  http-get:*:audio/mpeg:*
  ...

## Effective capabilities
  Video:   h264, hevc, mpeg2, mpeg4, vc1, av1
  Audio:   aac, ac3, eac3, mp3
  Containers: mp4, mkv, ts, avi, asf
  Seek:    byte-range
  Max:     4096x2160 @ 60 Mbps

## Recent SOAP exchange
  ...

Please paste this into a GitHub issue. Add --verbose for the raw traffic.
```

### 1.4 Exit codes

| Code | Meaning |
|---|---|
| 0 | Success |
| 1 | Generic error |
| 2 | Usage error |
| 3 | No devices found |
| 4 | Device refused the media (unsupported codec) |
| 5 | Device unreachable / connection failed |
| 6 | Connection prompt not accepted (timed out) |
| 7 | `ffmpeg` or `ffprobe` not found |
| 8 | Transcode failed |
| 9 | Setup problem detected by `doctor` (firewall, SSDP service, network profile) |

### 1.5 `streamcast doctor`

A preflight that diagnoses the local environment. This is the command a user
runs first when something does not work, and the command to paste into a bug
report.

```
$ streamcast doctor

  StreamCast doctor — Windows

  [OK]   ffmpeg found: C:\ffmpeg\bin\ffmpeg.exe (ffmpeg 7.1.1)
  [OK]   ffprobe found
  [OK]   Encoders: h264_nvenc, hevc_nvenc, h264_qsv, h264_amf, libx264
  [OK]   Network profile: Private
  [WARN] UDP 1900 is held by "SSDP Discovery" (PID 1234).
         This service drains NOTIFY messages, so Samsung TVs may not be
         discovered. To fix, run as Administrator:
             Stop-Service SSDPDiscovery
             Set-Service SSDPDiscovery -StartupType Manual
  [OK]   Media server port 19100 is reachable on 192.168.1.10
  [FAIL] Inbound firewall rule missing for TCP 19100.
         The TV will not be able to fetch the file. Run as Administrator:
             New-NetFirewallRule -DisplayName "StreamCast Media" `
               -Direction Inbound -Protocol TCP -LocalPort 19100 `
               -Action Allow -Profile Private
  [OK]   3 devices discovered

  1 issue found. Run as Administrator to fix, or follow the instructions above.
```

**Checks performed:**

| Check | What it detects |
|---|---|
| `ffmpeg` / `ffprobe` present and runnable | Missing transcoding support |
| Available encoders | What quality and speed the user will get |
| Network profile (Private / Public) | Public blocks the media server |
| Whether UDP 1900 is held by another process | The SSDP Discovery Service conflict |
| Whether a firewall rule exists for the media port | The #1 "it won't play" cause |
| Whether the advertised host address is correct | Multi-homed machines |
| Whether the media server answers on the LAN address | Not just loopback |
| Whether any devices were discovered | Confirms discovery end to end |

**Exit code 9** when a blocking issue is found, so it can gate a script or a
first-run wizard.

**A LAN reachability self-test** is the most valuable single check: it asks
the user to open a URL from a phone on the same Wi-Fi and confirm it loads.
That distinguishes "the app is broken" from "the firewall is blocking it" in
one step.

### 1.6 Service mode

On Windows, StreamCast can run as a Windows Service so it starts at boot
without a logged-in user.

```powershell
streamcast.exe install-service
streamcast.exe uninstall-service
streamcast.exe run-service
```

| Consideration | Detail |
|---|---|
| Service account | Prefer a local user account over `LocalSystem` — a different network identity can be treated differently by some routers. |
| Logon right | The account needs "Log on as a service". |
| Web UI | Binds to `127.0.0.1` by default, so a service-hosted instance is not reachable from a phone unless `lan_access` is enabled. |
| Interactive prompt | The "allow connection?" prompt needs the user at the TV, not the host — no impact. |

Implementation uses `golang.org/x/sys/windows/svc`. If this proves
awkward, Task Scheduler with "Run at startup" is a simpler fallback.

---

## 2. Local HTTP API

The web UI and any external script use the same API the CLI uses. Served on
`127.0.0.1:PORT` by default; LAN access is opt-in.

Base path: `/api/v1`. All request and response bodies are JSON.

### 2.1 Endpoints

| Method | Path | Purpose |
|---|---|---|
| `GET` | `/api/v1/devices` | List devices |
| `GET` | `/api/v1/devices/{id}` | One device's detail |
| `POST` | `/api/v1/devices/rescan` | Trigger a discovery pass |
| `GET` | `/api/v1/session` | The active session |
| `POST` | `/api/v1/session` | Start a cast |
| `DELETE` | `/api/v1/session` | Stop the active session |
| `POST` | `/api/v1/session/play` | Resume |
| `POST` | `/api/v1/session/pause` | Pause |
| `POST` | `/api/v1/session/seek` | Seek |
| `POST` | `/api/v1/session/volume` | Set volume |
| `POST` | `/api/v1/session/mute` | Toggle mute |
| `GET` | `/api/v1/media` | List browsable media under the configured roots (the raw folder view) |
| `GET` | `/api/v1/media/probe` | Probe a file and return its plan candidates |
| `GET` | `/api/v1/events` | Server-sent events: device list + session state |
| `GET` | `/api/v1/config` | The effective configuration |
| `POST` | `/api/v1/config` | Update the configuration |

### 2.1a Library endpoints

Added with the library layer (see [`LIBRARY.md`](LIBRARY.md) for the full
shapes).

| Method | Path | Purpose |
|---|---|---|
| `GET` | `/api/v1/library` | The configured libraries and their counts |
| `POST` | `/api/v1/library/scan` | Trigger a scan; returns a job id |
| `GET` | `/api/v1/library/scan/{id}` | Scan progress |
| `GET` | `/api/v1/items` | List movies/series — filter, sort, paginate |
| `GET` | `/api/v1/items/{type}/{id}` | One item with its versions, seasons, and episodes |
| `GET` | `/api/v1/search?q=` | Full-text search over the index, plus TMDB person lookup |
| `GET` | `/api/v1/artwork/{kind}/{size}/{id}` | Serve a cached image |
| `GET` | `/api/v1/collections` | List collections |
| `POST` | `/api/v1/collections` | Create a collection |
| `PATCH` | `/api/v1/collections/{id}` | Rename, reorder, change items |
| `DELETE` | `/api/v1/collections/{id}` | Delete a collection |
| `GET` | `/api/v1/state` | Watch state for the given items |
| `POST` | `/api/v1/state` | Set watched / resume position |
| `POST` | `/api/v1/match/{type}/{id}` | Manual re-match: search and bind |
| `GET` | `/api/v1/metadata/status` | Provider configuration and queue state |

### 2.1b Subtitle endpoints

| Method | Path | Purpose |
|---|---|---|
| `GET` | `/api/v1/items/{type}/{id}/subtitles` | List the available subtitle tracks (sidecar + embedded) |
| `POST` | `/api/v1/session/subtitle` | Change the subtitle track during playback |
| `POST` | `/api/v1/session/subtitle/offset` | Set the timing offset |
| `GET` | `/api/v1/subtitles/{id}` | Fetch a subtitle track as WebVTT (for the web UI preview) |
| `POST` | `/api/v1/subtitles/convert` | Convert a subtitle file to SRT or VTT |

The full design is in [`SUBTITLES.md`](SUBTITLES.md).

### 2.2 Start a cast

```http
POST /api/v1/session
Content-Type: application/json

{
  "deviceId": "uuid:8c8f9c52-1f3d-4e2a-9b77-2a5c9d1e4f30",
  "path": "/Users/orlando/Movies/Arrival.mkv",
  "protocol": "dlna",
  "startPosition": 0,
  "subtitleId": 91,
  "subtitleOffset": 0.5,
  "subtitleMode": "auto",
  "forceTranscode": []
}
```

```http
HTTP/1.1 200 OK

{
  "session": {
    "token": "9f2c…",
    "deviceId": "uuid:8c8f9c52-…",
    "deviceName": "[TV] Living Room",
    "protocol": "dlna",
    "state": "playing",
    "startedAt": "2026-12-20T21:22:10Z",
    "position": 0,
    "duration": 7200.5,
    "media": {
      "path": "/Users/orlando/Movies/Arrival.mkv",
      "title": "Arrival",
      "size": 18000000000
    },
    "plan": {
      "mode": "direct",
      "reason": "All tracks are supported by this TV.",
      "video": { "action": "copy", "codec": "hevc", "width": 3840, "height": 2160 },
      "audio": { "action": "copy", "codec": "eac3", "channels": 6 },
      "subtitles": {
        "action": "embed",
        "source": "sidecar",
        "format": "srt",
        "language": "en",
        "reason": "This TV does not read external subtitle files reliably, so the subtitle is embedded in the file."
      }
    },
    "transcode": null
  }
}
```

### 2.3 Event stream

`GET /api/v1/events` returns a `text/event-stream`:

```
event: device.list
data: {"devices":[{"id":"uuid:…","name":"[TV] Living Room","state":"idle"}]}

event: session.state
data: {"state":"playing","position":42.5,"duration":7200.5}

event: session.progress
data: {"position":45.0,"duration":7200.5}

event: session.ended
data: {"reason":"stopped"}
```

The web UI subscribes to this. It is the only push channel; there is no
WebSocket.

### 2.4 Error format

```json
{
  "error": {
    "code": "unsupported_media",
    "message": "This TV cannot decode DTS-HD audio and transcoding is disabled.",
    "detail": { "stream": "audio", "codec": "dca" }
  }
}
```

| Code | HTTP | Meaning |
|---|---|---|
| `bad_request` | 400 | Malformed request |
| `not_found` | 404 | No such device / file |
| `unsupported_media` | 415 | The device cannot play this and no fallback applies |
| `device_unreachable` | 502 | The renderer did not respond |
| `device_rejected` | 502 | The renderer refused the media |
| `prompt_not_accepted` | 504 | The on-screen approval was not given in time |
| `ffmpeg_missing` | 503 | `ffmpeg`/`ffprobe` not found |
| `transcode_failed` | 500 | The transcode process failed |

---

## 3. Web UI

### 3.1 Structure

Three panes:

```
┌──────────────────────────────────────────────────────────────┐
│  StreamCast                                    ● 2 devices   │  header
├────────────┬─────────────────────────────┬───────────────────┤
│  DEVICES   │          LIBRARY            │     NOW PLAYING   │
│            │                             │                   │
│ ▸ [TV] LR  │  /Movies/Scifi/             │   Arrival.mkv     │
│   [TV] Bed │   ▸ Arrival (2016)          │   HEVC · E-AC3    │
│   Kitchen  │   ▸ Blade Runner 2049       │   Direct          │
│            │                             │                   │
│  + Add     │  [Search files…]            │   ◀◀  ▶/⏸  ▶▶    │
│            │                             │   ━━━━━●──────    │
│            │                             │   1:23:45 / 2:00  │
│            │                             │   🔊 ▬▬▬▬  mute  │
└────────────┴─────────────────────────────┴───────────────────┘
```

### 3.2 Interaction

- Click a device → it becomes the target (highlighted).
- Click a file → the plan is computed and shown in a confirmation strip
  (mode + reason + what will change). Confirm to cast.
- Drag a file from the desktop onto the library pane → cast to the selected
  device.
- The "Now playing" pane has transport controls, a scrubber, and volume.

### 3.3 Accessibility

- Full keyboard operation: tab order follows the visual order; arrow keys move
  within the library list; `Enter` casts; `Space` toggles play/pause; `←`/`→`
  seek 10 s; `↑`/`↓` adjust volume; `Esc` closes dialogs.
- Visible focus rings, never `outline: none` without a replacement.
- Text contrast ≥ 4.5:1; large text ≥ 3:1; UI component contrast ≥ 3:1.
- Touch targets ≥ 44×44 px on narrow viewports.
- `prefers-reduced-motion: reduce` disables all transitions.
- Live regions announce state changes ("Playing Arrival on Living Room TV").
- All controls are real `<button>`/`<input>` elements with labels.

### 3.4 Responsive

| Breakpoint | Layout |
|---|---|
| ≥ 1200 px | Three panes as above |
| 768–1199 px | Two panes; the player moves to a bottom bar |
| < 768 px | Single pane with a bottom tab bar: Devices / Library / Player |

---

## 4. Configuration

### 4.1 File

Default locations:

| Platform | Path |
|---|---|
| macOS | `~/Library/Application Support/StreamCast/config.yaml` |
| Linux | `~/.config/streamcast/config.yaml` |
| **Windows** | `%APPDATA%\StreamCast\config.yaml` (e.g. `C:\Users\<user>\AppData\Roaming\StreamCast\config.yaml`) |

> **Windows paths in YAML must be quoted.** YAML treats `\` as an escape
> character, so an unquoted `D:\Movies` is read as `D:Movies`. Either quote
> the value (`"D:\\Movies"`) or use forward slashes (`D:/Movies`), which Go's
> `filepath` accepts on Windows and which need no escaping.
>
> The config loader must **normalise and validate** paths at startup and warn
> about any value that looks like it lost its backslashes.

### 4.2 Schema

```yaml
media:
  roots:
    - ~/Movies
    - ~/Series
  exclude:
    - "**/.*"
    - "**/*.sample.*"
    - "**/.*.nfo"

network:
  interface: auto          # auto | en0 | wlan0 | Ethernet
  host: auto               # auto | 192.168.1.10
  port: 0                  # 0 = ephemeral
  discovery_interval: 30s
  ssdp_mx: 3
  discovery_timeout: 5s

transcode:
  enabled: true
  video_encoder: auto      # auto | nvenc | qsv | amf | videotoolbox | libx264 | libx265
  audio_encoder: auto      # auto | aac | ac3 | eac3
  max_resolution: 0        # 0 = no cap; e.g. 1920x1080
  max_bitrate: 0           # 0 = no cap; bits per second
  prefer_quality: false    # true = libx264/libx265 over hardware
  cache:
    enabled: true
    dir: ~/.cache/streamcast
    max_size: 20GB
    cache_transcodes: true

metadata:
  enabled: true
  tmdb_api_key: ""          # optional; set STREAMCAST_TMDB_API_KEY
  tmdb_language: en-US
  providers:
    movies: [tmdb]
    shows: [tmdb, tvmaze]   # tried in order
  artwork:
    enabled: true
    sizes: [w342, w500, w780]

subtitles:
  default: auto            # auto | sidecar | embed | burn | off
  languages: [en, pt, es]
  offset: 0                # seconds
  burn:
    font: ""               # font name, e.g. "Arial"
    font_file: ""          # a .ttf path, passed via fontsdir=
    size: 24
    outline: 2
    margin_v: 60

ui:
  bind: 127.0.0.1
  lan_access: false
  theme: system

protocols:
  dlna:
    enabled: true
    fallback_chain: true
    poll_interval: 2s
    prompt_timeout: 60s
  cast:
    enabled: true
    heartbeat_interval: 5s
    default_receiver: CC1AD845
  airplay:
    enabled: false

log:
  level: info
  file: ""                 # empty = stderr only
```

**Windows example:**

```yaml
media:
  roots:
    - "D:/Movies"          # quoted; forward slashes avoid YAML escaping
    - "D:/Series"
    - "//NAS/media"        # UNC path

network:
  interface: auto
  port: 19100
  discovery_interval: 30s

transcode:
  enabled: true
  video_encoder: auto      # NVENC -> QSV -> AMF -> libx264
  cache:
    dir: "C:/Users/<user>/AppData/Local/StreamCast/cache"
    max_size: 20GB

ui:
  bind: 127.0.0.1
  lan_access: false
```

### 4.3 Environment overrides

| Variable | Maps to |
|---|---|
| `STREAMCAST_CONFIG` | `--config` |
| `STREAMCAST_INTERFACE` | `network.interface` |
| `STREAMCAST_HOST` | `network.host` |
| `STREAMCAST_PORT` | `network.port` |
| `STREAMCAST_LOG_LEVEL` | `log.level` |
| `STREAMCAST_LAN_ACCESS` | `ui.lan_access` |
| `STREAMCAST_NO_TRANSCODE` | `transcode.enabled=false` |
| `STREAMCAST_TMDB_API_KEY` | `metadata.tmdb_api_key` |

### 4.4 Precedence

```
CLI flag  >  environment variable  >  config file  >  built-in default
```

---

## 5. Media server API

The media server is internal, but is documented because it is the contract
between StreamCast and the TV.

### 5.1 URL shape

```
http://<host>:<port>/m/<session-token>/<resource-id>
```

- `session-token` — 128 bits of randomness, hex-encoded. Regenerated per
  session.
- `resource-id` — a short opaque id assigned when the resource is registered.

Both are unguessable. Only registered resources resolve. Anything else → 404.

**The filename never appears in the URL.** Resources are addressed by opaque
ID precisely so that Windows path separators, UNC paths, reserved device names
(`CON`, `NUL`, `LPT1`), spaces, `#`, `?`, and `%` never need handling — and
so that a directory-traversal bug is structurally impossible.
See [ADR-021](DECISIONS.md#adr-021-resource-urls-use-opaque-ids-never-filenames).

### 5.2 Supported methods

| Method | Behaviour |
|---|---|
| `GET` | Full body, or `206` for a `Range` request |
| `HEAD` | Headers only, identical to `GET` |
| `OPTIONS` | Advertises `GET`, `HEAD`, and `Accept-Ranges` |

### 5.3 Response headers

```http
Content-Type: video/mp4
Content-Length: 18000000000
Accept-Ranges: bytes
transferMode.dlna.org: Streaming
contentFeatures.dlna.org: DLNA.ORG_PN=AVC_MP4_BL_CIF15_AAC_520;DLNA.ORG_OP=01;DLNA.ORG_CI=0;DLNA.ORG_FLAGS=01300000000000000000000000000000
Connection: close
```

Plus `CaptionInfo.sec` when a subtitle is attached, and `Server: StreamCast/<version>`.

### 5.4 Range behaviour

| Request | Response |
|---|---|
| No `Range` | `200` + full body + `Content-Length` |
| `Range: bytes=0-` | `206` + full body + `Content-Range: bytes 0-<n-1>/<total>` |
| `Range: bytes=100-199` | `206` + 100 bytes + `Content-Range: bytes 100-199/<total>` |
| `Range: bytes=-100` (suffix) | `206` + last 100 bytes |
| `Range: bytes=<total>-` (unsatisfiable) | `416` + `Content-Range: bytes */<total>` |
| `Range` + `If-Range` matching | `206` |
| `Range` + `If-Range` not matching | `200` (full body) |

Multiple ranges are not split into `multipart/byteranges`; the first range is
served. TVs do not request multiple ranges.

### 5.5 Live (transcoded) responses

```http
Content-Type: video/mp2t
Transfer-Encoding: chunked
Accept-Ranges: none
transferMode.dlna.org: Streaming
contentFeatures.dlna.org: DLNA.ORG_PN=MPEG_TS_HD_NA_ISO;DLNA.ORG_OP=00;DLNA.ORG_CI=1;DLNA.ORG_FLAGS=8D300000000000000000000000000000
```

No `Content-Length`. `DLNA.ORG_OP=00` because seeking genuinely is not
supported in this mode.

---

## 6. Media library browsing

`GET /api/v1/media?path=/Movies&limit=500`

```json
{
  "path": "/Movies",
  "entries": [
    { "type": "directory", "name": "Scifi", "path": "/Movies/Scifi",
      "size": 0, "modified": "2026-11-02T18:00:00Z" },
    { "type": "file", "name": "Arrival.mkv", "path": "/Movies/Arrival.mkv",
      "size": 18000000000, "modified": "2026-09-14T10:22:31Z",
      "media": { "container": "matroska", "duration": 7200.5,
                 "video": "hevc", "audio": "eac3", "width": 3840, "height": 2160 } }
  ]
}
```

The `media` block is populated lazily from the probe cache. Directories are
listed with one `readdir`; there is no recursive scan at startup.

**Extensions treated as video:** `.mp4 .m4v .mkv .mov .avi .wmv .ts .m2ts .mts
.mpg .mpeg .webm .flv .vob .3gp .ogv`. Configurable.

---

## 7. Compatibility and versioning

- The API is versioned under `/api/v1`.
- Breaking changes require a new version prefix.
- The CLI's `--json` output is a stable contract; adding a field is a minor
  change, removing or renaming one is breaking and needs a major version bump.
- The `plan` object is part of the public contract — the web UI and any
  third-party client may rely on its shape.
