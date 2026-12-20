# StreamCast — Architecture Decision Records

Each ADR records a decision, its context, the alternatives considered, and the
consequences. Decisions marked *Provisional* are expected to be revisited.

---

## ADR-001: Implementation language

**Status:** Provisional — decide at the start of Phase 1.

**Context.** The core requirements are: one static binary per platform, no
runtime dependencies, robust concurrent network I/O, XML/SOAP handling, a
hand-rolled protobuf codec for Google Cast, and a subprocess pipeline for
ffmpeg. Contributor onboarding matters for an open-source project.

**Options considered.**

| Option | Static binary | Cross-build | Concurrency | Binary size | Onboarding |
|---|---|---|---|---|---|
| **Go** | Trivial | Trivial | Excellent | 15–25 MB | Easiest |
| **Rust** | Trivial | Good | Excellent | 5–10 MB | Steeper |
| TypeScript | Needs Node | Awkward | Good | N/A | Easiest |
| Python | Needs Python | Awkward | Good | N/A | Easiest |

**Decision (provisional):** Go.

**Rationale.** Go hits every hard requirement with the least ceremony.
`encoding/xml` covers the UPnP XML work; the Cast protobuf framing is simple
enough to hand-roll or use a small generated package; goroutines map directly
to the concurrent-device model; and cross-compiling from one CI machine to
macOS/Linux/Windows is a one-liner. The main argument for Rust is binary size
and memory footprint — neither is a stated requirement, and Go's ~20 MB is
acceptable.

**Consequences.** The project accepts Go's dependency model. To keep the MIT
licence clean and the build reproducible, the core will depend only on the
standard library plus a minimal, well-known set of libraries where the
standard library is genuinely insufficient (e.g. a protobuf runtime). Every
dependency must be MIT/BSD/Apache-2.0.

**Revisit if:** the Cast protobuf work proves painful, or contributors
strongly prefer Rust.

---

## ADR-002: DLNA is the primary protocol

**Status:** Accepted.

**Context.** The user has Samsung and LG TVs. Several protocols could reach
them. The choice determines the whole architecture.

**Options.**

| Protocol | Samsung | LG | Coverage |
|---|---|---|---|
| DLNA / UPnP AV | 2015+ | 2014+ | Universal |
| Google Cast | 2026+ (native), 2024+ partial | 2024+ native | Partial and growing |
| AirPlay | 2018+ | 2018+ | Needs a receiver |
| Vendor APIs | Tizen WS API | webOS SSAP | Fragile, per-brand |

**Decision.** DLNA/UPnP AV is the primary and universal protocol. Google Cast
is a first-class secondary adapter. AirPlay is optional and later.

**Rationale.** DLNA is the only protocol that reaches essentially every
Samsung and LG TV from the last decade, with no TV-side install and no
vendor account. Cast is newer and covers a growing slice, but as of 2026 most
Samsung TVs still lack it. A project whose primary path depends on Cast would
exclude the majority of the user's own devices.

**Consequences.** The renderer quirks documented in
[`DEVICE-COMPATIBILITY.md`](DEVICE-COMPATIBILITY.md) are the main engineering
burden. The fallback chain and the error-retry logic are not optional
polish — they are the core of making DLNA reliable.

---

## ADR-003: One media server shared by all protocols

**Status:** Accepted.

**Context.** Each protocol needs the renderer to fetch bytes over HTTP. One
option is a per-protocol server; another is a single server with a shared
interface.

**Decision.** A single media server serves every protocol. Protocol adapters
produce a URL and hand it to the renderer; the renderer fetches from the
shared server.

**Rationale.** Range handling, streaming, transcoding, caching, and session
security are implemented once. A Cast session and a DLNA session of the same
file use the identical media path. This is the difference between one
well-tested HTTP implementation and three slightly different ones.

**Consequences.** The media server's contract (URL shape, headers, range
semantics) is protocol-neutral. Protocol-specific headers
(`contentFeatures.dlna.org`) are set by the adapter through a per-request
context rather than being hard-coded.

---

## ADR-004: Capability negotiation is data, not code

**Status:** Accepted.

**Context.** What a TV can decode is a large, vendor-specific, and constantly
changing matrix. Hard-coding it as `if` statements would be unmaintainable.

