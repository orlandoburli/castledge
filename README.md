# StreamCast

**Stream videos from your computer to your Samsung and LG smart TVs.**

Open source, MIT licensed, self-hosted, no accounts, no cloud, no vendor lock-in.

```
┌──────────┐   SSDP / mDNS    ┌─────────────────┐
│   TV     │◄────────────────►│  Your Computer  │
│ (DMR)    │   HTTP Range     │  (media server) │
└──────────┘                  └─────────────────┘
```

---

## Status

**Specification stage.** No implementation yet. See [`docs/`](docs/) for the full
spec and [`docs/ROADMAP.md`](docs/ROADMAP.md) for the plan.

## Documentation

| Document | What it covers |
|---|---|
| [`docs/SPEC.md`](docs/SPEC.md) | Product requirements, scope, user stories, non-goals |
| [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md) | System design, module layout, data flow |
| [`docs/PROTOCOLS.md`](docs/PROTOCOLS.md) | DLNA/UPnP AV, Cast, AirPlay protocol details |
| [`docs/DEVICE-COMPATIBILITY.md`](docs/DEVICE-COMPATIBILITY.md) | Samsung and LG capabilities, codec matrices, quirks |
| [`docs/TRANSCODE.md`](docs/TRANSCODE.md) | Codec negotiation, remux vs transcode, VideoToolbox |
| [`docs/LANDSCAPE.md`](docs/LANDSCAPE.md) | Existing open-source tools and where this one fits |
| [`docs/API.md`](docs/API.md) | CLI, local HTTP API, config file |
| [`docs/ROADMAP.md`](docs/ROADMAP.md) | Milestones and task breakdown |
| [`docs/DECISIONS.md`](docs/DECISIONS.md) | Architecture decision records |
| [`docs/SECURITY.md`](docs/SECURITY.md) | Threat model and mitigations |

## Contributing

Contributions are welcome. Read [`docs/CONTRIBUTING.md`](docs/CONTRIBUTING.md) first.

## License

[MIT](LICENSE) © 2026 StreamCast contributors
