# Castledge

**Stream videos from your computer to your Samsung and LG smart TVs.**

Open source, MIT licensed, self-hosted, no accounts, no cloud, no vendor lock-in.

```
┌──────────┐   SSDP / mDNS    ┌─────────────────┐
│   TV     │◄────────────────►│  Your Computer  │
│ (DMR)    │   HTTP Range     │  (media server) │
└──────────┘                  └─────────────────┘
```

Castledge is a **sender**: it finds the renderers on your network, serves your
files over HTTP, and tells the TV what to play. It also publishes a catalogue
so the TV can browse your library from its own menus.

Nothing is installed on the TV. Your Samsung or LG already has a media
player; Castledge just tells it where to fetch from.

---

## What it does

- **Discovery** — finds DLNA renderers over SSDP, on IPv4, per network
  interface.
- **Casting** — serves local files with correct HTTP Range semantics and
  drives the TV over UPnP AV.
- **Transcoding** — when the TV cannot decode a codec, converts on the fly
  using the GPU (NVENC, QSV, AMF, VideoToolbox).
- **Subtitles** — finds sidecar `.srt`/`.ass`/`.vtt` files, detects and
  converts their encoding, and delivers them the way each TV expects.
- **A library** — scans your folders, matches them to TMDB and TVmaze, and
  builds a browsable catalogue with artwork and collections.
- **A Media Server** — publishes that catalogue over UPnP so the TV's own
  menu can browse it.

---

## Status

**Under active development.** The casting core is complete and verified
against a real Samsung Q80 (`QN55Q80TAGXZD`) on Windows. The library,
metadata, and Media Server layers are in progress.

See [`docs/ROADMAP.md`](docs/ROADMAP.md) for where things stand.

---

## Quick start (Windows)

1. Download `streamcast.exe` from the releases.
2. Install FFmpeg: `winget install Gyan.FFmpeg`
3. Check the setup: `.\streamcast.exe doctor`
4. Run it: `.\streamcast.exe --config config.yaml`

Full instructions in [`docs/WINDOWS.md`](docs/WINDOWS.md).

---

## Documentation

| Document | What it covers |
|---|---|
| [`docs/SPEC.md`](docs/SPEC.md) | Product requirements, scope, user stories, non-goals |
| [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md) | System design, module layout, data flow |
| [`docs/WINDOWS.md`](docs/WINDOWS.md) | **Windows: discovery, firewall, ffmpeg, paths, Docker caveats** |
| [`docs/LIBRARY.md`](docs/LIBRARY.md) | **Library: scanning, metadata matching, artwork, collections** |
| [`docs/SUBTITLES.md`](docs/SUBTITLES.md) | **Subtitles: discovery, conversion, per-vendor delivery** |
| [`docs/TRANSCODE.md`](docs/TRANSCODE.md) | Codec negotiation, remux vs transcode, hardware encoders |
| [`docs/PROTOCOLS.md`](docs/PROTOCOLS.md) | DLNA/UPnP AV, Cast, AirPlay protocol details |
| [`docs/DEVICE-COMPATIBILITY.md`](docs/DEVICE-COMPATIBILITY.md) | Samsung and LG capabilities, codec matrices, quirks |
| [`docs/LANDSCAPE.md`](docs/LANDSCAPE.md) | Existing open-source tools and where this one fits |
| [`docs/API.md`](docs/API.md) | CLI, local HTTP API, config file |
| [`docs/ROADMAP.md`](docs/ROADMAP.md) | Milestones and task breakdown |
| [`docs/DECISIONS.md`](docs/DECISIONS.md) | Architecture decision records |
| [`docs/SECURITY.md`](docs/SECURITY.md) | Threat model and mitigations |

---

## Contributing

Contributions are welcome. Read [`docs/CONTRIBUTING.md`](docs/CONTRIBUTING.md)
first.

The specification is the source of truth — the documents above describe what
the software does and why, in detail.

---

## License

[MIT](LICENSE) © 2026 Orlando Burli and Castledge contributors