**Decision.** Device capabilities live in declarative profile files, keyed by
manufacturer and model-year range, merged at runtime with what the device
advertises via `ConnectionManager.GetProtocolInfo`. Users can override
entries in their config.

**Rationale.** The advertised `Sink` list is device-generated and therefore
more accurate than any shipped table. The table fills gaps and provides
conservative defaults. The data approach means a user can fix a wrong entry
without waiting for a release.

**Consequences.** The profile format is part of the public interface and needs
a versioned schema. The built-in tables will always be incomplete — this is
accepted, and `diagnose` exists so users can report gaps.

---

## ADR-005: Never re-encode video unnecessarily

**Status:** Accepted.

**Context.** The most common Samsung failure is unsupported audio (DTS,
TrueHD) in a file whose video is fine. A naive implementation transcodes the
whole file.

**Decision.** The negotiator computes per-stream actions independently. Video
is `Copy` whenever the device accepts the codec, the resolution, and the
bitrate — regardless of what happens to the audio. Enforced by a property test.

**Rationale.** Re-encoding 4K HEVC to fix an audio problem costs minutes of
CPU and irrecoverable quality for no benefit. The rule is the difference
between a usable feature and an unusable one.

**Consequences.** The plan model has per-stream actions rather than a single
mode. The UI must explain the mode accurately — "Transcode (audio only)" is
materially different from "Transcode", and the user needs to know which
happens and why.

---

## ADR-006: Produce file artifacts before falling back to live pipes

**Status:** Accepted.

**Context.** A transcode can be served two ways: as a live ffmpeg pipe, or as
a finished file on disk.

**Decision.** Prefer producing a file artifact (remux or transcode), serve it
as a normal range-capable file, and cache it. Fall back to a live pipe only
when a file operation is impossible — chiefly subtitle burn-in, which needs
the full duration anyway.

**Rationale.** A live pipe has unknown length (chunked encoding), no
seekability, and a `DLNA.ORG_OP=00` that disables the seek bar. A file
artifact has all three. Remuxing and audio-only transcoding are cheap
(seconds), so the cost of producing a file is negligible compared to the
usability gain.

**Consequences.** There is a short delay before playback starts while the
artifact is produced. The UI shows progress. The cache makes repeats instant.

---

## ADR-007: A "sender", not a media server

**Status:** Accepted.

**Context.** The user asked for something "generic". The tempting scope is a
Jellyfin-like media server with a library database, metadata scraping,
artwork, user accounts, and multi-profile support.

**Decision.** The unit of work is a *file*, not a library. No database, no
metadata scraping, no artwork, no accounts. Files are browsed from configured
folders on demand.

**Rationale.** The media-server feature set is a large, separate product with
its own maintenance burden, and doing it poorly is worse than not doing it.
Doing it well means competing with Jellyfin, which already does it well and
is free. The interesting engineering for this project is in protocol
correctness, codec negotiation, and hardware transcoding — not in a database
schema.

**Consequences.** The project is small enough to finish and maintain. It does
not compete with Jellyfin on library management; it complements it. Metadata
is limited to what `ffprobe` reveals and the filename.

---

## ADR-008: ffmpeg as an external process, not a linked library

**Status:** Accepted.

**Context.** Transcoding needs an encoder. Options: link `libavcodec` (or
`ffmpeg` via bindings), or shell out to the `ffmpeg` binary.

**Decision.** Shell out to the `ffmpeg` and `ffprobe` binaries, always with an
argument vector — never through a shell.

**Rationale.** Linking `libavcodec` pulls a large native dependency into every
platform build and complicates cross-compilation and CI. Shelling out keeps
the binary self-contained, makes the encoder interchangeable per platform
(VideoToolbox, NVENC, QSV), and lets the user bring their own ffmpeg build.
Using an argument vector rather than a shell string removes command-injection
and quoting hazards entirely.

**Consequences.** `ffmpeg` must be installed separately. StreamCast detects it
at startup, reports a clear install hint if missing, and disables transcoding
while leaving direct play fully functional. The pipeline must handle process
cleanup carefully — kill the process group, reap it, and never leak a zombie.

---

## ADR-009: ffmpeg probe and transcode results are cached on disk

**Status:** Accepted.

