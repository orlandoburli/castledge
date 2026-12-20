# StreamCast — Transcoding & Codec Negotiation

How StreamCast decides what to serve, and how it converts when it must.

---

## 1. The one rule

> **Never re-encode video when the target accepts the video codec.**

A 4K HEVC file with an unsupported DTS audio track is the single most common
real-world case on Samsung TVs. The correct action is to copy the video stream
untouched and transcode only the audio. Re-encoding 4K HEVC to H.264 to fix an
audio problem would take minutes, burn the CPU, and destroy quality for no
reason.

This rule is enforced by a property test, not just a convention.

---

## 2. The negotiation pipeline

```
        ┌──────────────────┐
        │  ffprobe (cached)│  container, codecs, resolution, bitrate, tracks
        └────────┬─────────┘
                 │
        ┌────────▼─────────┐        ┌──────────────────────┐
        │ SourceProbe      │        │ DeviceProfile        │
        │                  │◄──────►│  (advertised ∩ table)│
        └────────┬─────────┘        └──────────┬───────────┘
                 │                              │
                 └──────────────┬───────────────┘
                                ▼
                        ┌───────────────┐
                        │  Negotiator   │
                        └───────┬───────┘
                                ▼
                        ┌───────────────┐
                        │ DeliveryPlan  │  Direct | Remux | Transcode | Unsupported
                        └───────────────┘
```

### 2.1 SourceProbe

`ffprobe -v quiet -print_format json -show_format -show_streams <file>`,
cached by `(path, size, mtime)` so repeated casts skip the probe.

```json
{
  "streams": [
    { "codec_type": "video", "codec_name": "hevc", "profile": "Main 10",
      "width": 3840, "height": 2160, "r_frame_rate": "24/1",
      "bit_rate": "18000000", "level": 153, "color_transfer": "smpte2084" },
    { "codec_type": "audio", "codec_name": "dca", "channels": 6,
      "sample_rate": "48000", "bit_rate": "1536000" },
    { "codec_type": "subtitle", "codec_name": "subrip" }
  ],
  "format": { "duration": "7200.5", "size": "18000000000",
              "format_name": "matroska,webm" }
}
```

Derived fields the negotiator needs:

| Field | Derivation |
|---|---|
| `Container` | Normalise `format_name` → `matroska`, `mp4`, `mpegts`, `avi`, `webm` |
| `VideoCodec` | `hevc` → `HEVC`, `h264` → `H264`, `vp9`, `av1`, `mpeg4`, `vc1`, `mpeg2video` |
| `IsHDR` | `color_transfer` in {`smpte2084` (PQ), `arib-std-b67` (HLG)} |
| `DolbyVision` | Side data `dvhe`/`dvh1` + `dvhe` profile |
| `AudioCodec` | `aac`, `ac3`, `eac3`, `dca` (DTS), `truehd`/`mlp`, `mp3`, `opus`, `flac`, `vorbis` |
| `AudioChannels` | For Atmos detection (`> 6` → TrueHD/Atmos or DTS-HD MA) |

### 2.2 DeviceProfile

The effective profile is the **intersection** of:

1. What the renderer advertises in `ConnectionManager.GetProtocolInfo` → `Sink`.
2. The built-in per-brand table (see
   [`DEVICE-COMPATIBILITY.md`](DEVICE-COMPATIBILITY.md)).
3. User overrides from the config file.

Precedence when they disagree:

```
advertised  >  user override  >  built-in table
```

Rationale: the advertised `Sink` list is the device telling us what it will
actually accept. It is more specific than any table we could ship. The table
exists to fill gaps — for example, a renderer that advertises only
`http-get:*:video/mp4:*` with no audio detail still needs an audio-capability
table.

**Never reject on an unrecognised advertised entry.** Sink lists are huge and
vendor-specific. Parse what you understand; ignore the rest.

### 2.3 DeliveryPlan decision table

Evaluate in order; the first match wins.

| # | Condition | Plan |
|---|---|---|
| 1 | Container not in the device's container list | → rule 4/5 (remux or transcode) |
| 2 | Video codec unsupported by the device | → rule 5 (transcode video) |
| 3 | Video resolution or bitrate exceeds the device's ceiling | → rule 5 (transcode video, downscale) |
| 4 | Container wrong but all tracks are supported | **Remux** |
| 5 | Some track unsupported | **Transcode** — only the unsupported parts |

Within rule 5, per-stream:

