# StreamCast — Device Compatibility

What Samsung and LG TVs can actually decode, and the quirks that break casting.

**Sources:** manufacturer developer documentation, renderer profile tables
from Universal Media Server and Serviio, and observed renderer behaviour in
open-source DLNA senders.

---

## 1. TL;DR

| | Samsung Tizen | LG webOS |
|---|---|---|
| DLNA DMR | Yes, 2015+ | Yes, 2014+ |
| H.264 | Yes, up to 4K60 | Yes, up to 4K60 |
| HEVC (H.265) | Yes, Main/Main10, up to 8K | Yes, Main/Main10, up to 8K |
| VP9 | Yes (WebM) | Yes |
| AV1 | Yes, 2020+ 4K sets | Yes, 2023+ (webOS 6.0+) |
| AAC / MP3 | Yes | Yes |
| AC3 / E-AC3 | Yes | Yes |
| **DTS** | **No** (dropped 2023+) | Yes (model-dependent) |
| **TrueHD** | No | No |
| **Opus** | No (in MKV) | Yes (in MKV) |
| MKV container | Yes | Yes |
| MP4 container | Yes | Yes |
| Google Cast | 2026+ native; 2024+ some via update | 2024+ native; 2022–23 via update |
| AirPlay 2 | Yes (2018+) | Yes (2018+) |

**The single biggest real-world failure:** DTS or TrueHD audio in an MKV on a
Samsung TV. The video is fine; the audio track is undecodable. The TV either
plays silently or refuses the file. Fix: transcode the audio track only.

---

## 2. Samsung

### 2.1 Platform generations

| Year | Platform | Web engine | Notes |
|---|---|---|---|
| 2026 | Tizen 10.0 | Chromium M130 | Google Cast native |
| 2025 | Tizen 9.0 | Chromium M120 | Cast not native |
| 2024 | Tizen 8.0 | Chromium M108 | Cast on some models via One UI update |
| 2023 | Tizen 7.0 | Chromium M94 | **DTS removed** |
| 2022 | Tizen 6.5 | Chromium M85 | |
| 2021 | Tizen 6.0 | Chromium M76 | |
| 2020 | Tizen 5.5 | Chromium M69 | |
| 2019 | Tizen 5.0 | Chromium M63 | |
| 2018 | Tizen 4.0 | Chromium M56 | |
| 2017 | Tizen 3.0 | Chromium M47 | |
| 2016 | Tizen 2.4 | WebKit r152340 | |
| 2015 | Tizen 2.3 | — | DLNA DMR working |
| 2014 | Legacy (not Tizen) | — | Samsung Legacy WebSocket API (port 8001) |

### 2.2 Video specifications (2026 models)

