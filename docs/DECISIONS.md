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

## ADR-007: A sender with a library, not a media server

**Status:** Superseded by [ADR-022](DECISIONS.md#adr-022-a-library-manager-is-now-in-scope) —
retained for history.

**Original decision.** The unit of work is a *file*, not a library. No
database, no metadata scraping, no artwork, no accounts.

**Rationale (at the time).** The media-server feature set is a large,
separate product with its own maintenance burden, and doing it poorly is
worse than not doing it. Doing it well means competing with Jellyfin, which
already does it well and is free. The interesting engineering for this
project is in protocol correctness, codec negotiation, and hardware
transcoding — not in a database schema.

**What changed.** The user asked for the library to be the primary
experience: browse movies and shows with artwork, descriptions, and IMDb
information, organised into collections. That is the whole *point* of the
application — not an optional extra.

The original reasoning was sound but addressed the wrong question. The
competition was never Jellyfin: Jellyfin is a media server for a household
with many clients and accounts. StreamCast is a *sender* that happens to
need a decent way to find and organise what it will send to a TV. Those are
different jobs, and adding a catalog does not turn StreamCast into Jellyfin.

**What does not change.** StreamCast remains:

- A **local** library. It never streams remote content.
- **Single-user.** No accounts, no per-user libraries, no sync.
- A **sender**. The library exists to make casting easy, not to be a
  streaming service.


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

**Amendment (2026-12, after ADR-022 added the library layer).** StreamCast
now contacts TMDB and TVmaze to fetch metadata and artwork. This is **not**
telemetry — it is the user requesting data from a public API for their own
library — but it changes the outbound-traffic posture, so the boundary is
now explicit:

| Allowed | Not allowed |
|---|---|
| Search queries to TMDB and TVmaze | Sending file paths or filenames |
| Fetching metadata and artwork | Sending watch history or playback positions |
| | Any analytics, crash reporting, or usage data |
| | Any outbound request other than to TMDB/TVmaze |

**Only the cleaned title and the year are ever sent.** A local file named
`Alien (1979) 1080p.mkv` produces the query `alien` and the year `1979` —
never the filename. The metadata providers are contacted only when the
metadata feature is enabled, and the app is fully functional offline.

The "works with no internet" guarantee is retained: once indexed, the library
is browsable, searchable, and playable without a network.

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

---

## ADR-015: IPv4-only for discovery and media URLs

**Status:** Accepted.

**Context.** UPnP Device Architecture defines an IPv6 annex: SSDP over
`[FF02::C]:1900`, link-local addresses, and a rule that a device replying to
an IPv4 multicast request must not put an IPv6 address in its `LOCATION`
header. In practice, IPv6 in DLNA stacks is a recurring source of bugs.

**Evidence from the field:**

- **Home Assistant / `async_upnp_client`** (2022): adding IPv6 support caused
  a wave of failures — `bind: invalid argument` on link-local addresses,
  URLs like `http://[fe80::…%3]:8050/…` failing to parse, and a device added
  by IPv4 address being **silently rewritten to an IPv6 address** and becoming
  permanently unavailable. Reported on both an LG and a Samsung TV.
- **pupnp** did not answer SSDP over IPv6 for years; VLC sent to both
  `ff02::c` and `ff05::c` and only ever got IPv4 replies.
- **rclone `serve dlna`** (Nov 2026): an IPv6-related dependency bump made it
  stop binding UDP 1900 entirely, silently killing discovery on **macOS** and
  Linux while the log still said *"Started SSDP"*.
- **`dapple`**: "IPv4 only."
- **`go2tv`**: "IPv6 description URLs are not used."

**Decision.** StreamCast discovers and serves over **IPv4 only** in v1. The
media server advertises an IPv4 literal. If a renderer's `LOCATION` yields an
IPv6 address, it is parsed but the device is marked as needing manual entry
rather than being silently half-supported.

**Rationale.** Every target TV is reachable over IPv4 on a home LAN, and the
IPv6 failure modes are subtle — a link-local URL that parses but does not
connect, or an address silently overwritten — which produce "it just doesn't
work" reports that are enormously expensive to debug. Explicitly *not*
supporting IPv6 is a far better user experience than supporting it badly.

**Consequences.**

- The `%<zone-id>` scope suffix is a known minefield and is avoided entirely.
- If a device is IPv6-only, it is not discoverable. This is documented.
- If IPv6 support is added later, it must be added **end to end** — parser,
  HTTP client, socket bind, and the zone index carried through all of them.
  A partial implementation is worse than none.
- The media server must bind explicitly to the LAN IPv4 interface and
  advertise that address, never `0.0.0.0` or a loopback address.

**Revisit if:** a user reports an IPv6-only home network, or macOS local
network permissions create a problem with IPv4 multicast.

---

## ADR-016: Send `Stop` before every `SetAVTransportURI`

**Status:** Accepted.

**Context.** UPnP AVTransport:1 §2.4.2 allows `SetAVTransportURI` only when
the transport is in `STOPPED` or `NO_MEDIA_PRESENT`. A renderer in any other
state answers with error **705 "Transport is locked"**, and that lock can be
permanent.

**The trigger.** The user stops playback with the **TV's own remote** rather
than through the sender. The renderer then reports `TransportState=PLAYING`
internally while its player is closed, so the transport stays locked and
**every subsequent cast fails instantly** — regardless of file, codec, or
network path. This was a real, reproducible, permanent-failure bug in
Jellyfin's DLNA plugin; the root cause was the missing `Stop`, and the
diagnosis explicitly ruled out codec/container, `DLNA.ORG_PN`, IPv4-vs-IPv6
stream URL, and the device profile before finding it.

**Decision.** Always send `Stop` before `SetAVTransportURI`, tolerating a
benign SOAP fault on the `Stop` itself. On a 705, send `Stop` and retry once;
if it persists, surface a clear message telling the user to exit the TV's
media player or restart the TV.

**Rationale.** This is standard defensive play — VLC and Windows Media Player
both do it. It is spec-correct, not a hack, and it is a one-line fix that
prevents an entire class of "it worked once and now it never works again"
failures.

**Consequences.** One extra SOAP round trip per cast, which is negligible
against the seconds of startup. The `Stop` must tolerate failure: `Stop` on
an idle transport may legitimately fault, and that is fine.

---

## ADR-017: Discover by listening for NOTIFY, not only by probing

**Status:** Accepted.

**Context.** SSDP discovery is usually described as "send M-SEARCH, collect
responses". That does not work on Samsung TVs.

**The evidence.** A Wireshark trace of a Samsung TV (2022 BU8070) showed
plainly that **Samsung does not respond to the Discovery request**. Instead
the TV broadcasts a NOTIFY when it powers on, sends a `byebye` NOTIFY when it
powers off, and re-broadcasts periodically (every few minutes). OpenHAB's
Samsung binding documents the same behaviour.

**Decision.** Passive NOTIFY listening on UDP 1900 is the **primary**
discovery mechanism. M-SEARCH is still sent — it works for LG and other
brands — but a discovery cycle that only probes will find no Samsung TVs.

**Rationale.** The user asked for Samsung support specifically. A sender that
only probes would silently discover LG TVs and never find the Samsung one,
which is a failure that looks like "the app is broken" rather than "this
protocol needs a different approach".

**Consequences.**

- StreamCast must bind UDP 1900 and join the multicast group **per local
  interface**, and keep listening for the life of the process.
- The socket-setup error must **never be swallowed**. The rclone `serve dlna`
  v1.76.0 regression (discovery silently dead on macOS while logging "Started
  SSDP") is the cautionary example. StreamCast asserts at startup that it is
  actually bound and joined.
- Because NOTIFY is periodic rather than instant, a Samsung TV may take
  minutes to appear after power-on. The UI must show a "waiting for devices"
  state rather than an empty list, and manual entry by URL must be available.
- `ssdp:byebye` marks a device as gone, which keeps the registry honest.

---

## ADR-018: Treat DTS as unsupported on both vendors by default

**Status:** Accepted.

**Context.** The intuitive model is "LG supports DTS, Samsung doesn't". It is
wrong, and encoding it would produce silent failures on LG.

**The facts.** LG removed the DTS decoder from **all 2020 models** — LG USA
states *"For LG TVs released in 2020, the DTS codec is not supported"*, and
the 2020 webOS 5.0 table lists no DTS anywhere. Emby's maintainer confirmed
it had to disable DTS direct play for 2020 models *"as it's no longer
supported by LG"*, and a forum commenter put it plainly: *"It's not a bug,
they are not supporting it, just like Samsung."* LG restored DTS on some 2023+
models. Samsung has had none since ~2017/18.

**Decision.** DTS/DTS-HD/DTS:X is **unsupported by default on both vendors**.
It is transcoded to AC-3 unless there is positive per-device evidence that
the target decodes it. The LG profile encodes the year ranges; a model in a
gap (2020–2022) gets no DTS.

**Rationale.** A false "supported" produces a file that plays silently or not
at all — a much worse failure than a slightly larger transcode. The cost of
transcoding DTS audio is milliseconds; the cost of silence is the user's
entire evening.

**Consequences.**

- The negotiator's default is conservative, and the UI states clearly when an
  audio transcode is happening.
- Users who know their TV handles DTS can override it in the config file.
- Because DTS cannot be remuxed to AC-3 (lossy to lossy), the pipeline must
  treat it as an audio *transcode* with the video stream copied — not as a
  container change.

---

## ADR-019: Native Windows binary, not Docker

**Status:** Accepted.

**Context.** The deployment target is a Windows machine, with Docker as a
possible fallback.

**The problem.** SSDP and mDNS are multicast protocols. Multicast does not
cross Docker's bridge network:

> "Run the container with `network_mode: host`. Discovery works by multicast,
> and multicast does not get into a container behind Docker's bridge
> network." — [beacon networking guide](https://github.com/mihaitom/beacon/blob/main/docs/help/guides/networking.md)

On Windows this is worse than a configuration inconvenience. Docker Desktop on
Windows runs containers inside **WSL2 behind a NAT network**, and:

> "On Windows Docker Desktop: Containers run in WSL2 (isolated NAT network);
> Multicast from your LAN doesn't cross into the container."

And host networking itself is not available by default:

> "Docker Desktop does not support `--network host` on macOS and Windows.
> You need to use port mapping and configure your firewall to allow
> multicast."

Docker Desktop 4.34+ added an opt-in "Enable host networking" setting, off by
default and still not a full Linux-style host network namespace.

**Decision.** StreamCast ships as a **native Windows executable** and is the
recommended deployment. Docker is supported for the media-serving and
transcode components on **Linux** hosts (where `network_mode: host` works),
but is not the recommended path on Windows.

**Rationale.** The user asked for a Windows host. On Windows, the container
path costs full multicast discovery — which is exactly the mechanism that
finds Samsung TVs — and buys nothing in return. A native binary also avoids:
WSL2 path translation, a second NAT layer between the TV and the media
server, and the "the TV can reach the container but not the host" class of
advertised-IP bugs.

**Consequences.**

- Windows is a **first-class target**, not a port. The SSDP socket, path
  handling, process management, and firewall interactions all get Windows-
  specific treatment ([`WINDOWS.md`](WINDOWS.md)).
- Manual device entry by URL is a **required** feature, not a nicety — it is
  the only reliable path in a container, and the escape hatch when multicast
  is blocked by a router or a firewall.
- The advertised media URL must be the **host's** LAN address, never the
  container's bridge address. This is why `--host` exists.
- Docker documentation is provided but marked as the secondary path.
- A `streamcast doctor` command ships with the app to diagnose exactly these
  conditions.

**Revisit if:** Docker Desktop's host networking matures to be equivalent on
Windows, or a Windows-native multicast relay becomes practical.

---

## ADR-020: Windows is the primary platform, not just a port

**Status:** Accepted.

**Context.** StreamCast could be built for macOS first with Windows added
later, or the reverse.

**Decision.** Windows is the **primary** target. The ordering of the roadmap
reflects this: the Windows-specific work (socket options, path handling,
process management, firewall diagnosis, service mode) lands in Phase 1, not
as a later "port it" phase.

**Rationale.** The deployment reality determines which edge cases get
designed in rather than patched in. Three Windows-specific issues are
*architectural*, not cosmetic:

1. **The SSDP Discovery Service conflict** — Windows ships a service that
   drains the NOTIFY messages that Samsung TVs depend on. This changes the
   discovery design, not just a config file.
2. **Multicast socket semantics differ from Linux** — Windows delivers
   multicast to every socket in the group, which changes how the socket layer
   is written.
3. **The firewall is a first-class failure mode** — an inbound rule is
   required for the TV to fetch the file, and its absence is silent from the
   app's point of view.

**Consequences.**

- The setup experience includes a `streamcast doctor` preflight that checks
  the SSDP service, the network profile, the firewall rule, and LAN
  reachability — the four things that actually break on Windows.
- **No administrator privileges are required for normal operation.** The
  firewall rule and the service stop are one-time steps that the doctor
  prints as copy-pasteable commands. Requiring elevation would be a
  significant adoption barrier for a self-hosted tool.
- Service mode (start at boot, run without a logged-in user) is in scope.
- macOS and Linux remain supported, but Windows-specific behaviours are not
  retrofitted onto them — the platform layer is explicit.

---

## ADR-021: Resource URLs use opaque IDs, never filenames

**Status:** Accepted.

**Context.** The media server could address resources by filename
(`/m/session/Arrival.mkv`) or by an opaque ID (`/m/session/r7f2a91`).

**Decision.** Resources are addressed by an opaque ID. The filename never
appears in the URL.

**Rationale.** This one decision removes a whole category of problems:

| Problem | Solved because |
|---|---|
| URL encoding of spaces, `#`, `?`, `%` | The ID is hex/alphanumeric |
| Windows path separators and drive letters | Not in the URL |
| UNC paths (`\\NAS\share`) | Not in the URL |
| Windows reserved device names (`CON`, `NUL`, `LPT1`) | Never reaches the filesystem layer |
| Directory traversal | The ID is not a path at all |
| Path disclosure to the TV or to a network observer | The ID leaks nothing |
| Filename case-sensitivity mismatches | The ID is case-insensitive by construction |

**Consequences.** The media server maintains a per-session map from ID to
resource. That map *is* the allowlist: an ID that is not in the map returns
404. The session token is 128 bits of randomness; resource IDs need only be
unguessable within a session and can be short.

This also means one session can serve a transcoded artifact, a sidecar
subtitle, and a cached file without the URL revealing which.

---

## ADR-022: A library manager is now in scope

**Status:** Accepted (supersedes [ADR-007](DECISIONS.md#adr-007-a-sender-with-a-library-not-a-media-server)).

**Context.** The original spec scoped the project as a sender with no library
management. The user then clarified the shape they actually want: navigate
through the video libraries including collections and folders, with movie and
TV-show information — cover images, descriptions, IMDb information.

This is the primary user journey, not an optional extra.

**Decision.** StreamCast now includes a library layer: scanning and
classification, a local SQLite index, metadata matching against TMDB and
TVmaze, artwork caching, collections, watch state, and full-text search.

**Rationale.** A sender that can only accept a filesystem path is a tool for
people who already know what they want. A sender that shows you *your
library*, with artwork and descriptions, is a product you open every day. The
scoping argument in ADR-007 was sound but answered the wrong question: the
competition is not Jellyfin. Jellyfin is a multi-user media server for a
household with many clients; StreamCast is a single-user sender that needs a
good way to choose what to send to a TV. Those are different jobs.

**Consequences.**

- The project grows substantially: a scanner, a matcher, an artwork cache, a
  schema, and a real UI surface. This is the largest single scope increase
  in the project's history.
- The catalogue remains **local** and **single-user**. No accounts, no
  multi-user libraries, no watch-state sync, no remote streaming. Those stay
  out of scope.
- The app now makes **outbound internet requests** for metadata. This
  changes the privacy posture, so [ADR-011](DECISIONS.md#adr-011-no-telemetry-ever)
  is amended: telemetry is still prohibited, but metadata lookups are
  explicitly permitted, and only the cleaned title and year are ever sent.
  File paths, filenames, and watch history never leave the machine.
- A TMDB API key becomes necessary for full metadata coverage. The app must
  still work without one, so it is optional and the key is the user's own.
- TMDB and TVmaze both require visible attribution. This is a licence
  condition, not a nicety, and it is a release blocker.
- SQLite is used, via a **pure-Go** driver, to keep the single static binary
  and trivial cross-compilation to Windows intact.

**Revisit if:** the library layer starts absorbing multi-user or sync
features. That is the signal to stop and split it into a separate project.

---

## ADR-023: SQLite with a pure-Go driver

**Status:** Accepted.

**Context.** The library layer needs a persistent index: movies, series,
seasons, episodes, collections, watch state, artwork references, and a
full-text search index. It must survive restarts, support concurrent reads
while a scan writes, and work on Windows without complicating the build.

**Options.**

| Option | Pros | Cons |
|---|---|---|
| **SQLite (pure Go)** | Single file, no server, FTS5, mature | One extra dependency |
| SQLite (cgo, `mattn/go-sqlite3`) | Fastest | **Breaks the single static binary** and complicates cross-compilation to Windows |
| BoltDB / bbolt | Embedded, pure Go, fast | No SQL, no FTS5 — FTS5 is the reason for SQLite |
| JSON files | Trivial | No querying, no FTS, whole-file rewrites, no concurrent access |
| A server database | Powerful | Requires a service — against the "no daemon" principle |

**Decision.** Use SQLite via **`modernc.org/sqlite`**, a pure-Go translation
of the C library. Not `mattn/go-sqlite3`.

**Rationale.** `mattn/go-sqlite3` requires cgo, which means a C toolchain on
every contributor's machine and a per-platform cross-compilation dance —
exactly what [ADR-001](DECISIONS.md#adr-001-implementation-language) is trying
to avoid. `modernc.org/sqlite` is pure Go, so `GOOS=windows go build` still
produces a single static executable with no toolchain.

FTS5 is the deciding functional factor: full-text search over the local
index is a requirement, and FTS5 is only available in SQLite.

**Consequences.**

- The build stays dependency-light: the standard library, `modernc.org/sqlite`,
  and a minimal set of protocol libraries.
- `modernc.org/sqlite` is slower than the cgo build. For a library index
  this is not the bottleneck — the metadata API calls and artwork downloads
  are network-bound.
- FTS5 must be enabled at schema creation. If a future SQLite build lacks
  it, a `LIKE`-based fallback is required; the search API should abstract
  this so the fallback is a swap, not a rewrite.
- Schema migrations are versioned and applied automatically at startup.
- The database lives in the platform's app-data directory
  (`%APPDATA%\StreamCast` on Windows) and is backed up by the user like any
  other local data. It is a cache as well as an index: it can be deleted and
  rebuilt from the filesystem, though watch state would be lost.

---

## ADR-024: TMDB for movies, TVmaze as the no-key fallback

**Status:** Accepted.

**Context.** Metadata is needed for movies and TV shows. The obvious choices
are TMDB (the de facto standard, excellent coverage and artwork) and TVmaze
(free, no key, good TV data).

**Decision.** Use **both**, configured per media type:

| Media type | Providers, in order |
|---|---|
| Movies | TMDB |
| TV series | TMDB, then TVmaze |

**Rationale.**

- **TMDB is the only source with good movie coverage.** It has consistent
  artwork, overviews, IMDb IDs, genres, and runtimes for films, and it covers
  series, seasons, episodes, and people.
- **TMDB requires an API key.** Requiring it would mean the app does not work
  out of the box, and would violate
  [ADR-011](DECISIONS.md#adr-011-no-telemetry-ever)'s spirit of no required
  credentials.
- **TVmaze needs no key at all** and has excellent episode-level metadata —
  episode titles, overviews, air dates, and images. It is the fallback that
  keeps the app useful with zero setup.
- Sharing a TMDB key across all users of an open-source project would get it
  rate-limited immediately and revoked by TMDB. Each user brings their own.
- **TVmaze is not a complete replacement for TMDB** — its movie coverage is
  poor — so it is a fallback for TV, not the primary source.

**Consequences.**

- The TMDB key is optional. Without it: TV still matches via TVmaze, and
  movies fall back to filename-derived metadata (title, year, and the local
  artwork placeholder). The app must never refuse to start.
- The setup flow links to the TMDB key request page and explains the
  benefit, without blocking anything.
- Both providers need **rate limiting**: TMDB ~40 req/s, TVmaze 2 req/s
  (20 per 10 s). A shared token-bucket client honours `Retry-After` on a
  `429`.
- Both require **visible attribution**: the TMDB logo and the notice
  *"This product uses the TMDB API but is not endorsed or certified by
  TMDB."*, and the equivalent for TVmaze. These are release blockers, not
  optional credits.
- The provider list is configurable, so a third provider can be added
  without touching the matcher.

---

## ADR-025: Subtitles are a first-class feature, not a casting detail

**Status:** Accepted.

**Context.** The first draft of the spec treated subtitles as a Should-tier
detail of the transcoding layer: "support external sidecar subtitles by
burning them in, since DLNA renderers generally cannot display external
subtitles."

That was wrong in its framing. Subtitles are a distinct feature with a
distinct protocol problem, and the user named it explicitly.

**Decision.** Subtitles get their own design document
([`SUBTITLES.md`](SUBTITLES.md)), their own requirements (FR-SUB-1 … 19),
their own data model, and their own UI surface. The casting layer gains a
`SubtitleAction` in the delivery plan, but the subtitle logic lives in its
own module.

**Rationale.** The problem is not "add a file to the stream" — it is that
**there is no standard way to select a subtitle track at all.** UPnP AV has
no such verb. Each vendor invented a private extension, the extensions
conflict, and the reliable HTTP details (a definite `Content-Length`, the
`CaptionInfo.sec` header, a `SEC_` User-Agent) are not discoverable from any
specification. Jellyfin shipped a working subtitle implementation for years
before someone found that Samsung TVs ignored it because the *HTTP response*
was wrong, not the metadata.

Treating this as an afterthought would have produced exactly the failure the
user is trying to avoid.

**Consequences.**

- The subtitle delivery decision is a first-class part of the plan the user
  sees, with a stated reason.
- The DLNA default is the **remux-with-embedded-subtitle** path, not
  sidecar delivery and not burn-in. It is seconds of work, lossless, and far
  more compatible.
- Burn-in is the universal fallback and is always opt-in, always explained,
  and always cached.
- The library layer discovers sidecar files and embedded tracks so the
  choices are visible before playback.
- On Cast, subtitles are a native, switchable track — which makes Cast the
  better target when subtitles matter.

---

## ADR-026: Subtitle delivery is vendor-specific by nature

**Status:** Accepted.

**Context.** Delivering a sidecar subtitle to a TV requires non-standard
extensions:

- Samsung: a `sec:CaptionInfoEx` DIDL-Lite element, the `sec` namespace
  declared on the root element, and a `CaptionInfo.sec` **response** header.
- Some Samsung renderers additionally branch on the request's `User-Agent`
  containing `SEC_`.
- Panasonic-style renderers (some LG models): `pv:subtitleFileUri`.
- Cast: a WebVTT track with CORS headers.

**Decision.** Implement these extensions explicitly, per vendor, in the
protocol adapter layer — and document each as a compatibility measure with a
named source, rather than as if it were part of the standard.

**Rationale.** These are de-facto standards: widely implemented, undocumented,
and necessary. Pretending the standards cover them would produce a system
that fails silently on the exact devices it targets. But pretending they
*are* standard would invite other implementations to rely on them.

The `SEC_` User-Agent is the sharpest example. It is a compatibility shim
for a specific vendor's firmware, and it is only ever sent on subtitle
requests — the same reason Jellyfin encodes it as a per-device-profile
`HttpHeaderInfo` rule rather than a global default.

**Consequences.**

- Each quirk gets a comment naming the device and the source.
- The `SEC_` User-Agent is scoped to subtitle requests on Samsung targets
  only. The media requests keep an honest, plain User-Agent.
- Because these behaviours vary by model year, the device-profile table
  carries a `subtitleDelivery` field: `native`, `sidecar`, `sidecar-sec`,
  `embed`, or `none`.
- The plan shown to the user names the method in plain language — "remuxing
  the subtitle into the file" — not the vendor extension behind it.

---

## ADR-027: StreamCast is a Media Server (DMS) as well as a Media Renderer client

**Status:** Accepted.

**Context.** The user wants the catalogue browsed **from the TV**: the server
publishes what is available and the TV picks from it, using its own remote and
its own menus.

**Decision.** StreamCast publishes a **UPnP Media Server (DMS)**: a
`ContentDirectory` service that the TV browses, alongside its existing role as
a control point that pushes media to a renderer.

**Rationale.** A DMS gives the user exactly what was asked for — the TV's own
browse UI, driven by the TV's own remote, showing our catalogue — with **no
TV-side app install**. That is the property that makes the difference between
a product that works on the Samsung in the living room and one that does not.

The alternative, a **custom Cast receiver**, would give far more control over
the TV-side interface (our own HTML, our own subtitle overlay, our own
transport bar). But:

- It only reaches Cast-capable devices — LG 2024+, Samsung 2026+, Chromecast.
- **Most Samsung TVs do not have Cast**, and the user's primary target is a
  Samsung. Choosing the custom receiver would exclude it.
- It requires hosting a receiver application, which is a supply-chain and
  availability liability. `go2tv` depends on a closed hosted receiver at
  `cast-receiver.go2tv.app` that is not in its own repository; that is a
  liability worth avoiding in a project meant to be self-hosted and MIT
  licensed.

**Consequences.**

- The ContentDirectory service is a **new module** (`internal/protocol/dms`).
  It publishes the catalogue as `object.container` and `object.item.videoItem`
  objects, with the `upnp:class` values a TV's menu expects.
- The DMS and the DMR client share the same **media server** — the HTTP
  server that serves the bytes — and the same **catalogue**. There is one
  source of truth for what exists.
- The TV pulls a file it chose from the catalogue exactly as it pulls a file
  we pushed to it. The media server is therefore on the critical path for
  *both* interaction styles.
- The catalogue the TV browses is the **same one** the web UI shows: the
  SQLite index, with the metadata, artwork, and collections from
  [`LIBRARY.md`](LIBRARY.md).
- Artwork is exposed through the DMS as `object.item.imageItem.photoAlbum`
  resources, so the TV renders poster art in its own menu.

**Revisit if:** the user gains a Cast-capable TV and wants a fully custom
on-screen interface. That is the point at which a custom Cast receiver
becomes worth its cost, and it can be added as another adapter without
disturbing this one.

---

## ADR-028: Native subtitle rendering by default; a styled live overlay on request

**Status:** Accepted.

**Context.** The user needs to configure subtitle **font, size, and colour**.
That requirement collides with a hard fact about DLNA.

**The fact.** A DLNA renderer draws the subtitles itself, with its own
settings, and there is no protocol-level control over that styling. Two
independent sources confirm it:

> "There is no specification of how to do subtitles right, neither in UPnP or
> DLNA. It ultimately is a question of how DMR wants the subtitles to be."
> — [Stack Overflow, DLNA subtitle display](https://stackoverflow.com/questions/14305855/c-dlna-subtitle-display-implementation-with-platinium-library)

> "A styled `.ass` or `.ssa` file: convert it with ASS to SRT. TVs often print
> its styling as text."
> — [SubtitleMedic, What Is an ASS File?](https://subtitlemedic.com/blog/what-is-an-ass-file)

Universal Media Server's extensive subtitle styling options (font scale,
outline, blur, margin, colour) apply only to subtitles **it** renders while
transcoding. They have no effect on subtitles a renderer draws.

**Decision.**

1. **Default: native rendering.** The subtitle is delivered to the TV and
   drawn by the TV. Fast, no re-encode, works on every device, and the track
   can usually be switched instantly.
2. **On request: a styled live overlay.** When the user wants a specific
   font, size, or colour, StreamCast composites the subtitle layer into the
   video itself, live, using the user's style settings, and serves the
   result as an ordinary video stream. The TV plays a plain video and has no
   idea the subtitles are there.

**Rationale.** The styled mode is not burn-in. Burn-in writes subtitles into
the pixels of a *file*, permanently and irreversibly. The styled overlay
composites the layer into a *live stream* at play time, so:

- The user's style settings apply at the moment of casting, not at some
  earlier conversion.
- Switching tracks or adjusting the style restarts the render, not a
  multi-minute file conversion.
- Nothing is written to the media file.

**Consequences.**

- The styled path **requires a video re-encode**, which is the expensive
  operation. It is therefore opt-in and the UI states the cost plainly.
- The default path stays cheap: direct play, no re-encode, instant start.
- The subtitle style settings live in the **cast-time request**, not in a
  global preference, so different languages or shows can be styled
  differently.
- `SubtitleAction` gains a `StyledOverlay` value alongside `Native`,
  `Sidecar`, `Embed`, and `Burn`.
- On a Cast target, the styled overlay is not needed: the Cast receiver
  renders WebVTT natively and the styling is controlled by the receiver's
  own settings, which we can influence but not fully own.

**Rejected: styling via ASS/SSA.** Sending a styled ASS file and hoping the
TV honours it is unreliable — the styling is frequently printed as literal
text. The styled overlay is the only approach that gives deterministic
control.

---

## ADR-029: The admin UI is a local web app

**Status:** Accepted (confirms [ADR-013](DECISIONS.md#adr-013-the-web-ui-is-served-locally-not-a-desktop-app)).

**Context.** The user confirmed a browser-based admin UI is acceptable, and
that they do **not** need to control casting from a phone.

**Decision.** The admin UI is a local web application served by the binary.
It binds to `127.0.0.1` by default. LAN access stays opt-in, but it is no
longer a first-class requirement.

**Rationale.** One build serves desktop and phone if LAN access is ever
wanted, it avoids shipping a second language for a native shell, and it keeps
the single-static-binary property. The user's confirmation removes the
mobile-first pressure that would have argued for a responsive-first design.

**Consequences.**

- The web UI is designed desktop-first, with a responsive layout as a
  courtesy rather than a requirement.
- LAN access can be deferred; it is no longer on the critical path.
- The subtitle styling controls live in the admin UI, in the cast panel, and
  apply to the cast being made.

---

## ADR-022a: Real-device findings from the Samsung Q80 (2026-12-21)

**Status:** Accepted. These are corrections to the protocol design, found by
testing against a real TV rather than the emulator.

### The metadata escaping must use named entities

Go's `xml.EscapeText` emits the numeric character references `&#34;` and
`&#39;` for the quote and apostrophe. Those are valid XML, but **Samsung's
parser rejects them**: a Q80 answered `402 Invalid Args` for DIDL-Lite
metadata escaped that way, and accepted the identical metadata escaped with
the named entities `&quot;` and `&apos;`.

This is a Samsung parser bug — the numeric form is conformant — but it is a
real device, so it has to be worked around. The escaping now emits the named
forms.

This one was invisible to the emulator, which accepted either. It would have
broken every Samsung cast.

### The DLNA headers must keep their camelCase

`http.Header.Set` canonicalises the key, which turns
`contentFeatures.dlna.org` into `Contentfeatures.dlna.org` and
`transferMode.dlna.org` into `Transfermode.dlna.org`. **Samsung's firmware is
case-sensitive here** and ignores the headers otherwise.

The media server now writes those two headers directly into the header map,
bypassing `Set`, so the camelCase survives to the wire. This was verified by
reading the raw bytes off a socket.

### The device description is at `/dmr`, not `/dmr/description.xml`

The real TV serves its description document at the path `/dmr` — a bare path
with no filename. The `LOCATION` header in its NOTIFY points there, so the
sender must follow it rather than assuming a conventional path.

### The control URLs are `/upnp/control/<ServiceName>1`

Not the `/dmr/<Service>/control` shape the emulator uses. This is why control
URLs are always read from the description document and never constructed.

### What the TV actually does, in order

Captured from a real Q80 fetching a served file:

1. `HEAD /file.mp4` — the probe, with no `User-Agent` and no `Accept-Ranges`.
2. `GET /file.mp4` — a full fetch, no `Range`.
3. `HEAD` then `GET` with `Range: bytes=0-`.
4. `GET` with `Range: bytes=<offset>-` — **the seek bar**, at a 64 KiB or
   96 KiB granularity.

The range granularity is worth noting: the TV seeks in fixed-size chunks
rather than to an exact byte, so a seek lands within one chunk of the target.

### The renderer needs a LAN-reachable URL

A URL of `http://127.0.0.1:PORT/...` fails with `716 Resource not found`,
because on the TV, 127.0.0.1 is the TV itself. The advertised address must be
the host's LAN address. This is why the media server binds to a specific
interface and advertises that interface's address.

### Observed state machine

`NO_MEDIA_PRESENT` → `TRANSITIONING` (while the file is fetched) →
`PLAYING`. A renderer that has accepted the URI but not been told to play is
in `STOPPED`, so the sender must not treat `STOPPED` as a failure during the
`SetAVTransportURI` → `Play` window. See ADR-016.

---

## ADR-022b: Second-instance discovery, and what a real TV actually does

**Status:** Accepted.

**Context.** Testing the CLI against a real TV exposed a design flaw that the
emulator could not: every CLI command started its own application instance,
and the second instance could not bind UDP 1900 because the first still held
it. On Linux and macOS, `SO_REUSEADDR` alone does not permit two sockets on
the same port — `SO_REUSEPORT` is required.

**Decision.**

1. `SO_REUSEPORT` is set on Unix (it was already set on Windows via
   `SO_REUSEADDR`, which is what Windows needs). Two instances can now listen
   on UDP 1900 and both receive every datagram.

2. The control commands (`pause`, `play`, `stop`, `seek`) fall back to a
   **direct device connection** when discovery cannot start, using a device
   URL from `STREAMCAST_DEVICE_URL` or a `--device-url` flag. A control
   command no longer depends on the discovery socket being free.

**What the real TV was measured to do**

Against a Samsung Q80 Series (55), `QN55Q80TAGXZD`, Tizen, 4K, wireless:

| Observation | Detail |
|---|---|
| M-SEARCH is answered | Immediately, with `LOCATION: http://<ip>:9197/dmr`. |
| NOTIFY is rare | None observed in 35 s of passive listening. The device was found by M-SEARCH. |
| The description is at `/dmr` | A bare path with no filename. |
| Control URLs are `/upnp/control/<Service>1` | Not the `/dmr/<Service>/control` shape the emulator uses. |
| Fetch sequence | `HEAD` probe → full `GET` → `HEAD` → `GET` with `Range: bytes=0-` → `GET` with `Range: bytes=<offset>-` at a 64 KiB granularity. |
| Paused state | `PAUSED_PLAYBACK`, not `PAUSED`. |
| A loopback media URL | Fails with `716 Resource not found`, because on the TV, 127.0.0.1 is the TV. |
| DIDL-Lite escaping | `&#34;` is rejected with `402 Invalid Args`; `&quot;` is accepted. |
| DLNA header casing | `Contentfeatures.dlna.org` is ignored; `contentFeatures.dlna.org` is honoured. |

**Correction to the earlier research.** The widely repeated claim that
"Samsung TVs do not answer SSDP M-SEARCH" is **not true for this model** — it
answered instantly. It remains true for some other Samsung models, and the
research that first reported it was a single user's observation. The correct
posture is to do both: probe with M-SEARCH *and* listen for NOTIFY. Neither
alone covers every model.

**Consequences.**

- The `PAUSED_PLAYBACK` state is handled, so a paused stream no longer looks
  stopped and a resume no longer looks like a failure.
- The `SO_REUSEPORT` requirement is documented, because forgetting it breaks
  every second instance.
- The real-device test remains opt-in, so CI is unaffected.
