# Contributing to StreamCast

Thanks for considering a contribution. This project is young and the
specification is the source of truth — read the relevant document first.

---

## Getting set up

**Requirements:**

- Go 1.22+ (or whichever language ADR-001 settles on)
- `ffmpeg` and `ffprobe` — `brew install ffmpeg` / `apt install ffmpeg`
- A smart TV on the same LAN, if you want to test casting

```bash
git clone https://github.com/<org>/streaming-tv.git
cd streaming-tv
go build ./...
go test ./...
./streamcast devices
```

---

## How to contribute

1. **Open an issue first** for anything beyond a trivial fix. This prevents
   duplicated effort and lets us agree on the direction before you write code.
2. **Keep changes focused.** One concern per pull request.
3. **Write tests.** Protocol code especially — see the testing strategy below.
4. **Open a pull request** against `main`. CI runs on macOS, Linux, and Windows.

---

## Code layout

```
cmd/streamcast/          CLI entry point
internal/
  discovery/             SSDP, mDNS, description parsing, device registry
  protocol/
    dlna/                UPnP AV control point
    cast/                Google Cast v2 sender
    airplay/             AirPlay video sender
  media/                 HTTP media server, ranges, sources, sessions
  capability/            ffprobe wrapper, device profiles, negotiator
  transcode/             ffmpeg pipeline, encoder selection, cache
  library/               scanner, naming, SQLite index, metadata, artwork
  subtitle/              discovery, conversion, delivery planning, burn-in
  session/               Orchestration: pick → negotiate → cast → control
  ui/                    HTTP API, SSE, static asset serving
  config/                Configuration loading and precedence
docs/                    Specification (this directory)
```

**Dependency rules:**

- The core depends only on the Go standard library plus a minimal set of
  MIT/BSD/Apache-2.0/ISC libraries. Anything else needs an ADR.
- No copyleft dependencies in the core. If you need one for an optional
  adapter, isolate it in its own package that is not linked into the main
  binary, and discuss it in an issue first.
- Prefer the standard library over a library. `encoding/xml` over an XML
  library, `net/http` over a framework.

---

## Where the tricky parts are

These areas need care. If you touch them, read the linked document first.

| Area | Document | The trap |
|---|---|---|
| DLNA quirks | [`PROTOCOLS.md`](PROTOCOLS.md#2-dlna--upnp-av-upnp-av-10) | The fallback chain and the 705 retry are not optional. |
| Range handling | [`PROTOCOLS.md`](PROTOCOLS.md#5-http-range-semantics) | Must never buffer a whole file. |
| Negotiation | [`TRANSCODE.md`](TRANSCODE.md) | The "never re-encode video needlessly" rule is enforced by a test. |
| Library scanning | [`LIBRARY.md`](LIBRARY.md) | Never drop a file. An unmatched file is still playable. |
| Subtitles | [`SUBTITLES.md`](SUBTITLES.md) | The `subtitles` filter parses its argument as a filter graph — a Windows path breaks it. |
| XML parsing | [`SECURITY.md`](SECURITY.md#24-untrusted-device-responses) | Harden against XXE. |
| Process management | [`TRANSCODE.md`](TRANSCODE.md#33-transcode) | ffmpeg must never be leaked or invoked via a shell. |

---

## Testing

### Test types

| Type | Where | What to cover |
|---|---|---|
| Unit | `_test.go` next to the code | Parsing, decisions, pure functions |
| Property | `*_test.go` with `testing/quick` | Invariants that must hold for all inputs |
| Golden | `testdata/` | Recorded SOAP and protobuf exchanges |
| Integration | `*_integration_test.go` (build-tagged) | Real ffmpeg, real HTTP |
| Protocol simulator | `internal/testsim/` | A fake DMR that speaks SOAP and serves HTTP |
| Manual | `docs/DEVICE-COMPATIBILITY.md` checklist | Real hardware |

### Golden fixtures

The most valuable fixtures are **recorded SOAP exchanges from real Samsung and
LG TVs**. If you have a TV, run `streamcast diagnose <device> --verbose`,
capture the output, and open a pull request adding it under
`internal/protocol/dlna/testdata/`. Redact your network details.

The simulator lets you test the full cast flow in CI without hardware:

```bash
go test ./internal/protocol/dlna/... -run TestCastAgainstSimulator
```

### Test rules

- **No test may require a network.** The simulator covers that.
- **No test may require ffmpeg** unless it is build-tagged `integration`.
- **Every ffmpeg invocation in a test must assert that the process was
  reaped.**
- A bug fix must come with a test that fails without the fix.

---

## Code style

Follow standard Go conventions (`gofmt`, `go vet`, `golangci-lint` in CI).

Beyond that:

- **Errors are typed and wrapped.** Use `fmt.Errorf("...: %w", err)` so
  callers can inspect the cause. Protocol errors must be distinguishable
  (see the error table in [`PROTOCOLS.md`](PROTOCOLS.md#28-error-codes)).
- **Comments explain *why*, not *what*.** The code says what it does; the
  comment says why it does it that way and what breaks otherwise.
- **Every quirk gets a comment naming the device.** "Samsung firmware returns
  705 while it probes the URL — see issue #123." This is how the next
  contributor understands it.
- **Magic numbers get names.** `dlnaFlagsFile` is better than
  `"01300000000000000000000000000000"`.
- **No panics in library code.** Return an error.
- **Contexts are threaded through.** Every I/O path takes a `context.Context`
  with a deadline.

---

## Commit messages

```
<type>(<scope>): <subject>

<optional body>

<optional footer>
```

Types: `feat`, `fix`, `docs`, `refactor`, `test`, `perf`, `build`, `ci`, `chore`.

Examples:

```
feat(dlna): add the SetAVTransportURI fallback chain

Strict renderers reject a specific protocolInfo but accept a generic
one. Try the specific profile first, then video/mpeg, then empty
metadata, verifying playback after each attempt.

Fixes #87
```

---

## Pull requests

Before opening:

- [ ] `go build ./...` succeeds
- [ ] `go test ./...` passes
- [ ] `gofmt -l .` is empty
- [ ] New behaviour has tests
- [ ] Public API changes update [`API.md`](API.md)
- [ ] Behaviour changes update the relevant spec document
- [ ] User-visible changes update the README

The PR description should explain **what** changed and **why**. If it fixes a
bug, include the device and firmware where you observed it.

---

## Reporting bugs

Include:

1. What you did
2. What you expected
3. What happened
4. `streamcast version`
5. `streamcast diagnose "<device>" --verbose` — **redact your IP addresses and
   device names first**

Device quirks are the hard part of this project. A good bug report with the
raw protocol traffic is worth ten without it.

---

## Adding a protocol

1. Open an issue describing the protocol, the target devices, and why DLNA or
   Cast is insufficient.
2. Implement the `ProtocolAdapter` interface.
3. Implement capability discovery for that protocol.
4. Add a simulator and golden fixtures.
5. Update [`PROTOCOLS.md`](PROTOCOLS.md).

The interface is documented in
[`ARCHITECTURE.md`](ARCHITECTURE.md#32-protocol-adapters).

---

## Licence

Contributions are accepted under the [MIT Licence](../LICENSE). By submitting a
pull request you confirm that you have the right to submit the code and that
it is MIT-compatible.
