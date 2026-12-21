# StreamCast — Subtitles

How StreamCast finds, converts, delivers, and renders subtitles.

---

## 1. The problem in one paragraph

There is **no standard way to tell a TV to show a subtitle track**.

UPnP AV has no "set subtitle track" verb. `SetAVTransportURI` takes one URI.
So each protocol has its own non-standard workaround, each vendor has its own
quirks, and some devices simply cannot display subtitles at all. Subtitles
therefore cannot be a simple "attach a file and hope" feature — the delivery
path depends on the protocol, the vendor, the model year, and the file format.

**The honest summary:**

| Path | Works on | Quality | Cost |
|---|---|---|---|
| **Sidecar** (file next to the media) | Some Samsung/LG models only | TV's own styling | Free |
| **Embedded text** (in the MKV/MP4) | Most TVs | TV's own styling | Free |
| **Cast WebVTT track** | Cast receivers | Native, switchable | Free |
| **Styled overlay** (we composite it) | **Every TV, always** | **Ours to control** | A live video re-encode |
| **Burn-in** (written into a file) | Every TV | Ours to control | A file re-encode, minutes |

### The styling problem

The user needs to configure subtitle **font, size, and colour**. That
requirement collides with a hard fact:

> "There is no specification of how to do subtitles right, neither in UPnP or
> DLNA. It ultimately is a question of how DMR wants the subtitles to be."
> — [Stack Overflow](https://stackoverflow.com/questions/14305855/c-dlna-subtitle-display-implementation-with-platinium-library)

**A DLNA renderer draws the subtitles itself, with its own settings, and
there is no protocol-level control over that.** Universal Media Server's
extensive styling options (font scale, outline, blur, margin, colour) apply
only to subtitles *it* renders while transcoding — they have no effect on
subtitles a renderer draws.

So there are two answers, and StreamCast offers both:

**Default: native rendering.** The subtitle goes to the TV and the TV draws
it. Fast, no re-encode, instant start, works everywhere. The styling is
whatever the TV provides.

**On request: the styled overlay.** StreamCast composites the subtitle layer
into the video itself, live, using the user's style settings, and serves the
result as an ordinary video stream. The TV plays a plain video and has no
idea the subtitles are there.

**The overlay is not burn-in.** Burn-in writes subtitles into the pixels of a
*file*, permanently. The overlay composites the layer into a *live stream* at
play time, so the style settings apply at the moment of casting and
switching tracks restarts a render rather than a file conversion.

**Rejected: styling via ASS/SSA.** Sending a styled ASS file and hoping the
TV honours it is unreliable — the styling is frequently printed as literal
text on the screen.

See [ADR-028](DECISIONS.md#adr-028-native-subtitle-rendering-by-default-a-styled-live-overlay-on-request).

---

## 2. Subtitle sources

### 2.1 Sidecar files

A subtitle file next to the media, named to match it.

| Media | Subtitle |
|---|---|
| `Arrival (2016).mkv` | `Arrival (2016).srt`, `Arrival (2016).en.srt`, `Arrival (2016).pt-BR.srt` |

**Matching rules, in order:**

1. **Exact** — `basename.srt`
2. **Language-tagged** — `basename.<lang>.srt`, `basename.<lang>-<region>.srt`
3. **Forced** — `basename.<lang>.forced.srt`
4. **Specials** — `basename.specials.srt`

Language tags follow the BCP-47 convention: `en`, `pt`, `pt-BR`, `zh-Hans`,
`zh-Hant`. Normalise case for comparison (`EN` ≡ `en`).

**A sidecar file is discovered by the library scanner**, not at cast time, so
the UI can show available subtitle tracks before playback.

### 2.2 Embedded tracks

Subtitle streams muxed into the container.

| Container | Text formats | Image formats |
|---|---|---|
| MKV | SubRip, ASS/SSA, WebVTT, PJS, SubStation | PGS (`.sup`), VobSub, DVDSub |
| MP4 | `mov_text`, `tx3g` | — |
| WebM | WebVTT | — |

`ffprobe` reports each embedded stream with its language, title, and codec.
The user can pick which one to use.

### 2.3 Supported input formats

| Format | Extension | Notes |
|---|---|---|
| SubRip | `.srt` | The baseline. Universal input support. |
| WebVTT | `.vtt` | Required by Cast. |
| SubStation Alpha | `.ass`, `.ssa` | Styled. Needs conversion for most targets. |
| SubRip with styling | `.srt` | Style info is often lost; treated as plain SRT. |
| MicroDVD | `.sub` | Time-based; needs conversion. |
| Timed Text | `.ttml`, `.xml`, `.dfxp` | Needs conversion. |
| PJS | `.pjs` | Japanese; needs conversion. |
| VobSub | `.idx` + `.sub` | Bitmap; needs conversion or burn-in. |
| PGS | `.sup` | Bitmap; needs conversion or burn-in. |

**The library scanner identifies subtitle files** by extension and validates
them with a quick parse, so a `.sub` that is actually a VobSub index is
detected as such.

### 2.4 Conversion

Everything that is not already SubRip or WebVTT is converted with ffmpeg:

```bash
# ASS/SSA → WebVTT
ffmpeg -i input.ass output.vtt

# MicroDVD → SRT
ffmpeg -i input.sub output.srt

# TTML → WebVTT
ffmpeg -i input.ttml output.vtt
```

**SubRip → WebVTT** is not a plain copy — WebVTT requires a `WEBVTT` header
and uses `,` instead of `.` in timestamps. ffmpeg handles it:

```bash
ffmpeg -i input.srt output.vtt
```

**Character encoding.** Sidecar files are frequently not UTF-8 — Latin-1 and
Windows-1252 are common. The converter detects the encoding, converts to
UTF-8, and strips a BOM. The served subtitle is always UTF-8.

**This is not hypothetical.** A real Portuguese subtitle from a real library
was ISO-8859-1, containing `0 que vê?`. Served verbatim with a UTF-8
charset, the TV renders `0 que vê?` — the accents are lost.

The detection works like this:

1. A UTF-8 BOM is definitive.
2. Bytes that are valid UTF-8 are UTF-8.
3. Bytes in the 0x80–0x9F range mean Windows-1252, whose printable
   characters are typographic quotes and dashes.
4. Everything else is Latin-1, which maps every byte.

The conversion happens **once**, when the subtitle is registered, so the
serving path is a plain byte copy. The file on disk is never modified.

The result is converted to **WebVTT**, because that is the format Cast
requires and it is universally understood. A `.srt` file is served as WebVTT
with `Content-Type: text/vtt; charset=utf-8`.

---

## 3. Delivery by protocol

### 3.1 DLNA — the `<res>` element

A DLNA renderer is told about subtitles through the DIDL-Lite metadata, using
a **second `<res>` element** with a subtitle content type:

```xml
<DIDL-Lite xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/"
           xmlns:dc="http://purl.org/dc/elements/1.1/"
           xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/"
           xmlns:sec="http://www.sec.co.kr/">
  <item id="0" parentID="0" restricted="1">
    <dc:title>Arrival</dc:title>
    <upnp:class>object.item.videoItem.movie</upnp:class>
    <res protocolInfo="http-get:*:video/mp4:*"
         size="1073741824"
         duration="0:02:00:00.000">http://192.168.1.10:PORT/m/tok/res</res>
    <res protocolInfo="http-get:*:text/srt:*">http://192.168.1.10:PORT/m/tok/sub</res>
  </item>
</DIDL-Lite>
```

The subtitle `<res>` needs no `duration` or `size`. Some renderers want the
`protocolInfo` to be `application/x-srt` instead of `text/srt` — try both.

### 3.2 DLNA — Samsung's `sec:CaptionInfoEx`

Samsung does not use the standard `<res>` element for sidecar subtitles. It
uses a **non-standard DIDL-Lite extension**:

```xml
<sec:CaptionInfoEx sec:type="srt"
                   protocolInfo="http-get:*:application/x-srt:*"
                   xmlns:sec="http://www.sec.co.kr/">
  http://192.168.1.10:PORT/m/tok/sub
</sec:CaptionInfoEx>
```

This element goes **inside the `<item>`**, alongside the video `<res>`.

**Important:** the `sec` namespace must be declared on the `<DIDL-Lite>` root
element — `xmlns:sec="http://www.sec.co.kr/"`.

### 3.3 DLNA — the `CaptionInfo.sec` response header

The subtitle URL must also serve the right headers:

```http
HTTP/1.1 200 OK
Content-Type: text/srt; charset=utf-8
Content-Length: 48213
Accept-Ranges: bytes
CaptionInfo.sec: ServiceName=Samsung;ServiceType=Sec;Name=English;Type=Subtitle
```

**`CaptionInfo.sec` is what makes a Samsung TV actually fetch the file.**
Serving the subtitle URL correctly but omitting this header is the most
common reason "the TV knows about the subtitle and ignores it".

### 3.4 What the real TV actually does

Measured against a Samsung Q80 (`QN55Q80TAGXZD`) serving a real movie with a
real sidecar subtitle:

```
GET  /m/<token>/<movie>              ua=""
GET  /m/<token>/<subtitle>           ua=DLNA-Host
GET  /m/<token>/<movie>  Range: bytes=0-
GET  /m/<token>/<movie>  Range: bytes=92160-
```

Three things this settles:

1. **The subtitle is fetched as a separate request**, with the User-Agent
   `DLNA-Host`. It is not fetched as part of the media.
2. **`SEC_` was not required.** The research said some Samsung firmware needs
   a `SEC_` User-Agent on subtitle requests. This TV used `DLNA-Host` and the
   subtitle was fetched successfully. The `SEC_` workaround is kept as a
   fallback for other models, but it is not universally required.
3. **The video is fetched in small ranges** — 2 KiB, 64 KiB, 96 KiB
   granularity depending on the phase. A large file over a slow link stays in
   `TRANSITIONING` for a while before it starts playing. That is the renderer's
   behaviour, not a failure.

### 3.5 The critical detail: the HTTP request must look right

Jellyfin's DLNA plugin had a long-running bug where external SRT subtitles
never appeared on Samsung TVs (2022–2023 models), even with the DIDL-Lite
metadata correct. The eventual fix was in the **HTTP response**, not the
metadata.

The requirements for the subtitle response, all of which must hold:

| Requirement | Why |
|---|---|
| `Content-Type: text/srt` (or `application/x-srt`) | The TV checks the MIME type before parsing. |
| A correct, non-zero `Content-Length` | A zero or missing length means the TV rejects the file. |
| `Accept-Ranges: bytes` | Some firmware requires range support on subtitle files too. |
| `CaptionInfo.sec` present | Samsung's trigger to fetch the file. |
| **The response must not be chunked** | Some Samsung firmware mis-parses chunked responses for subtitles. Send a definite length. |
| **The `User-Agent` request header must contain `SEC_`** | Some Samsung renderers branch on the request's User-Agent. |

This last one is why Jellyfin's device profiles include:

```xml
<HttpHeaderInfo name="User-Agent" value="SEC_" match="Substring" />
```

**Practical consequence:** StreamCast should send a User-Agent containing
`SEC_` on subtitle requests. It is a compatibility measure for a specific
vendor, and it must be documented as such — see [ADR-026](DECISIONS.md#adr-026-subtitle-delivery-is-vendor-specific-by-nature).

### 3.5 DLNA — what the TV can actually do

| Device | External sidecar | Embedded text | Embedded image | Notes |
|---|---|---|---|---|
| Samsung Tizen 2015–2017 | Sometimes | Sometimes | No | Needs `CaptionInfo.sec`; behaviour varies by model year |
| Samsung Tizen 2018+ | With `sec:CaptionInfoEx` | Sometimes | No | The `CaptionInfoEx` element is the modern path |
| Samsung Tizen 2022–2023 | Inconsistent | Sometimes | No | The hardest case; the HTTP details above matter |
| LG webOS | Via `pv:subtitleFileUri` | Sometimes | No | Panasonic-style extension; LG support varies |
| Generic DLNA | Rarely | Sometimes | No | |

**Embedded text subtitles inside an MKV are the most widely supported
option on Samsung and LG** — more reliable than sidecar files on many
models. When a sidecar cannot be delivered, **muxing the subtitle into the
file** is the reliable alternative.

### 3.6 DLNA — muxing into the container

Instead of sidecar delivery, the subtitle is embedded into the media stream.
This is more reliable on many TVs because it requires no vendor extension.

```bash
# Copy video and audio, add the subtitle as a text track
ffmpeg -i movie.mkv -i subs.srt \
  -map 0:v -map 0:a -map 1:0 \
  -c:v copy -c:a copy -c:s srt \
  -metadata:s:s:0 language=eng \
  output.mkv
```

This is a **remux**, not a transcode — fast and lossless. The result is a new
file that plays natively with subtitles on almost any TV.

**This is the recommended DLNA subtitle strategy:** remux with the subtitle
embedded, rather than burn-in. It costs seconds rather than minutes, and it
keeps the subtitle as text (selectable, translatable, small).

### 3.7 Google Cast — WebVTT tracks

Cast has the best subtitle support of the three protocols, because the
receiver is a web player.

The subtitle is a **separate track** in the `LOAD` payload:

```json
{
  "type": "LOAD",
  "requestId": 2,
  "sessionId": "streamcast-abc123",
  "source": {
    "type": "url",
    "url": "http://192.168.1.10:PORT/m/tok/res",
    "contentType": "video/mp4",
    "metadata": { "metadataType": 0, "title": "Arrival" }
  },
  "tracks": [
    {
      "trackId": 1,
      "type": "TEXT",
      "trackType": "TEXT",
      "trackContentType": "text/vtt",
      "trackContentId": "http://192.168.1.10:PORT/m/tok/sub",
      "subtype": "SUBTITLES",
      "name": "English",
      "language": "en-US",
      "trackDisplayName": "English"
    }
  ],
  "activeTrackIds": [1],
  "mediaSessionId": 1,
  "autoplay": true
}
```

**Requirements:**

| Requirement | Detail |
|---|---|
| **Format must be WebVTT** | Cast does not accept SRT, ASS, or SUB. Only `text/vtt`. |
| **CORS headers required** | The subtitle resource must send `Access-Control-Allow-Origin: *`. This is a web-platform requirement, and it is mandatory. |
| The track must be **activated** | `activeTrackIds: [1]` in `LOAD`, or a separate `EDIT_TRACKS_INFO` message. |
| Changing tracks later | `EDIT_TRACKS_INFO` with the new `activeTrackIds`. |

**Cast's track controls are a genuine advantage:** the user can switch
subtitle languages and turn subtitles on and off from the StreamCast UI, and
the change is instant — no re-render, no re-encode.

### 3.8 AirPlay

AirPlay video passes a URL to the receiver's own player. Subtitle support is
receiver-dependent and not standardised. Treat it as **unsupported** in v1,
and fall back to burn-in if the user asks for subtitles on an AirPlay target.

---

## 4. The delivery decision

```
                    ┌─────────────────────────────┐
                    │ User wants subtitles        │
                    └──────────────┬──────────────┘
                                   ▼
              ┌────────────────────────────────────┐
              │ Is there a subtitle source?        │
              │ (sidecar / embedded / user-chosen) │
              └──────────────────┬─────────────────┘
                                 │ no → none
                                 ▼
              ┌────────────────────────────────────┐
              │ Did the user ask for CUSTOM       │
              │ STYLING (font/size/colour)?       │
              └───┬──────────────────────────┬────┘
                  │ no                       │ yes
                  ▼                          ▼
        ┌───────────────────┐     ┌──────────────────────┐
        │ Target protocol?  │     │  Styled overlay      │
        └──┬─────────┬──────┘     │  (live composite)    │
           │         │            └──────────┬───────────┘
        Cast       DLNA                       │
           │         │                        ▼
           ▼         ▼              ┌──────────────────────┐
      WebVTT +  ┌──────────────┐     │ Render the subtitle  │
      CORS +    │ Can the TV   │     │ layer over the video │
      track     │ do sidecar?  │     │ with libass, using   │
                 └──┬────────┬──┘     │ the user's style     │
              yes │        │ no       └──────────────────────┘
                  ▼        ▼
           sidecar    ┌────────────┐
           + headers  │ Remux with │  ← preferred
                      │ the sub    │
                      │ embedded   │
                      └─────┬──────┘
                            │ remux fails
                            ▼
                      ┌────────────┐
                      │  Burn-in   │
                      └────────────┘
```

**The rules, in priority order:**

1. **Styled overlay** when the user asked for custom styling. The only path
   that gives deterministic control over font, size, and colour.
2. **Cast → WebVTT track.** Native and switchable; the receiver's own
   styling applies.
3. **DLNA → sidecar**, if the device model supports it, with the full header
   set. Native and free.
4. **DLNA → remux with the subtitle embedded.** Lossless, fast (seconds),
   and works on far more TVs than sidecar delivery. **This is the DLNA
   default** when no custom styling was asked for.
5. **DLNA → burn-in.** The universal last resort, and the only option for an
   image-based subtitle track.

**Burn-in is never the first choice.** A remux that embeds the subtitle is
seconds of work and is far more reliable than sidecar delivery.

---

## 5. Burn-in

### 5.1 When it happens

Burn-in renders the subtitle into the video pixels. The TV has nothing to
decide — the subtitles are part of the picture. It works on **every** device.

It is expensive: a full video re-encode.

### 5.2 The command

```bash
ffmpeg -i movie.mkv \
  -vf "subtitles='D\:/Movies/Arrival.srt':force_style='FontName=Arial,FontSize=24,PrimaryColour=&H00FFFFFF,OutlineColour=&H80000000,BorderStyle=1,Outline=2,Shadow=0,Alignment=2,MarginV=60'" \
  -c:v h264_nvenc -preset p4 -b:v 8M -maxrate 12M -bufsize 16M \
  -c:a copy \
  -movflags +faststart \
  output.mp4
```

### 5.3 The Windows path problem

**`subtitles=` is a filter argument, so its value is parsed as a filter
graph.** A Windows path like `D:\Movies\Arrival.srt` breaks it twice:

1. The colon after `D` is read as a filter separator.
2. The backslashes are read as escape characters.

**On Windows the path must be escaped.** The rules:

| Character | Escape |
|---|---|
| `\` | `\\` |
| `:` | `\` |
| `'` | `\'` |

So `D:\Movies\Arrival.srt` becomes `D\\:\\\\Movies\\\\Arrival.srt` inside a
single-quoted filter argument — which is horrible and easy to get wrong.

**Better approach: copy or symlink the subtitle to a simple path first.**
On Windows, use a short, simple, ASCII-only working path:

```
C:\Users\<user>\AppData\Local\Temp\streamcast\sub.srt
```

and reference that. This removes the escaping problem entirely and is what
StreamCast should do.

**The same applies to the comma in `force_style` values** — the whole
`force_style` block must be wrapped so its commas are not treated as filter
separators.

### 5.4 Fonts

The `subtitles` filter uses **libass**, which needs a font.

| Platform | Font source |
|---|---|
| Windows | System fonts. `C:\Windows\Fonts`. |
| macOS | System fonts, plus `fontconfig` shims. |
| Linux | `fontconfig`; install `fonts-dejavu` or similar. |

**A missing font is a common failure** and the log message is unhelpful —
libass often reports "fontconfig error" but continues with a substituted font.
StreamCast must:

- Verify a usable font exists before starting a burn-in.
- Ship a known-good fallback font? No — licensing. Instead, verify that the
  system has *any* usable font and report clearly if not.
- Allow the user to specify a font file path in the config, which is then
  passed via `fontsdir=`.

```yaml
subtitles:
  burn:
    font: ""               # font name, e.g. "Arial"
    font_file: ""          # a .ttf path, passed via fontsdir=
    size: 24
    outline: 2
    margin_v: 60
    primary_colour: "&H00FFFFFF"
    outline_colour: "&H80000000"
    alignment: 2           # 2 = bottom centre
```

### 5.5 Caching

A burn-in result is expensive, so it must be cached:

```
cache key = sha256( source path | size | mtime | subtitle content hash | style hash | encoder id )
```

The style is part of the key: changing the font size invalidates the cache.

**Progressive refinement:** start streaming the live transcode immediately and
write the same output to the cache file. If the user stops early, the partial
file is discarded. If it completes, the next cast is instant.

### 5.6 Timing offset

Some subtitles are out of sync. A user-adjustable offset is a small feature
with a large effect on satisfaction:

```bash
-vf "subtitles=sub.srt:setpts=PTS+2/TB"     # delay by 2 seconds
```

The offset is applied when the subtitle file is *prepared* (converted), not
at burn time, so it works for sidecar delivery too. The UI exposes a slider
in ±0.5 s steps.

---

## 5a. Subtitle styling

The styled overlay is the only path that gives deterministic control over
how subtitles look. The style model maps directly onto libass's
`force_style` overrides, which is what ffmpeg's `subtitles` filter accepts.

### 5a.1 The style model

```go
type Style struct {
    // FontFamily is the font name, e.g. "Arial". Empty means the
    // renderer's default.
    FontFamily string

    // FontFile is an explicit font file path, passed via fontsdir=
    // so libass can find it. Needed on Windows, where a name alone is
    // often not enough.
    FontFile string

    // Size is the font size in points, scaled by the video height.
    // libass's relative sizing is used so the result is resolution
    // independent.
    Size float64

    // PrimaryColour is the text colour, as 0xAARRGGBB.
    PrimaryColour uint32

    // OutlineColour is the outline colour, as 0xAARRGGBB.
    OutlineColour uint32

    // BackColour is the opaque box colour, as 0xAARRGGBB.
    BackColour uint32

    // Outline is the outline thickness in pixels.
    Outline float64

    // Shadow is the shadow depth in pixels.
    Shadow float64

    // Bold and Italic are the ASS style flags.
    Bold  bool
    Italic bool

    // Alignment is the ASS alignment: 2 is bottom centre.
    Alignment int

    // MarginV is the vertical margin in pixels from the bottom.
    MarginV int

    // MarginH is the horizontal margin in pixels.
    MarginH int
}
```

**Colours are stored as `0xAARRGGBB`** — the same form libass uses — so
there is no conversion at render time and no chance of the alpha channel
being misinterpreted.

### 5a.2 The defaults

```go
// DefaultStyle is a readable default: white text with a dark outline,
// which stays legible over both bright and dark scenes.
var DefaultStyle = Style{
    FontFamily:    "",
    Size:          24,
    PrimaryColour: 0x00FFFFFF, // opaque white
    OutlineColour: 0x80000000, // half-transparent black
    BackColour:    0x00000000, // fully transparent
    Outline:       2,
    Shadow:        0,
    Alignment:     2, // bottom centre
    MarginV:       60,
    MarginH:       0,
}
```

The outline is what makes white text legible on a white scene, so it is on
by default rather than left to the user.

### 5a.3 Rendering it

The style is applied through ffmpeg's `subtitles` filter, which uses libass:

```
-vf "subtitles='sub.srt':force_style='FontName=Arial,FontSize=24,PrimaryColour=&H00FFFFFF,OutlineColour=&H80000000,BorderStyle=1,Outline=2,Shadow=0,Alignment=2,MarginV=60,MarginH=0'"
```

Two escaping rules that will bite if they are forgotten:

1. **The `force_style` block contains commas**, which the filter parser
   treats as separators. The whole block must be quoted so its contents
   cannot terminate it early.
2. **A Windows path breaks the filter argument.** A path like
   `D:\Movies\Arrival.srt` contains a colon (read as a filter separator)
   and backslashes (read as escapes). See §5.3 for the workaround.

The style is part of the **cast request**, not a global preference, so two
different casts can use different styles — and a per-language override is
possible.

### 5a.4 Where the style is edited

In the admin UI, in the cast panel: a font picker, a size slider, colour
swatches for the text, outline, and background, and a live preview rendered
in the browser using the same values. The preview uses a CSS approximation
of the libass result; it is close enough to be useful and costs nothing.

---

## 6. Remux with embedded subtitles

The DLNA default. Fast, lossless, and far more compatible.

```bash
# SRT into MKV
ffmpeg -i movie.mkv -i subs.srt \
  -map 0:v -map 0:a -map 1:0 \
  -c copy -c:s srt \
  -metadata:s:s:0 language=eng \
  -metadata:s:s:0 title=English \
  output.mkv

# SRT into MP4 (mov_text)
ffmpeg -i movie.mp4 -i subs.srt \
  -map 0:v -map 0:a -map 1:0 \
  -c:v copy -c:a copy -c:s mov_text \
  -metadata:s:s:0 language=eng \
  output.mp4
```

**Constraints:**

| Target | Subtitle codec | Notes |
|---|---|---|
| MKV | `srt`, `ass`, `webvtt` | Text only. |
| MP4 | `mov_text` | Text only. `tx3g` is Apple's variant. |
| MPEG-TS | `dvb_subtitle`, `dvbsub` | Rarely wanted. |

**Image subtitles (PGS, VobSub) cannot be muxed as text.** They must either
be converted to text (impossible — they are bitmaps) or burned in.

**The remux output is cached**, keyed by source + subtitle + target container.
It is cheap enough that caching is optional, but a cache avoids a re-mux on
every cast.

---

## 7. The library's role

The library scanner discovers subtitle files and associates them with media
items, so the UI can offer them.

### 7.1 Schema additions

```sql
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
```

### 7.2 Discovery

During the scan:

1. For every media file, look for sidecar files using the matching rules
   (§2.1).
2. Read the embedded tracks from the `ffprobe` result.
3. Store both in the `subtitle` table.
4. Deduplicate: a sidecar `.srt` and an embedded SubRip track with the same
   language are two tracks; the UI shows them separately but prefers the
   sidecar, because it can be offset and converted independently.

### 7.3 The UI

In the item detail panel, a **Subtitles** section lists every available
track:

```
Subtitles
  ● English              [sidecar · SRT]      ← selected
  ○ English (SDH)        [embedded · SubRip]
  ○ Portuguese (Brasil)  [sidecar · SRT]
  ○ Forced               [sidecar · SRT]
  ─────────────────────────────────────────
  Delivery:  Remux (embed subtitle)
             Fast, lossless. Works on most TVs.

  Offset:   [ 0.0 s ]  ◀───●──────▶
```

**When the user changes the subtitle track mid-playback**, StreamCast
re-issues `SetAVTransportURI` with the new subtitle. On Cast this is
instant (`EDIT_TRACKS_INFO`); on DLNA it restarts playback at the current
position.

### 7.4 Downloaded subtitles

Out of scope for v1, but the schema has the columns for it (`is_external`).
See §10.

---

## 8. The media server endpoints

The subtitle URL is served by the same media server, under the same session
token, as an opaque resource ID.

```http
GET /m/<token>/<subtitle-resource-id>
```

**Response headers for DLNA/Samsung:**

```http
HTTP/1.1 200 OK
Content-Type: text/srt; charset=utf-8
Content-Length: 48213
Accept-Ranges: bytes
CaptionInfo.sec: ServiceName=Samsung;ServiceType=Sec;Name=English;Type=Subtitle
Connection: close
```

**Response headers for Cast:**

```http
HTTP/1.1 200 OK
Content-Type: text/vtt; charset=utf-8
Content-Length: 51204
Accept-Ranges: bytes
Access-Control-Allow-Origin: *
```

**Request header:** send `User-Agent: StreamCast/0.1.0 (SEC_)` on subtitle
requests — the `SEC_` substring is what some Samsung renderers look for.

**The response must have a definite `Content-Length`** — never chunked. Some
Samsung firmware mis-parses chunked subtitle responses.

**Range requests** are supported, for the same reason as media: some
firmware probes with `HEAD` first.

---

## 9. API

### 9.1 List the subtitles for an item

```http
GET /api/v1/items/movie/812/subtitles
```

```json
{
  "subtitles": [
    {
      "id": 91,
      "source": "sidecar",
      "format": "srt",
      "language": "en",
      "languageName": "English",
      "title": null,
      "isForced": false,
      "isDefault": true,
      "size": 48213
    },
    {
      "id": 92,
      "source": "embedded",
      "format": "subrip",
      "language": "pt-BR",
      "languageName": "Portuguese (Brazil)",
      "streamIndex": 2,
      "isForced": false,
      "isDefault": false
    }
  ]
}
```

### 9.2 Start a cast with subtitles

```http
POST /api/v1/session
{
  "deviceId": "uuid:8c8f9c52-…",
  "itemType": "movie",
  "itemId": 812,
  "versionId": 3,
  "subtitleId": 91,
  "subtitleOffset": 0.5,
  "subtitleMode": "auto",
  "protocol": "dlna"
}
```

`subtitleMode`:

| Value | Behaviour |
|---|---|
| `auto` | The decision tree in §4. The default. |
| `sidecar` | Force sidecar delivery. Fails if the device cannot do it. |
| `embed` | Force a remux with the subtitle embedded. |
| `burn` | Force burn-in. |
| `none` | No subtitles. |

### 9.3 Change the subtitle track

```http
POST /api/v1/session/subtitle
{
  "subtitleId": 92,
  "offset": 0
}
```

### 9.4 The plan, as reported to the user

```json
{
  "plan": {
    "mode": "remux",
    "reason": "This TV does not read external subtitle files reliably.",
    "video": { "action": "copy", "codec": "hevc", "width": 3840, "height": 2160 },
    "audio": { "action": "copy", "codec": "eac3", "channels": 6 },
    "subtitle": {
      "action": "embed",
      "source": "sidecar",
      "format": "srt",
      "language": "en",
      "reason": "Remuxing the subtitle into the container is fast and works on most TVs."
    }
  }
}
```

### 9.5 CLI

```console
$ streamcast cast movie.mkv --device "Living Room" --subtitle en
$ streamcast cast movie.mkv --device "Living Room" --subtitle burn:en
$ streamcast cast movie.mkv --device "Living Room" --subtitle-offset 1.5
$ streamcast subtitles movie.mkv
```

---

## 10. Not in v1

| Feature | Why |
|---|---|
| **Downloading subtitles** from OpenSubtitles or similar | A separate subsystem: account handling, API keys, matching, legal grey areas. The schema has the columns ready. |
| **Subtitle translation** (machine or human) | Same. |
| **Per-user subtitle preferences** | Single-user app. |
| **Subtitle search by content hash** | Needs an online service. |
| **Styled subtitle rendering** (ASS colours, positioning) | Burn-in honours ASS styles via libass, but a UI for editing them is out of scope. |
| **OCR-based subtitle extraction** from images | Far too expensive. |

---

## 11. Testing

| Test | What it proves |
|---|---|
| Sidecar matching matrix | `basename.srt`, `basename.en.srt`, `basename.pt-BR.srt`, `basename.en.forced.srt` all bind to the right media file. |
| Encoding conversion | A Latin-1 SRT becomes valid UTF-8. |
| SRT → VTT | The output has a `WEBVTT` header and comma-separated timestamps. |
| DIDL-Lite generation | The subtitle `<res>` element and the `sec:CaptionInfoEx` element are well-formed and correctly escaped. |
| Header assertions | The subtitle response carries `Content-Type`, a real `Content-Length`, `Accept-Ranges`, and `CaptionInfo.sec` — and is never chunked. |
| Cast payload | The `tracks` array has `trackContentType: "text/vtt"`, the URL is correct, and `activeTrackIds` matches. |
| CORS | The Cast subtitle response carries `Access-Control-Allow-Origin: *`. |
| Burn-in escaping | A subtitle path with spaces, a colon, and an apostrophe produces a valid filter graph. |
| Remux integrity | The output has the same video and audio streams, plus one subtitle track with the right language tag. |
| Cache invalidation | Changing the subtitle content or the style invalidates the burn-in cache entry. |
| Plan correctness | For each (protocol, device) combination, the chosen delivery mode matches the §4 decision tree. |
