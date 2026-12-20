# StreamCast — Landscape & Differentiation

What already exists, what it does well, what it leaves open, and where
StreamCast's position is defensible.

All licences verified against the GitHub REST API
(`/repos/{owner}/{repo}` → `license.spdx_id`) unless noted. Languages and
star counts are as of December 2026.

---

## 1. Why this project exists

The market has capable tools. What it lacks is **one permissive, video-first,
Mac-native sender with tested Samsung and LG support**.

The closest candidates:

| Project | Licence | Language | What it is | Why it is not StreamCast |
|---|---|---|---|---|
| [`anycast`](https://github.com/nmbrthirteen/anycast) | MIT | Swift | macOS app, DLNA + mirroring | **26 commits.** Requires macOS 26 + Apple silicon, not notarised, and is *"tested on a Hisense TV with AnyView Cast"* — no Samsung or LG validation. No Chromecast, no AirPlay, no subtitles strategy, no prompt handling. |
| [`go2tv`](https://github.com/alexballas/go2tv) | MIT | Go | The feature benchmark: DLNA + Cast, three UIs, playlists, subtitles, burn-in | Not macOS-native (Go + Fyne). Its Chromecast path depends on a **closed hosted receiver** at `cast-receiver.go2tv.app` that is not in the repo — a supply-chain and offline-story problem. No AirPlay, no vendor quirk handling, ignores IPv6 description URLs. |
| [`castor`](https://github.com/stupside/castor) | MIT | Go | 2.5k+ stars; web-video scraper | A **scraper**, not a local-file caster. Needs headless Chrome on PATH, scrapes pages, refuses DRM, carries ToS/legal exposure. |
| [`dapple`](https://github.com/AlexArtaud-Dev/dapple) | MIT | Rust | The protocol purist: Cast + DLNA + AirPlay, 3-tier transcode | *"Tested against protocol simulators; real devices vary."* **IPv4 only.** No GUI. External subtitles only — no MKV extraction, no burn-in. |
| [`castig`](https://github.com/arrufat/castig) | MIT | **Zig** | The honest DLNA documenter | 2 stars, ~1 month of history. Video is **never** transcoded, so a 10-bit HEVC file simply fails on a device that can't decode it. No macOS integration. |
| [`nullplayer`](https://github.com/ad-repo/nullplayer) | **GPL-3.0-only** | Swift | macOS-native, DLNA + Cast + AirPlay + Sonos | **Copyleft** — unusable as a code source for an MIT project. Also a skinnable audio player first; video casting is a side feature. |
| [`vuio`](https://github.com/vuiodev/vuio) | MIT / Apache-2.0 | Rust | Full media *server* with Cast + AirPlay | Different product shape: indexes folders into SQLite, a server not a sender. |
| [`fluxcast`](https://github.com/IlyaP358/fluxcast) | GPL-3.0 | Python | Screen caster (Miracast/WFD) | Linux-only, copyleft, and a **screen** caster. Its README is nonetheless the best open document on LG/Samsung network behaviour — read it as evidence, not as code. |
| [`media-cast`](https://github.com/michelsalib/media-cast) | **None** | TypeScript | Best desktop UX shape (drag-and-drop) | **No licence at all** — all rights reserved. Electron, ~100 MB, no CLI. Its UX is the template to beat; its *"burn-in fallback for TVs that ignore sidecar subs"* is a real-world lesson worth adopting. |

**The gap:** nobody in the MIT/Apache space is a macOS-native, GUI,
video-file-first, DLNA-first tool with tested Samsung + LG support.

---

## 2. Protocol-coverage matrix

| Project | Lang | Licence | DLNA | Cast | AirPlay | Miracast | DIAL | Roku | GUI | Transcode |
|---|---|---|---|---|---|---|---|---|---|---|
| go2tv | Go | MIT | ✅ | ✅ | — | — | — | — | ✅ | ✅ |
| castig | Zig | MIT | ✅ | ✅ | — | — | — | — | ✅ | audio only |
| dapple | Rust | MIT | ✅ | ✅ | ✅ | — | plan | plan | — | ✅ |
| castor | Go | MIT | ✅ | exp | — | — | — | exp | TUI | ✅ |
| media-cast | TS | **none** | ✅ | ✅ | — | — | — | — | ✅ | ✅ |
| anycast | Swift | MIT | ✅ | — | — | — | — | — | ✅ | ✅ |
| nullplayer | Swift | **GPL-3.0** | ✅ | ✅ | ✅ | — | — | — | ✅ | partial |
| fluxcast | Python | GPL-3.0 | fallback | exp | — | ✅ | — | — | tray | ✅ |
| vuio | Rust | MIT/Apache | server | ✅ | ✅ | — | — | — | web | remux |
| **StreamCast** | **TBD** | **MIT** | **✅** | **✅** | **✅** | — | — | — | **✅** | **✅** |

---

## 3. Licensing constraints on the ecosystem

This matters for what we may read, copy, or link.

| Project | Licence | Can we use its code? |
|---|---|---|
| Jellyfin | GPL-2.0 | No — reference only |
| Kodi | GPL-2.0 | No — reference only |
| VLC | GPL-2.0 | No — but its `dlna_write_protocol_info` is the best public reference for `protocolInfo` construction |
| Plex | **Proprietary** | No — competitor, not a dependency |
| BubbleUPnP | **Proprietary / freemium** | No — but see below |
| nullplayer | GPL-3.0-only | No |
| go2tv, dapple, castig, castor, anycast, vuio | MIT | Yes |
| `xchwarze/samsung-tv-ws-api` | LGPL-3.0 | Dynamically linked / separate process only |
| Universal Media Server | GPL-2.0 | Facts only — its `renderers/*.conf` files are the best open device-profile database |

**BubbleUPnP is not a licensing risk.** It is proprietary, but it is also just
another UPnP MediaRenderer on the LAN. StreamCast discovers it over SSDP and
pushes to it with plain AVTransport SOAP. Implementing an open protocol
carries no obligation. The only things to avoid are copying its UI, using its
trademarks, and reverse-engineering its binary — none of which are necessary.

**Consequence for StreamCast (ADR-012):** the core stays MIT, every dependency
must be MIT/BSD/Apache-2.0/ISC, and copyleft projects are read for *protocol
facts* only. That is a clean position, and it is also a differentiator: unlike
`nullplayer`, the core can never be relicensed away from MIT.

---

## 4. The six defensible positions

### 4.1 macOS-native, permissive, video-first

No MIT/Apache project today is a native macOS app whose *primary* job is
pushing a local video file to a TV. `anycast` is closest but is 26 commits
old, macOS-26-only, un-notarised, and validated on one Hisense.

### 4.2 Samsung + LG as first-class, tested targets

Everyone else is "generic DLNA" with a device-report thread. Nobody publishes
a maintained Samsung-9197 / LG-DMRplus profile set with documented quirks.
StreamCast's `DEVICE-COMPATIBILITY.md` is that corpus, and it should keep
growing.

### 4.3 Prompt-aware transport sequencing

Only `castig` even mentions the on-screen "allow" prompt. The correct
implementation — `SetAVTransportURI` → poll `GetTransportInfo` with a 40–60 s
budget → `Play` **once** → watch the media server for the TV's first request
— is a real, documented, unclaimed win. See [ADR-016](DECISIONS.md#adr-016-send-stop-before-every-setavtransporturi)
and [ADR-017](DECISIONS.md#adr-017-discover-by-listening-for-notify-not-only-by-probing).

### 4.4 A correct codec-decision model

`dapple`'s three tiers (as-stored → repackage → convert) plus per-vendor
overrides is the right architecture; nobody has combined it with a real device
corpus, the "never re-encode video needlessly" rule, and a conservative
default for ambiguous capabilities like DTS.

### 4.5 A defensible licence and an offline story

No hosted receivers (`go2tv`'s closed `cast-receiver.go2tv.app` is a
liability), no scraping (`castor`'s ToS exposure), no GPL contamination
(`nullplayer`, Jellyfin, Kodi, VLC).

### 4.6 IPv6 handled deliberately

`dapple` is IPv4-only, `go2tv` ignores IPv6 description URLs, and
Home Assistant's `async_upnp_client` has a documented history of IPv6
link-local breakage that silently rewrote working IPv4 devices to unusable
IPv6 addresses. A project that **explicitly** handles IPv6 — or explicitly and
loudly declines it — is differentiated. StreamCast declines it, on the record
([ADR-015](DECISIONS.md#adr-015-ipv4-only-for-discovery-and-media-urls)).

---

## 5. What to borrow conceptually (not code)

| From | What |
|---|---|
| `castig` | The honest account of DLNA's structural limits: no push events so 1 Hz polling, no speed control, no subtitle-track verb, subtitles must be side-loaded four ways because there is no standard. |
| `dapple` | The three-tier transcode decision model; the random-128-bit-path media server; the "locator" concept (`http://ip:9197/dmr` as a device address that works without multicast); the `relay` mode for multicast-blocked networks. |
| `go2tv` | The defensive discovery posture — only fetch DLNA descriptions from private-network addresses that answered discovery themselves. |
| `media-cast` | The desktop UX shape (drag the video, drag the subs, press play) and the burn-in fallback for TVs that ignore sidecar subs. |
| `Renderctl` | Probing AVTransport endpoints directly so discovery works when SSDP fails; the explicit "Samsung STOP-before-play" quirk handling. |
| `astryx` / UMS `renderers/*.conf` | The device-profile data (facts only — UMS is GPL-2.0). |
| `fluxcast` | The best open evidence on LG/Samsung network behaviour, and the idea of a `--doctor` preflight. |

---

## 6. What we deliberately do not compete on

| Area | Who owns it |
|---|---|
| Media-server features (library DB, metadata, artwork, users) | Jellyfin, Plex |
| Screen mirroring / WFD | fluxcast, anycast |
| A skinnable audio player | nullplayer |
| Web-video scraping | castor |
| The reference DLNA server implementation | UMS, Kodi, VLC |

StreamCast is a **sender**. It hands a file to a TV and controls it. Being
excellent at that narrow thing — and being excellent at the parts that are
actually hard, namely protocol quirks, codec negotiation, and hardware
transcoding — is the whole proposition.

---

## 7. Watch list

Things that could change the landscape:

| Watch | Why |
|---|---|
| `anycast` gaining real Samsung/LG testing | It is the closest competitor; maturity is its only weakness. |
| `go2tv` open-sourcing its Chromecast receiver | Removes a differentiator, though it also validates the approach. |
| Apple shipping AirPlay video to more TVs | Would make the AirPlay adapter more valuable than the DLNA one. |
| Samsung restoring Chromecast more broadly | Would shift the Cast adapter's priority upward. |
| A major TV vendor shipping a new casting protocol | Would need a new adapter — which is exactly why the `ProtocolAdapter` seam exists. |
