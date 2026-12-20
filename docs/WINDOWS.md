# StreamCast — Windows Deployment

Running StreamCast on a Windows machine: what changes, what breaks, and how to
make it work.

**This is the primary deployment target.** macOS and Linux remain supported,
but Windows is where StreamCast is expected to run.

---

## 1. The short version

| Concern | Verdict |
|---|---|
| Discovery (SSDP NOTIFY) | **Works** — but the socket needs `SO_REUSEADDR`, and the Windows SSDP Discovery service must not be draining packets |
| Docker for discovery | **Not recommended.** Docker Desktop on Windows does not support host networking by default, and multicast does not cross the bridge |
| The Windows Firewall | **The #1 cause of "it doesn't work".** Needs an inbound rule for UDP 1900 and the media server's TCP port |
| ffmpeg | Install separately. Hardware encoding is available (NVENC / QSV / AMF) but only in the "full" builds |
| Hardware encoding | NVENC (NVIDIA), QSV (Intel), AMF (AMD) — no VideoToolbox equivalent on Windows |
| Paths | Windows path separators, UNC paths, and drive letters all need handling |
| File locking | A file open by another program cannot be transcoded — a real, common failure |

---

## 2. Discovery on Windows

### 2.1 The good news

Windows multicast semantics are **better than Linux** for this use case:

> "The exception to this non-deterministic behavior is multicast sockets. If
> two sockets are bound to the same interface and port and are members of the
> same multicast group, data will be delivered to **both sockets**, rather
> than an arbitrarily chosen one."
> — [Microsoft: Using SO_REUSEADDR and SO_EXCLUSIVEADDRUSE](https://learn.microsoft.com/en-us/windows/win32/winsock/using-so-reuseaddr-and-so-exclusiveaddruse)

On Linux, only one socket per (group, port) receives a given datagram, so a
second listener needs `SO_REUSEPORT`. On Windows, **every** socket in the
group receives it — provided `SO_REUSEADDR` is set before `bind()`.

This matters because StreamCast needs to listen on UDP 1900 while other
software on the same machine may also want it.

**Implementation requirement:** set `SO_REUSEADDR` on the SSDP socket before
binding. In Go this needs `golang.org/x/net/ipv4` or a direct `syscall`, since
the standard library does not expose it. Bind to the **specific interface
address**, not the wildcard — binding to a specific address also avoids
conflicts with the Windows SSDP Discovery service.

### 2.2 The bad news: the Windows SSDP Discovery service

Windows ships a service — *SSDP Discovery Service* — that binds UDP 1900 and
**drains** the NOTIFY messages. A custom listener then sees nothing.

> "Windows already runs its own SSDP Discovery service. This service 'drains'
> all the Notify messages and therefore you will never see the message in
> your own discovery service. To make it work on Windows, stop the SSDP
> Discovery from the Service manager (launch services.msc)"
> — [`pkapteijn/samsungtv-rc`](https://github.com/pkapteijn/samsungtv-rc)

**This is a hard requirement for the primary platform.** StreamCast must:

1. **Detect the conflict at startup** — try to bind UDP 1900 on the specific
   interface address and report whether another process holds it.
2. **Tell the user exactly what to do**, with the precise command:

   ```powershell
   Stop-Service -Name SSDPDiscovery
   Set-Service -Name SSDPDiscovery -StartupType Manual
   ```

   `Set-Service … -StartupType Disabled` also works but breaks Windows'
   own "Cast to Device" feature, so *Manual* is the better default.
3. **Offer to do it for them** — an optional elevated helper, or simply a
   copy-pasteable command. StreamCast must **not** silently require admin
   rights for normal operation; discovery can proceed without the service
   stopped in many cases, because the SSDP service's presence does not
   necessarily prevent M-SEARCH *responses* — it primarily affects NOTIFY.

**Do not require administrator privileges.** StreamCast should run as a normal
user. The firewall rule and the service stop are one-time setup steps that
the setup wizard offers to perform or print.

> **Note:** the SSDP Discovery service is disabled by default on Windows 10
> and 11 on many configurations, and its *Network Discovery* firewall rules
> are tied to the **Private** network profile. If the machine is on a Public
> profile, both the service and the firewall rules behave differently.

### 2.3 Network profile

The Windows Firewall assigns different rules per network profile
(Domain / Private / Public). StreamCast's media server must be allowed on the
profile the machine is actually using.

**Setup requirement:** the wizard must detect the current profile and report
it, because a server blocked on Public is a silent failure — the TV gets a
connection refused and the user sees nothing.

### 2.4 The Firewall rule

Two inbound rules are needed:

| Rule | Direction | Port | Why |
|---|---|---|---|
| SSDP discovery | Inbound | UDP 1900 | To receive NOTIFY and M-SEARCH responses |
| Media server | Inbound | TCP <port> | The TV connects **back** to this machine to fetch the file |

PowerShell:

```powershell
# SSDP discovery
New-NetFirewallRule -DisplayName "StreamCast SSDP" `
  -Direction Inbound -Protocol UDP -LocalPort 1900 -Action Allow -Profile Private

# Media server (replace 19100 with the port StreamCast is configured to use)
New-NetFirewallRule -DisplayName "StreamCast Media" `
  -Direction Inbound -Protocol TCP -LocalPort 19100 -Action Allow -Profile Private
```

A subtlety: Windows blocks *inbound responses to outbound traffic* by default.
SSDP M-SEARCH responses are unicast replies to an outbound packet. If the
"allow unicast response to multicast" rule is missing, the M-SEARCH reply is
silently dropped. There is a built-in firewall option for this, but it is not
always enabled on a clean install.

**Verification:** the setup wizard must include a **self-test** that proves
the media server is reachable from another machine on the LAN. If the test
fails, the wizard names the firewall as the likely cause and prints the rule
to add.

---

## 3. Docker on Windows

**Recommendation: do not use Docker for the discovery path.** Docker is
acceptable only for the media-serving and transcode components, and even then
it complicates the setup.

### 3.1 Why host networking is needed

SSDP and mDNS are multicast. Multicast does not cross Docker's bridge
network.

> "Run the container with `network_mode: host`. Discovery works by
> multicast, and multicast does not get into a container behind Docker's
> bridge network."
> — [beacon networking guide](https://github.com/mihaitom/beacon/blob/main/docs/help/guides/networking.md)

### 3.2 The Windows-specific problem

Docker Desktop on Windows runs containers inside **WSL2**, behind a NAT
network. Multicast from the LAN does not cross into it.

> "On Windows Docker Desktop: Containers run in WSL2 (isolated NAT network);
> Multicast from your LAN doesn't cross into the container."
> — [r/HomeAssistant — HomeKit discovery on Windows Docker Desktop](https://www.reddit.com/r/HomeAssistant/comments/1sokqfl/)

And:

> "Docker Desktop does not support `--network host` on macOS and Windows."
> — [OpenCloudTouch network configuration](https://opencloudtouch.org/docs/network-config)

Docker Desktop 4.34+ has an opt-in **"Enable host networking"** setting
(*Settings → Resources → Network*), which makes `--net=host` work on
Windows. It is off by default and still not fully equivalent to a Linux host
network namespace.

> "Docker Desktop does not support `--network host` on macOS and Windows.
> You need to use port mapping and configure your firewall to allow
> multicast."

**Conclusion:** in Docker on Windows, SSDP NOTIFY discovery is **unreliable
at best**. The mitigations:

| Mitigation | Notes |
|---|---|
| Manual device entry by URL | Always available. `http://192.168.1.20:9197/dmr` for Samsung, or the LG description URL. This is the reliable path in Docker. |
| `--host` override for the media URL | The TV must reach the **host's** LAN IP, not the container's bridge IP. |
| Port mapping | Publish the media TCP port. Publish UDP 1900 if the container is on the host network. |
| Run natively instead | **The recommended path.** |

### 3.3 The recommended Windows deployment

**Native Windows binary.** No container, no WSL2, no multicast surprises.

```
streamcast.exe serve D:\Movies --port 19100
```

If a container is required (for example, to run on a server), use
`network_mode: host` on **Linux** hosts, and accept that on Windows
Docker Desktop you must use manual device entry.

---

## 4. ffmpeg on Windows

### 4.1 Getting it

| Source | Notes |
|---|---|
| [`winget install ffmpeg`](https://forgepc.co.uk/how/how-to-install-ffmpeg-windows) | The `Gyan.FFmpeg` package. Easiest. |
| [gyan.dev builds](https://gyan.dev/ffmpeg/builds) | The build the FFmpeg project itself links to. |
| [BtbN builds](https://github.com/BtbN/FFmpeg-Builds/releases) | The other official Windows builder, with automated daily builds. |

**Use the "full" / "GPL" static build.** The "essentials" build omits
hardware encoders.

> "Hardware encoding support is in every gyan.dev build: AMF (AMD), NVENC
> (NVIDIA) and libvpl (Intel Quick Sync) are listed for all variants."

### 4.2 Checking what is available

```powershell
ffmpeg -hide_banner -encoders | Select-String "nvenc|qsv|amf|vaapi"
```

The equivalent of the macOS `videotoolbox` check. StreamCast runs this at
startup, caches the result, and picks the best available encoder.

### 4.3 Encoder selection on Windows

| GPU | H.264 | HEVC | Notes |
|---|---|---|---|
| NVIDIA | `h264_nvenc` | `hevc_nvenc` | Also `av1_nvenc` on newer cards |
| Intel (integrated) | `h264_qsv` | `hevc_qsv` | Needs the Intel driver; `libvpl`/`oneVPL` in newer builds |
| AMD | `h264_amf` | `hevc_amf` | Needs the AMD driver; `amfrt64.dll` |
| Any | `libx264` | `libx265` | Portable fallback |

**There is no VideoToolbox equivalent on Windows.** The closest is
Media Foundation (`h264_mf`), which is available everywhere but is lower
quality and less flexible. Prefer the vendor encoders.

**Detection order:** NVENC → QSV → AMF → `libx264`. Probe at startup rather
than guessing, and fall back cleanly if a hardware encoder fails at runtime
(a driver update can remove NVENC support mid-session).

**FFmpeg build caveat:** NVENC support in a *container* requires the NVIDIA
Container Toolkit to inject the driver libraries. This is one more reason to
run natively on Windows.

### 4.4 Process management on Windows

Windows has no process groups in the POSIX sense, so killing an ffmpeg
process tree needs care:

- `Process.Kill()` on Windows terminates the process but **not its children**.
- ffmpeg does not usually spawn children, so this is mostly a non-issue —
  but the implementation must not assume POSIX semantics.
- Use `taskkill /T /F /PID <pid>` as a fallback to kill the tree.
- Always `Wait()` on the process to reap it. On Windows a killed process
  lingers as a zombie handle until waited.

---

## 5. Paths and the filesystem

Windows path handling differs enough to matter:

| Concern | Handling |
|---|---|
| Separators | Both `\` and `/` are valid. Use `filepath.Clean` and normalise to the OS separator. |
| Drive letters | `D:\Movies\film.mkv` — absolute, not UNC. |
| UNC paths | `\\NAS\share\film.mkv` — valid, and common for a media library on a NAS. Must be supported. |
| Reserved names | `CON`, `PRN`, `AUX`, `NUL`, `COM1`–`COM9`, `LPT1`–`LPT9` cannot be used as filenames. |
| Illegal characters | `< > : " / \ | ? *` are illegal in filenames. |
| Long paths | MAX_PATH is 260 unless long-path support is enabled. StreamingCast should support long paths in the URL path segment, and may need the `\\?\` prefix when opening a local file. |
| Case sensitivity | The filesystem is case-insensitive, but `ffprobe` output and HTTP URLs are case-sensitive. Keep the original case in URLs. |
| Reserved device names in URLs | A file named `CON` cannot be served — reject it at registration time with a clear message. |

**The media server's URL must be percent-encoded.** A filename with a space,
a `#`, or a `?` will break the URL unless encoded. Windows makes this more
likely because many filenames contain characters that are unusual on
Unix.

**The URL path segment must be an opaque ID, not the filename.** The
architecture already specifies this: `/m/<session-token>/<resource-id>`. That
is the right design and it sidesteps every Windows path problem at once. Do
not put filenames in URLs.

---

## 6. File locking — a common Windows failure

Windows locks files that another process has open without
`FILE_SHARE_DELETE` / `FILE_SHARE_READ` in the sharing mode. The practical
effect:

> **"The process cannot access the file because it is being used by another
> process."**

This happens when:
- The file is open in a media player (VLC, MPC, Netflix-style remuxing tools).
- It is being downloaded by a browser or torrent client.
- Another process holds it exclusively.

**Handling:**

1. When opening a source file fails with a sharing violation, report it
   clearly: *"This file is open in another program. Close it and try
   again."* — not a generic I/O error.
2. **ffprobe** will fail the same way. A probe failure must be distinguished
   from a parse failure.
3. **Transcoding** holds the file open for the duration, so the transcode
   itself can fail mid-run if another program grabs it.
4. A practical mitigation for the *probe* stage: copy the file to a temp
   location? No — that defeats the streaming model and wastes disk. The right
   answer is a clear error message.

**Do not** hold the source file open for the whole session. Open it, read the
range, close it. That reduces the window during which another program is
blocked — and it means StreamCast is not the thing preventing the user from
deleting the file.

---

## 7. Running as a service

StreamCast should be able to run without a logged-in user, so it can start at
boot.

| Mechanism | Notes |
|---|---|
| **Windows Service** via `golang.org/x/sys/windows/svc` | The native way. StreamCast should support being hosted as a service: no console window, a service control handler, and clean start/stop. |
| **Task Scheduler** — "Run at startup" | Simpler, and it works with an interactive session. Recommended for v1 if the Service integration is deferred. |
| **NSSM** or `sc.exe` wrapping | Works but adds a third-party dependency. |

**Service-mode considerations:**

- The service runs as `LocalSystem` by default, which has a **different
  network identity**. Some routers and firewalls treat it differently.
  Running as a local user account with the "Log on as a service" right is
  usually better.
- The SSDP socket and the media server both need the LAN interface, which a
  service sees normally.
- The web UI binds to `127.0.0.1` by default, so a service-hosted instance is
  not reachable from a phone unless `lan_access` is enabled.

---

## 8. Windows-specific configuration

```yaml
# %APPDATA%\StreamCast\config.yaml
media:
  roots:
    - "D:\\Movies"
    - "D:\\Series"
    - "\\\\NAS\\media"       # UNC path
  exclude:
    - "**/.*"
    - "**/*.sample.*"

network:
  interface: auto           # or a specific adapter, e.g. "Ethernet"
  port: 19100
  discovery_interval: 30s
  ssdp_mx: 3

transcode:
  enabled: true
  video_encoder: auto       # auto | nvenc | qsv | amf | libx264 | libx265
  audio_encoder: auto
  cache:
    dir: "C:\\Users\\<user>\\AppData\\Local\\StreamCast\\cache"
    max_size: 20GB

ui:
  bind: 127.0.0.1
  lan_access: false

log:
  level: info
  file: ""                  # empty = stderr only
```

**YAML quoting:** Windows paths contain backslashes, which YAML treats as
escape characters. A path like `D:\Movies` in an unquoted YAML scalar becomes
`D:Movies`. **Always quote Windows paths in YAML**, and use forward slashes
(`D:/Movies`) where possible — Go's `filepath` accepts them on Windows and
they need no escaping.

The config loader should **normalise and validate** paths at startup and warn
about unquoted-looking paths that lost their backslashes.

---

## 9. The Windows setup checklist

StreamCast should ship a `streamcast doctor` command (modelled on
`ffmpeg`'s and `fluxcast`'s preflight) that checks all of this and prints a
paste-ready report.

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

**Checks:**

| Check | Why it matters |
|---|---|
| `ffmpeg` / `ffprobe` present and runnable | Without them, transcoding is unavailable |
| Available encoders listed | Tells the user what they get |
| Network profile (Private vs Public) | Public blocks the media server |
| Whether UDP 1900 is held by another process | The SSDP service conflict |
| Whether a firewall rule exists for the media port | The #1 "it won't play" cause |
| Whether the advertised host address is correct | Multi-homed machines |
| Whether the media server answers on the LAN address | Not just loopback |

**A self-test that proves LAN reachability** is the single most valuable
check: it can ask the user to open a URL from a phone on the same Wi-Fi and
confirm it loads. That distinguishes "the app is broken" from "the firewall
is blocking it" in one step.

---

## 10. Summary of changes to the rest of the spec

| Document | Change |
|---|---|
| [`ARCHITECTURE.md`](ARCHITECTURE.md) | Windows as the primary target; service mode; `SO_REUSEADDR` requirement |
| [`PROTOCOLS.md`](PROTOCOLS.md) | Windows multicast semantics; the SSDP Discovery service conflict |
| [`TRANSCODE.md`](TRANSCODE.md) | NVENC / QSV / AMF instead of VideoToolbox; Windows process management |
| [`API.md`](API.md) | Windows paths in config; `streamcast doctor`; service mode |
| [`SECURITY.md`](SECURITY.md) | Windows firewall and service-account considerations |
| [`ROADMAP.md`](ROADMAP.md) | A Windows-specific Phase 1 slice and a service-mode slice |
| [`DECISIONS.md`](DECISIONS.md) | ADR for the Windows host, ADR for native-over-Docker |