**Context.** Probing a file takes ~50 ms; transcoding can take minutes.

**Decision.** Cache probe results in memory keyed by `(path, size, mtime)`.
Cache transcode and remux artifacts on disk keyed by
`(path, size, mtime, target profile hash, action hash)`, with a configurable
LRU size cap (default 20 GB).

**Rationale.** Re-casting the same file to the same TV is a common action and
should not repeat a minutes-long transcode. The cache key includes mtime and
size so an edited file invalidates its entry.

**Consequences.** Disk usage is bounded and visible to the user. The UI shows
"cached" versus "transcoding". The cache directory is documented and can be
cleared from the UI.

---

## ADR-010: Cast preferred over DLNA when a device supports both

**Status:** Accepted.

**Context.** A 2024 LG TV supports both DLNA and Cast.

**Decision.** When a device advertises both, use Cast as the primary adapter
and DLNA as a fallback.

**Rationale.** Cast is more reliable (better error handling, no 705/716
quirks) and handles external subtitles natively without burn-in. DLNA remains
the fallback for anything Cast cannot handle, and for the many devices that
only speak DLNA.

**Consequences.** The registry stores one device with multiple adapters and a
preference order. The user can override the choice per device.

---

## ADR-011: No telemetry, ever

**Status:** Accepted.

**Context.** Many applications collect usage analytics. For a self-hosted
LAN tool, this has no benefit and a real cost.

**Decision.** No analytics, no crash reporting, no network calls of any kind
during normal operation. Nothing leaves the machine.

**Rationale.** The user runs this on their own network with their own files.
Telemetry has no upside and a permanent cost in trust and privacy policy
surface. It would also complicate the "no internet required" guarantee.

**Consequences.** No issue triage from usage data. Bug reports must come from
users, mitigated by the `diagnose` command producing a paste-ready report.
Optional, explicitly opt-in crash reports may be added later; they are off by
default and never include file paths or media names.

---

## ADR-012: MIT licence, no copyleft dependencies in the core

**Status:** Accepted.

**Context.** The user specified MIT. Copyleft dependencies impose obligations
on users and complicate distribution.

**Decision.** The core is MIT. Every dependency must be MIT, BSD-2/3,
Apache-2.0, or ISC. Optional adapters that must link a copyleft library
(for example a Samsung legacy API wrapper) are packaged separately and are not
linked into the core binary.

**Rationale.** MIT maximises adoption and contribution. Separating optional
adapters keeps the core's obligations clean without dropping functionality.

**Consequences.** Dependency selection requires a licence check in CI. A
licence allow-list is enforced by a CI job. The `samsung-tv-ws-api` (LGPL-3.0)
reference implementation is consulted for protocol behaviour but not vendored;
the legacy 2014 adapter is out of scope for v1.

---

## ADR-013: The web UI is served locally, not a desktop app

**Status:** Provisional.

**Context.** The UI could be a local web app, a native macOS app, or a
desktop shell (Tauri/Electron) around a web app.

**Decision (provisional):** a local web app served by the binary, with the
static assets embedded via `embed`. The CLI and the web UI are both thin
clients over the same internal API.

**Rationale.** One implementation serves desktop and phone. It is
cross-platform for free. It avoids shipping a browser engine (Electron) or a
second language (Swift/Rust). The cost is a browser-tab feel rather than a
native app feel.

**Consequences.** The UI is a local web page; a macOS menu bar presence may be
added later as a thin native shim. If a native desktop experience proves
important, Tauri can wrap the same web UI without rewriting it.

---

## ADR-014: Protocol adapters are isolated behind one interface

**Status:** Accepted.

**Context.** DLNA, Cast, and AirPlay have very different wire formats and
very different failure modes.

**Decision.** A single `ProtocolAdapter` interface. Each protocol is a
self-contained package with its own quirks, its own error types, and its own
tests. Nothing above the interface knows which protocol is in use.

**Rationale.** A Samsung quirk that triggers a retry loop must never be able
to affect a Cast session. Isolation also makes a fourth protocol a
self-contained contribution.

**Consequences.** The interface needs to be expressive enough for all three
protocols without becoming a lowest-common-denominator. The capability model
is shared (`Capabilities` is protocol-agnostic) even though each adapter
populates it differently.
