# StreamCast — Security

---

## 1. Threat model

### 1.1 What StreamCast is

A local-network media sender. It runs on the user's machine, serves files over
HTTP on the LAN, and controls smart TVs on the same network.

### 1.2 Assets

| Asset | Why it matters |
|---|---|
| The user's media files | Personal, licensed, sometimes sensitive |
| The LAN position of the server | An open file server on the LAN is a foothold |
| The user's network | The server exposes a local HTTP service to every device on the segment |

### 1.3 Adversaries

| Adversary | Capability | Goal |
|---|---|---|
| Another device on the LAN | Unauthenticated HTTP access to the media server | Read files, or use the machine as a pivot |
| A malicious file on the LAN | Indirect — a hostile filename, an oversized file, a malformed container | Denial of service, parser exploitation |
| A compromised renderer | Speaks UPnP/Cast back to the sender | Feed hostile responses to the parser |
| A hostile TV on the network | Same as a compromised renderer | Same |
| A passive network observer | Can read plaintext HTTP on the LAN | See what is being streamed; in a hostile environment, inject content |
| A malicious ffmpeg input | A crafted media file | Exploit ffmpeg — StreamCast inherits this risk entirely |

### 1.4 Out of scope

- Attacks from the public internet. StreamCast binds to the LAN by default.
  There is no port forwarding, no cloud component, and no inbound path.
- Physical access to the host.
- Compromised host OS.
- Side-channel attacks on the host's own TLS stack.

---

## 2. Core mitigations

### 2.1 The media server is the main attack surface

The HTTP server is the only component reachable by untrusted parties (every
device on the LAN).

**Controls:**

| Control | Implementation |
|---|---|
| **Unguessable URLs** | Every session gets a 128-bit random token. Resources are addressed as `/m/<token>/<resource-id>`. Both segments are random. |
| **Strict allowlist** | Only resources explicitly registered for a session resolve. There is no directory traversal, no path parameter, no glob. |
| **Path canonicalisation** | The resolved path is canonicalised and verified to be inside an allowed root *before* it is opened. Symlinks are resolved and re-checked. |
| **No listing** | There is no endpoint that enumerates available files on the host. Only registered resources are reachable. |
| **Session-scoped lifetime** | Routes are removed when the session ends. A URL that worked a minute ago returns 404 now. |
| **Localhost by default** | The media server binds to the LAN interface only when needed for a session, and the web UI binds to `127.0.0.1` unless LAN access is explicitly enabled. |
| **LAN access is opt-in** | `ui.lan_access: false` by default. The web UI is not exposed to the network unless the user asks. |
| **No directory browsing** | The media *browsing* API is separate from the media *serving* API and only exposes files under the configured roots — and only when LAN access is enabled. |
| **Request limits** | A maximum header size, a request timeout, and a per-session concurrent-connection limit. |

**Explicitly not doing:** HTTP Basic auth on the media server. The TV cannot
present credentials, so authentication there would break the protocol. The
protection is the unguessable URL, which is the same model every DLNA sender
uses.

### 2.2 No shell invocation of user-controlled data

ffmpeg is invoked with an **argument vector**, never a shell command string:

```go
// Correct
exec.CommandContext(ctx, "ffmpeg", args...)

// Never
exec.Command("sh", "-c", "ffmpeg "+userInput)
```

This removes an entire class of injection bugs. Filenames with quotes,
spaces, semicolons, or backticks are safe.

### 2.3 Path handling

- The web UI sends a path; the server must not trust it.
- Resolve the path, then verify it is under one of the configured roots.
- Reject paths containing `..` after resolution.
- Follow symlinks but re-validate the final target.

### 2.4 Untrusted device responses

A TV's UPnP description XML and its SOAP responses are attacker-controlled.

| Input | Handling |
|---|---|
| Device description XML | Parsed with a hardened XML parser: no external entity resolution (XXE), no DTD processing, size limit, no network fetches during parse. |
| SOAP responses | Same XML hardening. |
| SSDP responses | Header size limits; the `LOCATION` URL is validated as `http://` to a private address before fetching, to prevent SSRF to internal admin endpoints via a malicious device. |
| SSDP NOTIFY | Same validation as M-SEARCH responses. NOTIFY is unsolicited, so it is a more likely injection vector — the `LOCATION` must be validated before it is fetched, not only after an explicit search. |
| Cast protobuf | Length-prefixed frames are bounds-checked before allocation. A declared length larger than the limit is a protocol error, not an allocation. |
| Device names | Rendered as text, never as HTML. The web UI escapes all device-supplied strings. |

### 2.4.1 A note on discovery as an attack surface