Source: [Samsung 2026 TV Video Specifications](https://developer.samsung.com/smarttv/develop/specifications/media-specifications/2026-tv-video-specifications.html)

**Containers:** AVI, MKV, ASF, MP4, MOV, 3GP, FLV, VRO, VOB, PS, TS, M2TS, MTS

| Video codec | Max resolution | Max fps | Max bitrate |
|---|---|---|---|
| H.264 BP/MP/HP | 4096×2160 | 60 (1080p: 120) | 60 Mbps |
| HEVC Main, Main10 | 4096×2160 | 60 (1080p: 120) | 80 Mbps |
| Motion JPEG | 3840×2160 | 30 | — |
| MPEG-4 SP/ASP, MPEG-2, MPEG-1, MS MPEG-4 | 1920×1080 | 60 | 20 Mbps |
| H.263 Sorenson, VP6 | 1920×1080 | 60 | — |
| AV1 | 3840×2160 | 120 | 40 Mbps |
| VP9 (WebM) | 3840×2160 | 60 | 80 Mbps |
| VP8 (WebM) | 1920×1080 | 60 | 20 Mbps |

**Audio codecs:** AC3, LPCM, ADPCM (IMA, MS), AAC, HE-AAC, DD+ (E-AC3),
MP3, MPEG-H, AC-4, Opus, G.711

**Decoder limitations (2026):**
- H.264 FHD: level 4.2 (FMO/ASO/RS unsupported). H.264 UHD: level 5.1.
- HEVC FHD: level 4.1. HEVC UHD: level 5.2. HEVC 8K: level 6.1.
- **HEVC is supported only in MKV / MP4 / TS containers.**
- GMC ≥ 2 unsupported.
- **DTS is not supported** on 2026 models (also dropped since 2023).
- WMV, VC-1, WMA unsupported on 24TV_BASIC4 and 2025+ models.
- RA (RealAudio), RV (RealVideo), RMVB unsupported on 2026+.

**Model-tier differences** (from the same doc):

| Tier | Notes |
|---|---|
| `26TV_PREMIUM1` / `26TV_PREMIUM2` | Full 4K60/120, 8K on premium, AV1, VP9 |
| `26TV_STANDARD1` | 4K60 H.264/HEVC, AV1, VP9 |
| `26TV_BASIC1` | 4K30, 50 Mbps cap, AV1 and VP9 listed but bitrate-capped |
| `26TV_BASIC2` | 4K60, 100 Mbps cap, AV1 |

**Practical implication:** the *tier* matters more than the year. StreamCast
cannot detect the tier from the UPnP description, so the capability table is
conservative: assume the baseline 4K/60 Mbps ceiling and only relax it when the
device explicitly advertises more.

### 2.3 The DTS problem in detail

This is the most common reason a "perfect" MKV will not play on a Samsung TV.

- Samsung removed DTS decoding from 2018-onward consumer sets and formally
  dropped it from the 2023+ specification.
- Jellyfin's Tizen device profile likewise disables DTS direct play on 2018+
  sets.
- The TV's behaviour is not always a clean refusal: some models play the video
  and output silence, others show "unsupported format".

**Correct handling:** detect `dca` (DTS), `dtshd`, `truehd`, or `mlp` in the
audio stream and plan an **audio-only** transcode to AC-3 or AAC. Copy the
video stream untouched. The cost is milliseconds of CPU for an audio-only
transcode.

**Do not** transcode the video. The video is usually H.264 or HEVC and plays
natively; re-encoding it would be a pointless quality loss and a multi-minute
wait.

### 2.4 Samsung quirks

| Quirk | Detail | Handling |
|---|---|---|
| **HEAD probe before SetAVTransportURI** | Samsung verifies the stream URL with a `HEAD` request before accepting the media. A missing HEAD handler → UPnP **716 Resource not found**. | Implement `HEAD` with identical headers to `GET`. |
| **UPnP 705 on SetAVTransportURI** | Samsung returns "transport locked" while it probes the URL. | Retry with backoff: 5 attempts × 300 ms. |
| **Transport probing** | After `SetAVTransportURI`, Samsung issues a `HEAD` then a short `GET` to validate. | Serve both promptly; the short GET may be a probe rather than real playback — do not treat a GET as "playback started". |
| **Allow-connection prompt** | Some models ask for approval on screen. The renderer accepts the SOAP call then waits. | Poll `GetTransportInfo` for up to 60 s; show a prompt to the user. |
| **User-Agent sensitivity** | Some Samsung renderers branch on `User-Agent` (e.g. `SEC_HHP_[TV] UE88KS9810/1.0 UPnP/1.0`). | Send a neutral, honest User-Agent. Do not spoof. |
| **Content-Length mis-parse** | Some firmware mis-parses very large 64-bit `Content-Length` values. | Prefer chunked encoding when the size is uncertain; never send a bogus length. |
| **`CaptionInfo.sec`** | Samsung-specific header for sidecar subtitles. | Set it when a subtitle is attached. |
| **DLNA enabled by default** | On modern Tizen, DLNA ("Device Connect" / "AllShare") is on by default. | Nothing to do; document where to find the setting for older models. |
| **Large `Content-Length` on a range response** | Observed on some models. | Use exact 64-bit arithmetic; never truncate. |

### 2.5 Legacy Samsung (2014 and earlier) — optional

2014-and-earlier Samsung Smart TVs do not speak standard DLNA. They use a
Samsung-specific HTTP/WebSocket API:

- WebSocket on port 8001 (also 8002), path
  `/api/v2/channels/samsung.remote.control`.
- Token handshake: the TV shows a prompt; on accept it returns a 6-digit token
  that must be stored and reused.
- Multicast channel `239.255.255.250:55000` for discovery and wake-on-LAN.

The widely used Python library is
[`xchwarze/samsung-tv-ws-api`](https://github.com/xchwarze/samsung-tv-ws-api)
(**LGPL-3.0**). If StreamCast implements this, it must be an optional,
separately-importable adapter to avoid a licence obligation on the MIT core.
**Recommended: out of scope for v1.** Tizen TVs from 2015 cover the realistic
installed base.

---

## 3. LG

### 3.1 Platform generations

| Year | webOS | Google Cast | AirPlay 2 | DLNA |
|---|---|---|---|---|
| 2026 | webOS 26 | Yes | Yes | Yes |
| 2025 | webOS 25 | Yes | Yes | Yes |
| 2024 | webOS 24 | Yes (native) | Yes | Yes |
| 2023 | webOS 23 → 24 | Yes (via update 23.20.50) | Yes | Yes |
| 2022 | webOS 22 → 24 | Yes (via update) | Yes | Yes |
| 2021 | webOS 6.0 | No | Yes | Yes |
| 2020 | webOS 6.0 | No | Yes | Yes |
| 2019 | webOS 5.0 | No | Yes | Yes |
| 2018 | webOS 4.0 | No | Yes | Yes |
| 2017 | webOS 3.5 | No | No | Yes |
| 2016 | webOS 3.0 | No | No | Yes |
| 2015 | webOS 2.0 | No | No | Yes |
| 2014 | webOS 1.0 | No | No | Yes |

LG's **webOS ReNew** programme keeps pushing newer webOS versions to 2022–2023
sets, so a 2022 C2 can end up on webOS 24 with Cast support. Device identity
for capability purposes should therefore be driven by advertised capabilities
plus the model year, not by a fixed webOS version.

### 3.2 Video specifications (webOS 25)

Source: [AV Format on webOS TV 25](https://webostv.developer.lge.com/develop/specifications/video-audio-250)

**Maximum data transmission rate:**

| Type | Codecs | Max rate | Models |
|---|---|---|---|
| Full HD | H.264 1080p60 L4.2, HEVC 1080p60 Main/Main10 L4.1 | 40 Mbps | All |
| 4K UHD | H.264 2160p30 L5.1, HEVC 2160p60 L5.1, VP9 2160p60, AV1 2160p60 | 50–60 Mbps | Ultra HD |
| 8K UHD | AV1 7680×4320, HEVC 7680×4320 L6.1 | 60–100 Mbps | 8K models |

Some Ultra HD models support H.264 2160p60. Use the `deviceinfo` method of
`webOSTV.js` to detect capabilities precisely — not available over DLNA.

**Container table:**

| Extension | Video | Audio |
|---|---|---|
| `.asf .wmv` | VC-1 (except WMVA), Simple, Main | WMA Standard |
| `.avi` | Xvid (except 3-warp GMC), H.264, Motion JPEG, MPEG-4 | MP3, Dolby Digital, LPCM, ADPCM |
| `.m4v .mp4 .mov` | H.264, MPEG-4, HEVC, AV1 | Dolby Digital, Dolby Digital Plus, AAC, MP3, AC-4¹, MPEG-H¹, DTS¹, DTS-HD¹, DTS:X¹ |
| `.3gp .3g2` | H.264, MPEG-4 | AAC, AMR-NB, AMR-WB |
| `.mkv` | MPEG-2, MPEG-4, H.264, VP8, VP9, HEVC, AV1 | Dolby Digital, Dolby Digital Plus, AAC, PCM, Opus, DTS¹, DTS-HD¹, DTS:X¹, MP1/2/3 |
| `.ts .trp .tp .mts` | H.264, MPEG-2, HEVC | MP3, Dolby Digital, DD+, AAC, PCM, DTS¹, AC-4 |
| `.mpg .mpeg .dat` | MPEG-1, MPEG-2 | MP3 |
| `.vob` | MPEG-1, MPEG-2 | MP3, DVD-LPCM |

¹ Model-dependent.

**Playback constraints:**
- GMC and Qpel (quarter-pixel motion) unsupported.
- For Ultra HD models, `.mkv`/`.mp4`/`.ts` support only H.264, HEVC, and
  (audio) Dolby Digital, Dolby Digital Plus, AAC.
- WMA version 7+.
- AAC Main profile is not supported.

**Audio formats (standalone):** MP3 (32–320 kbps, 16–48 kHz, mono/stereo),
WAV (PCM, up to 96 kHz), OGG (Vorbis), WMA, FLAC.

**Subtitles:** WebVTT (`.vtt`) is listed as supported.

### 3.3 The DTS nuance on LG

LG's *documentation* lists DTS/DTS-HD/DTS:X as supported for MP4 and MKV,
with the footnote "some models may not support". In practice:

- 2016–2019 LG sets: DTS generally works.
- 2020–2022 sets: DTS is generally **not** supported, despite being listed.
- 2023–2024: DTS works on most models.
- 2025+: DTS support is inconsistent; some profiles transcode it.

This is exactly the kind of ambiguity that makes the *advertised* capability
more trustworthy than the documentation. StreamCast should:

1. Prefer the renderer's advertised `Sink` protocolInfo when it lists specific
   audio codecs.
2. Otherwise use a conservative per-year table.
3. Always let the user override with an explicit "force transcode audio"
   toggle.

**Never assume DTS works just because LG documents it.**

### 3.4 LG quirks

| Quirk | Detail | Handling |
|---|---|---|
| **LG is generally the easier target** | Fewer 705/716 quirks than Samsung. | Still implement the full fallback chain. |
| **webOS `deviceinfo`** | Precise capability reporting, but only via the webOS remote API, not DLNA. | Optional. Overkill for v1. |
| **"SmartShare" naming** | The DLNA feature is called SmartShare on LG, DLNA/Content Sharing on some models. | Documentation only. |
| **AirPlay 2 since webOS 4.0 (2018)** | Widely available; used for screen mirroring mostly. | Video-over-AirPlay is an optional adapter. |
| **Renderers may need the metadata fallback** | Some LG firmwares reject a specific `protocolInfo` but accept a generic one. | Implement the fallback chain. |
| **Seek semantics** | LG supports `REL_TIME` seek; byte seek varies by model. | Query `GetCurrentTransportActions` and fall back. |
| **Multiple network interfaces** | LG TVs often have both Wi-Fi and Ethernet; the renderer may advertise a different address than expected. | Use the address in the `LOCATION` header, not a guessed one. |

---

## 4. Google Cast device coverage

| Device | Cast | Notes |
|---|---|---|
| Chromecast (all gens) | Yes | Full support including the Default Media Receiver |
| Chromecast with Google TV | Yes | |
| Google TV devices (Sony, Philips, TCL, Xiaomi, Vizio) | Yes | |
| LG webOS 24+ | Yes (native) | 2022–23 via firmware update |
| LG webOS 22–23 | Yes (update 23.20.50+) | |
| LG webOS ≤ 21 | No | Use DLNA |
| Samsung 2026 models | Yes (native) | |
| Samsung 2024 models (some) | Yes (One UI update) | Rollout varies by region |
| Samsung ≤ 2023 | No | Use DLNA |

**Practical advice:** a TV with both DLNA and Cast is driven through **Cast**
when available — it is more reliable, and the receiver handles subtitles
better. DLNA is the universal fallback.

---

## 5. Build the capability table from this

The device profile table in the code should look roughly like:

```yaml
# profiles/samsung.yaml
samsung:
  tizen:
    from: 2015
    protocols: [dlna]
    video:
      h264:   { max: "4096x2160@60", max_bitrate: 60000000 }
      hevc:   { max: "4096x2160@60", max_bitrate: 80000000, containers: [mkv, mp4, ts] }
      vp9:    { max: "3840x2160@60", max_bitrate: 80000000, containers: [webm] }
      av1:    { max: "3840x2160@120", max_bitrate: 40000000, from: 2020 }
      mpeg4:  { max: "1920x1080@60" }
      vc1:    { from: 2015, to: 2024 }
    audio:
      aac:  true
      ac3:  true
      eac3: true
      mp3:  true
      opus: true
      dts:  false          # dropped from 2023
      truehd: false
    containers: [avi, mkv, asf, mp4, mov, 3gp, flv, vro, vob, ps, ts, m2ts, mts]
    quirks:
      - id: requires-head-probe
      - id: transport-locked-705
      - id: allow-connection-prompt
```

```yaml
# profiles/lg.yaml
lg:
  webos:
    from: 2014
    protocols: [dlna]
    video:
      h264:  { max: "3840x2160@60", max_bitrate: 50000000 }
      hevc:  { max: "3840x2160@60", max_bitrate: 60000000 }
      vp9:   { max: "3840x2160@60", max_bitrate: 50000000 }
      av1:   { max: "3840x2160@60", max_bitrate: 50000000, from: 2023 }
      mpeg2: { max: "1920x1080@60" }
      vc1:   { max: "1920x1080@60" }
    audio:
      aac:  true
      ac3:  true
      eac3: true
      mp3:  true
      opus: true
      dts:  { from: 2016, to: 2019 }
      dts:  { from: 2023 }          # newer models — verify per-model
      truehd: false
    containers: [asf, wmv, avi, m4v, mp4, mov, 3gp, mkv, ts, mpg, mpeg, vob]
    quirks:
      - id: metadata-fallback
```

These are **starting points**, and the file format should allow users to add
and override entries — the table will never be complete, and pretending
otherwise is how senders break.

---

## 6. Test hardware checklist

Real-device testing is mandatory before a release. Maintain this checklist:

- [ ] Samsung Tizen, 2018 model (QN series) — DLNA, seek, DTS audio
- [ ] Samsung Tizen, 2024 model — DLNA, Cast (if enabled), HEVC 4K
- [ ] Samsung Tizen, 2026 model — Cast native, DLNA
- [ ] LG webOS, 2016 model (UHD) — DLNA, HEVC
- [ ] LG webOS, 2022 model (C2) — DLNA, Cast after update
- [ ] LG webOS, 2024 model (C4) — Cast native, DLNA
- [ ] Chromecast (1st gen and with Google TV)
- [ ] Google TV device (e.g. Sony Bravia)

For each: play an H.264/AAC MP4, an HEVC/AAC MKV, an MKV with DTS audio, a
4K HEVC file, and a file with an external SRT. Record whether the TV played,
seeked, and showed audio. Store the SOAP transcript in the release notes.