| Stream | Supported? | Action |
|---|---|---|
| Video | yes, within limits | `Copy` |
| Video | codec unsupported | `Transcode` to H.264 (or HEVC if the device supports it) |
| Video | too large / too high bitrate | `Transcode` at the device's ceiling |
| Audio | yes | `Copy` |
| Audio | unsupported (DTS, TrueHD, Opus-on-Samsung) | `Transcode` to AC-3 or AAC |
| Audio | > 6 channels and device lacks Atmos | `Transcode` to AC-3 5.1 |
| Subtitles | target is Cast | `Native` (a WebVTT track) |
| Subtitles | device supports sidecar delivery | `Sidecar` |
| Subtitles | neither works | `Embed` (remux with the subtitle muxed in) |
| Subtitles | the subtitle is image-based, or nothing else works | `Burn` |
| Subtitles | none requested | `None` |

**DTS is unsupported by default on both vendors.** Samsung has had no DTS
decoder since ~2017/18. LG removed it from **all 2020 models** and restored it
on some 2023+ models — so LG's support is per-model-year and never
guaranteed. Unless the device provides positive evidence, plan an audio
transcode. See
[`DEVICE-COMPATIBILITY.md` §3.3](DEVICE-COMPATIBILITY.md#33-the-dts-situation-on-lg--per-model-year-not-per-brand)
and [ADR-018](DECISIONS.md#adr-018-treat-dts-as-unsupported-on-both-vendors-by-default).

Note that DTS **cannot be remuxed** to AC-3 — it is lossy to lossy. This is an
audio *transcode* with the video stream copied, not a container change.

**Resulting plan:**

```go
type DeliveryPlan struct {
    Mode           DeliveryMode   // Direct | Remux | Transcode | Unsupported
    Reason         string         // "Samsung TV cannot decode DTS-HD audio"
    VideoAction    Action         // Copy | Transcode
    AudioAction    Action         // Copy | Transcode
    SubtitleAction SubtitleAction // None | StyledOverlay | Native | Sidecar | Embed | Burn
    Target         TargetProfile  // codec, resolution, bitrate, audio codec
    Warnings       []string
}
```

The plan is shown to the user **before** playback. Example:

```
▶ Film Name.mkv  →  [TV] Living Room

   Mode:      Transcode (audio only)
   Reason:    This TV cannot decode DTS-HD audio.
   Video:     copied (HEVC 3840×2160 — supported)
   Audio:     DTS-HD 5.1 → AC-3 5.1
   Subtitles: sidecar .srt will be burned in

   [Play]  [Play without subtitles]  [Cancel]
```

---

## 3. Delivery modes in detail

### 3.1 Direct

The file is served byte-for-byte. The media server streams it with `Range`
support. Zero CPU.

Conditions: container supported, every track supported, within resolution and
bitrate limits.

**Caveat — MP4 faststart:** an MP4 whose `moov` atom is at the *end* of the
file cannot be streamed progressively; the TV must fetch the whole file before
it starts. Detect this with `ffprobe` (the `moov` position) and either:

- Remux with `-c copy -movflags +faststart` (cheap — a second pass, no
  re-encode), or
- Warn the user.

A useful `ffprobe` check: `ffprobe -v quiet -show_entries format=... ` does
not expose `moov` position directly. The practical approach is to remux
anything that is not already faststart — it is fast and lossless.

### 3.2 Remux

Re-container without re-encoding. `-c copy` for all streams.

| From | To | Why |
|---|---|---|
| MKV | MP4 | Some renderers dislike MKV; MP4 is the safest container |
| MKV | MPEG-TS | Needed for some strict DLNA profiles (`AVC_TS_MP_HD_AAC`) |
| MP4 | MP4 (faststart) | Move `moov` to the front |

Remux is cheap (I/O-bound, seconds for a large file) and lossless. Prefer it
over transcoding whenever the container is the only problem.

**Remux and audio:** if the source is MKV with DTS and the target is MP4 with
AC3, that is *not* a pure remux — it is a transcode of the audio track only,
with the video copied. ffmpeg expresses this as:

```
ffmpeg -i in.mkv -map 0:v -c:v copy -map 0:a -c:a ac3 -b:a 640k out.mp4
```

The distinction matters for the user's expectation and for the caching key.
Call this `Transcode` with `VideoAction: Copy`.

### 3.3 Transcode

**Video transcode (H.264 — the safe target):**

```
ffmpeg -hwaccel videotoolbox -i in.mkv \
  -c:v h264_videotoolbox -profile:v high -b:v 8M -maxrate 12M -bufsize 16M \
  -c:a aac -b:a 192k \
  -movflags +faststart \
  -f mp4 -
```

**Video transcode (HEVC — smaller, supported on both target brands):**

```
ffmpeg -hwaccel videotoolbox -i in.mkv \
  -c:v hevc_videotoolbox -q:v 60 -tag:v hvc1 \
  -c:a aac -b:a 192k \
  -movflags +faststart \
  -f mp4 -
```

**Audio-only transcode (the common case):**

```
ffmpeg -i in.mkv -map 0:v -c:v copy -map 0:a -c:a ac3 -b:a 640k \
  -movflags +faststart -f mp4 -
```

**Audio-only, no container change:**

```
ffmpeg -i in.mkv -map 0:v -c:v copy -map 0:a -c:a aac -b:a 192k -f matroska -
```

**With subtitles burned in:**

```
ffmpeg -i in.mkv -vf "subtitles=/path/to/sub.srt" \
  -c:v h264_videotoolbox -b:v 8M -c:a ac3 -b:a 640k -f mp4 -
```

`-c:s copy` is wrong when burning in — the subtitle stream becomes a video
filter.

**Hardware decode + encode (full GPU path on macOS):**

```
ffmpeg -hwaccel videotoolbox -hwaccel_output_format videotoolbox_vld \
  -i in.mkv \
  -vf "scale_vt=w=1920:h=-2:color_matrix=bt709:color_primaries=bt709:color_transfer=bt709" \
  -c:v h264_videotoolbox -b:v 6M -tag:v hvc1 -c:a copy -f mp4 -
```

---

## 4. Encoder selection

| Platform | Video | Notes |
|---|---|---|
| **Windows + NVIDIA** | `h264_nvenc`, `hevc_nvenc` | Primary Windows path. Also `av1_nvenc` on newer cards. |
| **Windows + Intel** | `h264_qsv`, `hevc_qsv` | Needs the Intel driver; `libvpl`/`oneVPL` in newer FFmpeg builds. |
| **Windows + AMD** | `h264_amf`, `hevc_amf` | Needs the AMD driver (`amfrt64.dll`). |
| macOS, Apple silicon | `h264_videotoolbox`, `hevc_videotoolbox` | Hardware media engine. `-q:v 50–70`; `-q:v` unavailable on some Intel. |
| macOS, Intel 2017+ | `h264_videotoolbox`, `hevc_videotoolbox` | |
| macOS, Intel 2011–2016 | `h264_videotoolbox` | H.264 only |
| Linux + NVIDIA | `h264_nvenc`, `hevc_nvenc` | |
| Linux + Intel iGPU | `h264_qsv`, `hevc_qsv` | |
| Linux + AMD | `h264_vaapi`, `hevc_vaapi` | |
| Any | `libx264`, `libx265` | Portable fallback. `libx265` for quality, `libx264` for compatibility. |

**Windows preference order:** NVENC → QSV → AMF → `libx264`. There is **no
VideoToolbox equivalent on Windows**; `h264_mf` (Media Foundation) is
available everywhere but is lower quality and less flexible, so it is not in
the preference list.

**Detection:** probe `ffmpeg -encoders` at startup, cache the result, and
select in preference order. Allow a config override.

```powershell
# Windows
ffmpeg -hide_banner -encoders | Select-String "nvenc|qsv|amf|vaapi"
```

```bash
# Unix
ffmpeg -hide_banner -encoders | grep -E "nvenc|qsv|amf|vaapi|videotoolbox"
```

**A hardware encoder can disappear at runtime.** A driver update can remove
NVENC support mid-session. The pipeline must detect the encoder failing and
fall back to `libx264` rather than aborting the cast.

**Windows caveat — the "full" ffmpeg build.** The "essentials" builds omit
hardware encoders. Use the gyan.dev or BtbN full/GPL build. See
[`WINDOWS.md` §4](WINDOWS.md#4-ffmpeg-on-windows).

**Windows caveat — NVENC in a container.** NVENC inside a container requires
the NVIDIA Container Toolkit to inject the driver libraries. Another reason
to run natively on Windows.

### 4.1 Process management and file locking on Windows

Windows has no POSIX process groups, so the process-lifecycle rules differ:

| Rule | Reason |
|---|---|
| Always `Wait()` on the process | A killed process lingers as a handle until waited. Leaked handles are worse on Windows. |
| `Process.Kill()` does not kill children | No process-group semantics. ffmpeg rarely spawns children, but the code must not assume POSIX behaviour. |
| Use `taskkill /T /F /PID <pid>` as a fallback | Kills the tree when one exists. |

**File locking is a common real-world failure.** On Windows, a file open in
another program cannot be opened by ffmpeg — the error is *"The process cannot
access the file because it is being used by another process."* The file may be
open in VLC, or still downloading.

1. Distinguish a **sharing violation** from a parse error, and report it
   plainly: *"This file is open in another program. Close it and try again."*
2. `ffprobe` fails the same way — a probe failure must not be reported as
   "unsupported format".
3. **Do not hold the source file open for the whole session.** Open, read the
   range, close. This narrows the window during which StreamCast blocks other
   software, and means StreamCast is not what prevents the user from deleting
   the file.

See [`WINDOWS.md` §6](WINDOWS.md#6-file-locking--a-common-windows-failure).

**Quality caveat:** at equal bitrate, VideoToolbox output is typically worse
than `libx264`/`libx265` at the same settings — the hardware encoder has
limited lookahead. At equal VMAF it needs a higher bitrate. This is an
acceptable trade for the speed; document it and let users force software
encoding via config.

**VideoToolbox specifics:**
- HEVC in MP4 needs `-tag:v hvc1` (not `hev1`) for Apple device compatibility.
- `hevc_videotoolbox` does not preserve Dolby Vision or HDR10 mastering
  metadata.
- `-hwaccel videotoolbox` decodes on the GPU; frames may still be copied back
  to system memory, which is fine for the encoder.
- macOS 26+ exposes `variable_bit_rate`, `preset`, and `constant_quality_factor`
  in FFmpeg 8.x — nice but not required.

### Audio encoder selection

| Target | Codec | Why |
|---|---|---|
| Universal | AAC | Supported everywhere, both brands |
| Samsung-friendly | AC3 (`ac3`) | Dolby Digital; the classic DLNA companion codec |
| Samsung-friendly, higher quality | E-AC3 (`eac3`) | Dolby Digital Plus; supported on modern sets |
| Atmos source, device supports it | keep E-AC3 | |
| Lossless source, cheap | Opus | Only LG (and Samsung MKV) support it |

**Rule:** if the source audio is DTS/TrueHD, transcode to **AC-3** first (it is
the most universally supported and handles 5.1 well). Fall back to AAC for
sources above 5.1 channels when the device cannot do Atmos.

---

## 5. HDR and colour

| Situation | Handling |
|---|---|
| SDR source, SDR TV | Nothing |
| HDR source, HDR TV | Pass through, if the device supports the codec and the profile |
| HDR source, SDR TV | **Tone-map.** On macOS use `scale_vt` with Apple's tonemap curve; on other platforms use `zscale` (needs `libzimg`). |
| Dolby Vision Profile 7/8 | Has an HDR10 fallback — passes through on most sets |
| Dolby Vision Profile 5 | **No fallback.** Must tone-map to SDR or transcode to HDR10. |

Tone-mapping with `zscale`:

```
-vf "zscale=t=linear:npl=100,format=gbrpf32le,zscale=p=bt709,tonemap=tonemap=hable:desat=0,zscale=t=bt709:m=bt709:r=tv,format=yuv420p"
```

Tone-mapping with `scale_vt` (macOS, much faster):

```
-vf "scale_vt=w=1920:h=-2:color_matrix=bt709:color_primaries=bt709:color_transfer=bt709"
```

---

## 6. Subtitles

Subtitle handling is a **first-class feature** with its own design. See
[`SUBTITLES.md`](SUBTITLES.md) for the full treatment.

The short version, from the transcoding layer's point of view:

| Delivery | Cost | When |
|---|---|---|
| **Native track** (Cast WebVTT) | Free | The target is a Cast receiver. |
| **Sidecar** (`text/srt` + `CaptionInfo.sec` + `sec:CaptionInfoEx`) | Free | The device model supports it. |
| **Remux with the subtitle embedded** | Seconds, lossless | **The DLNA default.** Far more compatible than sidecar. |
| **Burn-in** | A full video re-encode | The universal last resort. |

**The `SubtitleAction` in a delivery plan is one of:**

| Action | Meaning |
|---|---|
| `None` | No subtitles requested. |
| `StyledOverlay` | Composited into a live video stream with the user's style. Requires a video re-encode. |
| `Native` | Delivered as a separate track by the protocol (Cast). |
| `Sidecar` | Served as a separate URL with the vendor's headers (DLNA). |
| `Embed` | Remuxed into the container. A remux, not a transcode. |
| `Burn` | Rendered into the video. Requires a video re-encode. |

**The remux-with-embedded-subtitle path is the important one**, because it is
both cheap and far more reliable than sidecar delivery:

```
ffmpeg -i movie.mkv -i subs.srt \
  -map 0:v -map 0:a -map 1:0 \
  -c copy -c:s srt \
  -metadata:s:s:0 language=eng \
  output.mkv
```

**Burn-in** is the fallback that always works, and it is the most expensive
operation in the system:

```
ffmpeg -i in.mkv \
  -vf "subtitles='sub.srt':force_style='FontSize=24,Outline=2,MarginV=60'" \
  -c:v h264_nvenc -b:v 8M -c:a ac3 -b:a 640k -movflags +faststart -f mp4 -
```

Two traps in the burn-in path:

1. **The `subtitles` filter parses its argument as a filter graph.** A Windows
   path like `D:\Movies\Arrival.srt` breaks on both the colon and the
   backslashes. Stage the subtitle at a simple ASCII path first — see
   [`SUBTITLES.md` §5.3](SUBTITLES.md#53-the-windows-path-problem).
2. **A missing font fails quietly.** libass substitutes a default and only
   logs a warning. Verify a font exists before starting.

Google Cast is genuinely better here: the receiver accepts a separate WebVTT
URL and renders it natively, with switchable tracks and no re-encode.

---

## 7. Streaming a transcode (not a file)

A live transcode is a pipe, not a file:

```
ffmpeg ... -f mp4 -   →  stdout  →  HTTP chunked response  →  TV
```

Consequences:

| Concern | Handling |
|---|---|
| Unknown length | Omit `Content-Length`; use chunked transfer encoding. Set `Accept-Ranges: none`. |
| Seeking | Not supported in this mode. On `Seek`, kill the process and restart it with `-ss <target>` before `-i`. |
| `DLNA.ORG_OP` | Declare `00` (no seek) or `01` (byte-range) only if genuinely implemented. Prefer `00` and be honest. |
| `DLNA.ORG_CI` | Set to `1` — the content is transcoded. |
| `DLNA.ORG_FLAGS` | Use the live/streaming value: `8D300000000000000000000000000000`. |
| Startup delay | The TV may show a spinner until the first bytes arrive. Pre-roll the transcode slightly to reduce it. |
| Format | Use MPEG-TS for live-ish streams — it starts faster than MP4 and is more forgiving. MP4 requires a `moov` atom, which a pipe cannot produce until the end. **This is why TS is the right live container.** |

**Important:** for a *file* that needs only an audio transcode, prefer
**remuxing to a file first** (fast, seconds) and then serving it as a
seekable file. Only fall back to a live pipe when the operation is genuinely
progressive — e.g. burning in subtitles, where a full pass is needed anyway.

So the default strategy is:

```
Can this be done as a file operation?
  ├── Yes → produce a cached artifact, then serve it as Direct. Fast + seekable.
  └── No  → live pipe (TS, chunked, no seek).
```

---

## 8. Caching

Cache artifacts on disk, keyed by:

```
sha256( source path | size | mtime | target profile hash | action hash )
```

| Action | Cacheable | Note |
|---|---|---|
| Remux | Yes | Cheap; cache it |
| Audio-only transcode | Yes | Cheap; cache it |
| Full video transcode | Yes, but large | Cache with an LRU size cap |
| Burn-in | Yes | Expensive; cache it |

**Cache directory:** `~/.cache/streamcast` (configurable).
**Default cap:** 20 GB. Evict by least-recently-used.
**Display:** the UI shows "cached" vs "transcoding (3:12 remaining)".

**Progressive refinement:** start streaming the live pipe immediately, and
write the same output to the cache file. If the user stops early, the partial
file is discarded; if it completes, the next cast is instant.

---

## 9. Performance expectations

On an Apple silicon Mac with VideoToolbox:

| Operation | 1080p | 4K |
|---|---|---|
| Remux | ~1× realtime (I/O bound) | ~1× realtime |
| Audio-only transcode | ~50× realtime | ~50× realtime |
| HEVC → H.264 (VideoToolbox) | ~10× realtime | ~3× realtime |
| Burn-in subtitles (HEVC → H.264) | ~5× realtime | ~1.5× realtime |

A 2-hour film at 4K with subtitle burn-in takes roughly 80 minutes. This is
why burn-in is opt-in and cached.

---

## 10. Testing the negotiation

**Property tests:**

1. If the video codec is in the device's supported set and the resolution and
   bitrate are within limits, then `plan.VideoAction == Copy`.
2. `plan.Mode == Direct` implies no ffmpeg process is started.
3. `plan.Mode == Transcode` implies at least one stream has
   `Action == Transcode`.
4. The `Target` profile is always within the device's limits.

**Table tests:** a matrix of (device profile × source probe) → expected plan.
Cover at minimum: every codec in the matrix above, both brands, the DTS case,
the Opus-on-Samsung case, TrueHD, 4K HEVC on a 1080p-only profile, and
bitrate-ceiling cases.

**Integration test:** transcode a 10-second generated fixture and assert the
output codec, container, and that the process is reaped after the session
ends.