Passive NOTIFY listening ([ADR-015](DECISIONS.md#adr-017-discover-by-listening-for-notify-not-only-by-probing))
means StreamCast accepts unsolicited network input continuously, not just when
the user asks it to search. Two consequences:

- **Validate before fetching.** A NOTIFY can name any `LOCATION`. Only fetch
  descriptions from addresses that are private/link-local, and never from
  loopback, link-local metadata endpoints, or the public internet.
- **Rate-limit.** Cap how many description fetches a single source address
  can trigger, and bound the registry size. A flood of forged NOTIFYs must not
  exhaust memory or the network.

`go2tv` sets the precedent worth copying: it only fetches DLNA descriptions
from private-network addresses that answered discovery themselves, and gates
anything looser behind an explicit "relaxed discovery" opt-in.

### 2.5 Resource exhaustion

| Vector | Control |
|---|---|
| A huge file | Streamed, never buffered. Memory is independent of file size. |
| A huge transcode | A bitrate and resolution ceiling from the target profile; a timeout; a cancellation path that kills ffmpeg. |
| Many parallel sessions | A session cap (default 4) and a per-session connection cap. |
| A slow client | Write deadlines on every response; the connection is dropped on timeout. |
| ffmpeg process leaks | The process group is killed and reaped on stop, on seek, on session teardown, and on app exit. A watchdog reaps orphans. |
| SSDP flood | A response rate limit per source; a bounded device registry. |

### 2.6 Transport security

**The reality:** DLNA is plaintext HTTP and SOAP by design. Google Cast uses
TLS with a self-signed certificate that the client must accept. There is no
way to add authentication to these protocols without breaking the devices.

**Controls:**

- The media server speaks plaintext HTTP, like every DLNA sender. **This is
  only acceptable on a trusted LAN.** The documentation must state this
  plainly.
- The web UI, when LAN access is enabled, is the one component under real
  risk. Mitigations:
  - It is opt-in and off by default.
  - It should be served over HTTPS when LAN access is enabled, with a
    self-signed certificate the user accepts once — or, better, protected by a
    token the user must enter.
  - It must never be exposed to the internet. Documented explicitly.
- **Recommendation:** when `lan_access` is on, require a session token (printed
  in the terminal on startup and entered in the browser). This is a small
  change with a large benefit.
- The Cast TLS certificate is self-signed; verify the protocol, not the
  certificate chain. This is inherent to Cast.

### 2.7 The TV is not trusted either

A compromised renderer could send hostile responses. The parser hardening in
§2.4 covers this. Additionally:

- ffmpeg is the highest-risk dependency. It parses attacker-supplied media.
  StreamCast cannot fix that; it can only keep ffmpeg updated, not pass
  untrusted files to a shell, and not run with elevated privileges.
- Subtitle files (`.srt`) are read by ffmpeg's subtitle filter. They are
  user-selected, but a hostile `.srt` is still an input.

### 2.8 Privacy

- No telemetry, no analytics, no crash reporting by default (ADR-011).
- No internet access during normal operation.
- No accounts, no sign-in, no API keys.
- All state stays on the machine: the config file, the cache directory, and the
  device registry (in memory).
- File paths are never logged at `info` level. They appear only at `debug` and
  in `diagnose` output, which the user chooses to share.

---

## 3. Security checklist before release

- [ ] The media server rejects path traversal, including encoded variants
      (`%2e%2e`, `..%2f`, double-encoding) and symlink escapes.
- [ ] Only registered resources are reachable; there is no enumeration endpoint.
- [ ] Session tokens are at least 128 bits of randomness and are regenerated
      per session.
- [ ] Routes are removed on session teardown; a stale URL returns 404.
- [ ] The XML parser does not resolve external entities or process DTDs.
- [ ] The SSDP `LOCATION` URL is validated against a private-address allowlist
      before it is fetched.
- [ ] Protobuf frame lengths are bounds-checked before allocation.
- [ ] ffmpeg is invoked with an argument vector, never through a shell.
- [ ] ffmpeg processes are killed and reaped on stop, seek, teardown, and exit.
- [ ] The web UI binds to `127.0.0.1` by default.
- [ ] Enabling `lan_access` requires a token, or the UI clearly warns.
- [ ] The web UI escapes all device-supplied strings.
- [ ] No secrets, tokens, or file paths are written to logs at `info` level.
- [ ] The binary runs as an unprivileged user; no setuid.
- [ ] Dependency licence check passes (MIT/BSD/Apache-2.0/ISC only).
- [ ] Dependency vulnerability scan passes.
- [ ] The documentation states plainly that the media server is plaintext HTTP
      and must only be used on a trusted network.

---

## 4. Reporting a vulnerability

Report security issues privately to the maintainers rather than via a public
issue. Include a description, reproduction steps, and the output of
`streamcast diagnose` with the relevant device redacted.

A fix will be released as a patch, and the reporter will be credited unless
they prefer otherwise.
