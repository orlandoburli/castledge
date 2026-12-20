# StreamCast — Protocol Reference

Technical notes on the wire formats StreamCast implements. Written from the
protocol specifications and observed device behaviour.

---

## 1. The core model: the TV pulls

Every protocol here shares one property:

> The renderer is told a **URL**. It then fetches the bytes itself.

There is no push path. StreamCast must therefore always be running and
reachable from the TV's network when playback is active. This drives three
consequences:

1. A media server must exist for the duration of the session.
2. The server must be bound to an address the TV can route to.
3. The URL must remain valid for as long as the TV is playing.

---

## 2. DLNA / UPnP AV (UPnP AV 1.0)

The baseline protocol. Supported by Samsung Tizen TVs from 2015 and LG webOS
TVs from 2014.

### 2.1 Discovery — SSDP

**Transport:** UDP, multicast to `239.255.255.250:1900`.

**Request:**

```http
M-SEARCH * HTTP/1.1
HOST: 239.255.255.250:1900
MAN: "ssdp:discover"
MX: 3
ST: urn:schemas-upnp-org:device:MediaRenderer:1
```

**Search targets to send** (one M-SEARCH each, or `ssdp:all` and filter):

| ST | Purpose |
|---|---|
| `urn:schemas-upnp-org:device:MediaRenderer:1` | Renderers only — what we want |
| `upnp:rootdevice` | Root devices (broader, noisier) |
| `ssdp:all` | Everything; useful for diagnostics |

**Response:**

```http
HTTP/1.1 200 OK
CACHE-CONTROL: max-age=1800
LOCATION: http://192.168.1.50:8200/rootDesc.xml
SERVER: Samsung/1.0 (Linux/3.0)
ST: urn:schemas-upnp-org:device:MediaRenderer:1
USN: uuid:xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx::urn:schemas-upnp-org:device:MediaRenderer:1
```

`LOCATION` is then fetched over HTTP to get the device description XML.

**Implementation notes:**

- `MX` is the maximum wait in seconds; the device may respond at any point
  within it. Use `MX: 2`–`3` for responsiveness, and randomise it slightly to
  avoid synchronised floods.
- Responses come from the device's **unicast** address, not the multicast
  group. A firewall that drops unicast replies to a multicast source will
  silently break discovery.
- Deduplicate by `USN`, not by IP. With `ssdp:all`, one physical device
  yields many entries — group by the UUID prefix before `::`.
- Also listen for unsolicited `NOTIFY` messages (`NTS: ssdp:alive` /
  `ssdp:byebye`), which devices emit on join/leave. This is a better discovery
  signal than polling, but not all TVs emit it.

#### 2.1.1 Samsung TVs do not answer M-SEARCH — listen for NOTIFY

This is not an edge case. It is the normal behaviour of Samsung TVs.

> "A quick Wireshark trace showed however that **Samsung does not respond to
> the Discovery request**. Fortunately, they broadcast the Notify message when
> you power on the TV ('alive' Notify), and send a 'byebye' Notify when you
> power off. The Notify message is also broadcast at regular intervals (every
> few minutes)."
> — [`pkapteijn/samsungtv-rc`](https://github.com/pkapteijn/samsungtv-rc)

OpenHAB's Samsung binding carries the same warning, and notes that routers
and switches "will eventually start filtering out multicast traffic, leading
to unreliable behaviour".

**Consequence for StreamCast:** passive NOTIFY listening is **not** an
optimisation — it is the primary discovery mechanism for Samsung. M-SEARCH
must still be sent (it works for LG and other brands), but a discovery cycle
that only probes will find no Samsung TVs.

**Required implementation:**

1. Bind UDP 1900 and join `239.255.255.250:1900` **per local interface**.
   Use `setMulticastInterface()` on each; do not bind `0.0.0.0` and hope.
2. Continuously collect `ssdp:alive` NOTIFY advertisements and cache
   `LOCATION` by USN. Honour `ssdp:byebye` to mark a device gone.
3. Send M-SEARCH with several ST values (below) as a supplement.
4. **Never swallow the socket setup error.** Assert at startup that the
   socket is bound and the group joined. A silent discovery failure is the
   single most likely "it just doesn't work" bug — see the rclone regression
   in §2.1.4.

##### Platform notes

**Windows.** Set `SO_REUSEADDR` before `bind()` and bind to the **specific
interface address**, not the wildcard. Windows delivers a multicast datagram
to *every* socket bound to the group and port on that interface, so
`SO_REUSEADDR` is what allows a second listener to coexist.

**Windows — the SSDP Discovery Service.** Windows ships a service that binds
UDP 1900 and **drains** the NOTIFY messages:

> "Windows already runs its own SSDP Discovery service. This service 'drains'
> all the Notify messages and therefore you will never see the message in
> your own discovery service."
> — [`pkapteijn/samsungtv-rc`](https://github.com/pkapteijn/samsungtv-rc)

Since NOTIFY is the primary discovery path for Samsung, this service must be
detected and reported. StreamCast checks at startup whether UDP 1900 is held
by another process and, if so, prints the exact remediation:

```powershell
Stop-Service -Name SSDPDiscovery
Set-Service -Name SSDPDiscovery -StartupType Manual
```

It must **not** require administrator rights for normal operation — this is a
one-time setup step reported by `streamcast doctor`.

**Linux.** Only one socket per (group, port) receives each datagram, so a
second listener needs `SO_REUSEPORT`. **macOS** likewise.

#### 2.1.2 Search targets

```text
ssdp:all
upnp:rootdevice
urn:schemas-upnp-org:device:MediaRenderer:1
urn:schemas-upnp-org:service:AVTransport:1
```

Plus vendor-specific targets, which are where the value is:

| ST | Device |
|---|---|
| `urn:lge-com:service:webos-second-screen:1` | LG webOS |
| `urn:samsung.com:service:MultiScreenService:1` | Samsung Smart View |
| `urn:samsung.com:device:RemoteControlReceiver:1` | Samsung remote |
| `urn:roku-com:service:ecp:1` | Roku |
| `urn:dial-multiscreen-org:service:dial:1` | DIAL / Chromecast |

Send the probe **more than once** (e.g. at 0 ms, 500 ms, 1500 ms) — this
materially improves the hit rate on lossy or mesh Wi-Fi. A
`255.255.255.255` broadcast fallback helps on routers that drop multicast.

#### 2.1.3 Fallbacks when multicast fails

In order of preference:

1. **Passive NOTIFY listening** (above). Free — you are already on the bus.
2. **Manual / locator entry by URL.** Accept `http://192.168.1.20:9197/dmr` or
   any description URL. Every mature project does this: `dapple` accepts a
   renderer's description URL as a "locator"; `castig` accepts an IP,
   `ip:port`, a description URL, or part of a name; `go2tv` has
   `-relaxed-discovery` and honours `-t <url>`.
3. **Probe the AVTransport endpoint directly.** Send a SOAP
   `GetTransportInfo` to a guessed control URL. `Renderctl` does exactly this
   and reports that it "works even when SSDP fails".
4. **Port scan a known subnet** for Samsung DMR (9197), Samsung REST (8001),
   or LG SSAP (3001). Slow — do it only on user request, and rate-limit it.
5. **Wake the TV first** (Wake-on-LAN), then wait for the NOTIFY broadcast.
   Note that many models stop answering SSDP in standby while still listening
   for WoL, so an empty discovery result does not mean unreachable.

#### 2.1.4 Two traps to avoid

**The rclone regression (2026).** rclone `serve dlna` v1.76.0 stopped binding
UDP 1900 entirely after upgrading `github.com/anacrolix/dms`, and joined no
multicast group — discovery silently died while the log still said *"Started
SSDP on eth0"*. Reproduced on **macOS** as well as Linux. The cause was a
swallowed socket-creation error. Lesson: never swallow the SSDP socket-setup
error, and assert at startup that you are actually bound to 1900.

**Windows consumes NOTIFY.** The Windows SSDP Discovery service drains
NOTIFY messages, so a naive listener on Windows sees nothing. (On macOS this
does not apply, but macOS 15+ does have a local-network permission prompt
that must be handled.)

#### 2.1.5 A note on same-subnet requirements

Samsung TVs reject connections from other subnets and VLANs entirely. This is
not fixable by relaying SSDP. For a Mac → TV product on a home network this
is normally fine, but it is worth documenting in the README.

### 2.2 Device description

```xml
<root xmlns="urn:schemas-upnp-org:device-1-0">
  <specVersion><major>1</major><minor>0</minor></specVersion>
  <device>
    <deviceType>urn:schemas-upnp-org:device:MediaRenderer:1</deviceType>
    <friendlyName>[TV] Living Room</friendlyName>
    <manufacturer>Samsung Electronics</manufacturer>
    <modelName>QN90B</modelName>
    <modelNumber>QN90B</modelNumber>
    <UDN>uuid:8c8f9c52-...</UDN>
    <dlna:X_DLNADOC xmlns:dlna="urn:schemas-dlna-org:device-1-0">DMR-1.50</dlna:X_DLNADOC>
    <serviceList>
      <service>
        <serviceType>urn:schemas-upnp-org:service:AVTransport:1</serviceType>
        <serviceId>urn:upnp-org:serviceId:AVTransport</serviceId>
        <SCPDURL>/AVTransport/AVTransport.xml</SCPDURL>
        <controlURL>/AVTransport/Control</controlURL>
        <eventSubURL>/AVTransport/Event</eventSubURL>
      </service>
      <!-- RenderingControl, ConnectionManager -->
    </serviceList>
  </device>
</root>
```

Extract `UDN` (the stable device identity), the friendly name, manufacturer,
model, and the control/event URLs for each service.

### 2.3 AVTransport actions

Control URL, typically `http://<tv-ip>:<port>/AVTransport/Control`. All calls
are SOAP 1.1 POSTs.

```http
POST /AVTransport/Control HTTP/1.1
Content-Type: text/xml; charset="utf-8"
SOAPAction: "urn:schemas-upnp-org:service:AVTransport:1#SetAVTransportURI"

<?xml version="1.0"?>
<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"
            s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/">
  <s:Body>
    <u:SetAVTransportURI xmlns:u="urn:schemas-upnp-org:service:AVTransport:1">
      <InstanceID>0</InstanceID>
      <CurrentURI>http://192.168.1.10:PORT/session/file</CurrentURI>
      <CurrentURIMetaData>...escaped DIDL-Lite...</CurrentURIMetaData>
    </u:SetAVTransportURI>
  </s:Body>
</s:Envelope>
```

**Actions StreamCast uses:**

| Action | Arguments | Notes |
|---|---|---|
| `SetAVTransportURI` | `InstanceID=0`, `CurrentURI`, `CurrentURIMetaData` | Load media |
| `Play` | `InstanceID=0`, `Speed=1` | Start |
| `Pause` | `InstanceID=0` | |
| `Stop` | `InstanceID=0` | |
| `Seek` | `InstanceID=0`, `Unit` (`REL_TIME`/`ABS_TIME`/`BYTE`), `Target` | |
| `GetPositionInfo` | `InstanceID=0` | Returns `RelTime`, `AbsTime`, `TrackDuration` |
| `GetTransportInfo` | `InstanceID=0` | Returns `CurrentTransportState` |
| `GetCurrentTransportActions` | `InstanceID=0` | Which actions this renderer actually supports |
| `GetProtocolInfo` | — (on ConnectionManager) | Returns `Source` and `Sink` |
| `GetVolume` / `SetVolume` / `SetMute` | (on RenderingControl) | `InstanceID=0` |

**Transport states:** `STOPPED`, `PLAYING`, `PAUSED`, `TRANSITIONING`,
`NO_MEDIA_PRESENT`.

### 2.4 DIDL-Lite metadata

The `CurrentURIMetaData` argument is a DIDL-Lite XML document. It must be
**XML-escaped** when embedded in the SOAP body.

```xml
<DIDL-Lite xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/"
           xmlns:dc="http://purl.org/dc/elements/1.1/"
           xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/">
  <item id="0" parentID="0" restricted="1">
    <dc:title>Film Name</dc:title>
    <upnp:class>object.item.videoItem.movie</upnp:class>
    <res protocolInfo="http-get:*:video/mp4:DLNA.ORG_PN=AVC_MP4_BL_CIF15_AAC_520;DLNA.ORG_OP=01;DLNA.ORG_CI=0;DLNA.ORG_FLAGS=01700000000000000000000000000000"
         duration="0:02:00:00.000"
         size="1073741824"
         resolution="1920x1080">http://192.168.1.10:PORT/session/file</res>
  </item>
</DIDL-Lite>
```

**Important:** `id` and `parentID` are required attributes on `<item>`.

**Subtitles are advertised with a second `<res>` element:**

```xml
<res protocolInfo="http-get:*:text/srt:*">http://192.168.1.10:PORT/m/tok/sub</res>
```

Some renderers want `application/x-srt` instead of `text/srt` — try both.

**Samsung's non-standard extension** goes inside the `<item>` and requires
the `sec` namespace on the root element:

```xml
<DIDL-Lite xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/"
           xmlns:sec="http://www.sec.co.kr/">
  ...
  <sec:CaptionInfoEx sec:type="srt"
                     protocolInfo="http-get:*:application/x-srt:*">
    http://192.168.1.10:PORT/m/tok/sub
  </sec:CaptionInfoEx>
```

See [`SUBTITLES.md`](SUBTITLES.md) for the full delivery story, including the
HTTP response requirements that decide whether the TV fetches the file at
all.

### 2.5 protocolInfo and the DLNA fields

The fourth field of `protocolInfo` carries the DLNA extensions:

```
http-get:*:video/mp4:DLNA.ORG_PN=AVC_MP4_BL_CIF15_AAC_520;DLNA.ORG_OP=01;DLNA.ORG_CI=0;DLNA.ORG_FLAGS=01700000000000000000000000000000
```

| Field | Meaning | Notes |
|---|---|---|
| `DLNA.ORG_PN` | DLNA profile name | Declares a specific conformance profile. **Omit it** unless you actually validate against the profile — a wrong PN makes strict renderers reject the stream. |
| `DLNA.ORG_OP` | Operation flags, 2 hex digits | `00` = no seek, `01` = byte-range seek, `10` = time seek, `11` = both. Declare only what you actually support. |
| `DLNA.ORG_CI` | Conversion indicator | `0` = native, `1` = transcoded. |
| `DLNA.ORG_FLAGS` | 32-char binary bitmask | See below. |

**`DLNA.ORG_FLAGS` bits** (per DLNA Guidelines Vol. 1, Table 4-129):

| Bit | Meaning |
|---|---|
| 31 | Sender paced |
| 30 | Time-based seek supported |
| 29 | Byte-based seek supported |
| 28 | Playcontainer supported |
| 27 | `s0` increasing supported |
| 26 | `sN` increasing supported |
| 25 | RTSP pause supported |
| 24 | Streaming transfer mode supported |
| 23 | Interactive transfer mode supported |
| 22 | Background transfer mode supported |
| 21 | Connection stalling supported |
| 20 | DLNA v1.5 supported |

Two commonly used values:

- **File / static:** `01300000000000000000000000000000`
  (streaming + connection stalling + DLNA 1.5)
- **Live / streaming:** `8D300000000000000000000000000000`
  (sender paced + `s0`/`sN` + streaming + stalling + DLNA 1.5)

**Guidance:** if the server supports HTTP Range and will serve bytes, use
`DLNA.ORG_OP=01` and the byte-based-seek flag. If it does not implement
`TimeSeekRange.dlna.org`, do **not** claim `10`/`11` — declaring a capability
you lack makes the TV's progress bar behave worse, not better.

### 2.6 HTTP response headers

The media server must return:

```http
HTTP/1.1 200 OK
Content-Type: video/mp4
Content-Length: 1073741824
Accept-Ranges: bytes
transferMode.dlna.org: Streaming
contentFeatures.dlna.org: DLNA.ORG_PN=AVC_MP4_BL_CIF15_AAC_520;DLNA.ORG_OP=01;DLNA.ORG_CI=0;DLNA.ORG_FLAGS=01300000000000000000000000000000
```

Plus, when a sidecar subtitle is attached:

```http
CaptionInfo.sec: ServiceName=Samsung;ServiceType=Sec;Name=English;Type=Subtitle
```

**For a subtitle response, `Content-Length` must be correct and non-zero, and
the response must not be chunked.** Some Samsung firmware mis-parses chunked
subtitle responses, and a zero length makes the TV reject the file. Some
renderers also branch on the request's `User-Agent` containing `SEC_`.
Details in [`SUBTITLES.md` §3.4](SUBTITLES.md#34-the-critical-detail-the-http-request-must-look-right).

Some renderers require `HEAD` to succeed before they will accept
`SetAVTransportURI`; without it, Samsung returns **716 Resource not found**.

### 2.7 The compatibility fallback chain

Renderers vary in strictness. The robust sequence for `SetAVTransportURI` is:

1. DIDL-Lite with a specific `protocolInfo` profile.
2. DIDL-Lite with a generic `http-get:*:video/mpeg:*` profile — accepted by far
   more renderers than a profile they never listed.
3. Empty metadata.

After each attempt, verify playback actually started (poll `GetTransportInfo`
for `PLAYING`, or watch for the HTTP client beginning to fetch). If the
renderer ignored the first `Play`, send `Play` again.

**Do not treat "no error" as "playing."** Many renderers accept the SOAP call
and then do nothing.

### 2.7.1 Always send `Stop` before `SetAVTransportURI`

This is the single most important DLNA sender rule, and it is easy to get
wrong.

The UPnP AVTransport:1 spec (§2.4.2) allows `SetAVTransportURI` only when
the transport is in `STOPPED` or `NO_MEDIA_PRESENT`. A renderer that is in
any other state answers with **error 705 "Transport is locked"** — and that
lock can be **permanent**.

The trigger is mundane: the user stops playback with the **TV's own remote**
rather than through the sender. The renderer internally reports
`TransportState=PLAYING` while its player is closed, so the transport stays
locked, and every subsequent cast fails instantly — regardless of file, codec,
or network path.

> "PlayToController never sends a `Stop` action to the renderer before calling
> `SetAVTransportURI`." — root cause of a permanent-failure bug in Jellyfin's
> DLNA plugin, [jellyfin-plugin-dlna#220](https://github.com/jellyfin/jellyfin-plugin-dlna/issues/220)

That report also *ruled out* the usual suspects: codec and container,
`DLNA.ORG_PN`, IPv4 vs IPv6 stream URL, and the DLNA device profile. The only
remaining cause was the missing `Stop`.

**The fix is standard defensive play** — VLC and Windows Media Player both
do it:

```
Stop  →  SetAVTransportURI  →  Play
```

Send `Stop` first, **tolerating a SOAP fault** (`Stop` on an idle transport
may legitimately fault, and that is benign), then proceed.

**On 705 specifically:** send `Stop` and retry once. If it persists, surface a
clear message — *"the TV's DLNA player is stuck; exit the TV's media player or
restart the TV"* — rather than retrying blindly.

### 2.8 Error codes

| Code | Meaning | Response |
|---|---|---|
| 701 | Transition not available | The requested state change is illegal in the current state. On `Seek`, means seek is not supported in this mode — degrade, don't error. |
| 702 | No contents | |
| 703 | Read error | |
| 704 | Format not supported for playback | The renderer refused the media. Trigger a different `DeliveryPlan`. |
| 705 | Transport locked | The transport is busy — commonly, Samsung is probing the media URL and has not finished. **Retry with a bounded backoff** (e.g. 5 attempts × 300 ms). |
| 706 | Write error | |
| 711 | Illegal seek target | The offset is out of range. |
| 714 | Illegal seek target | |
| 716 | Resource not found | The renderer could not fetch the URL. Check the HTTP server, the HEAD handler, and the advertised IP. |

### 2.9 GENA events (optional)

Subscribing to the AVTransport event URL gives `LastChange` notifications with
transport state and position, avoiding polling.

```http
SUBSCRIBE /AVTransport/Event HTTP/1.1
HOST: <tv>:<port>
CALLBACK: <http://<host>:<port>/notify>
NT: upnp:event
TIMEOUT: Second-300
```

`LastChange` payloads are XML with `TransportState` and `CurrentTrackDuration`
/ `CurrentRelativeTime`.

Support varies. Poll at 2 s as the baseline; upgrade to GENA when it works.

### 2.10 The "allow connection?" prompt

Some Samsung and LG renderers show an on-screen prompt asking the user to
approve the sender.

**First, a distinction that matters.** There are two different Samsung
prompts, and they gate different things:

| Prompt | Gates | Ports |
|---|---|---|
| "Allow this device to connect?" | The **remote-control** WebSocket, not DLNA | 8001 (HTTP), 8002 (WSS) |
| "A new device has been detected…" (during a push) | **DLNA playback** | — |

Only the second concerns StreamCast. The remote-control prompt belongs to the
optional Samsung remote adapter, not the DLNA sender.

**Protocol-level behaviour — there is no pairing step.** UPnP AV has no
concept of user authorisation. There is no handshake, no token, and no error
code for this. What actually happens:

1. `SetAVTransportURI` **succeeds** (HTTP 200, no fault) whether or not the
   prompt is showing. The TV has accepted the URI.
2. The transport stays in **`NO_MEDIA_PRESENT`** or `STOPPED`, and the TV
   **does not fetch the URL** — it is waiting for a human.
3. If `Play` is fired immediately, the TV may **discard it**, because the
   transport is not yet in an accepting state. This is the most common sender
   bug in this area.

**How to detect acceptance — there is no push, so poll:**

The recommended sequence:

```
Stop
  → SetAVTransportURI
  → poll GetTransportInfo until state ≠ NO_MEDIA_PRESENT   (budget 40–60 s)
  → Play  (once)
  → poll until PLAYING | TRANSITIONING | BUFFERING
  → retry Play at most 2–3 times, ~3 s apart
```

**Never spam `Play` every 450 ms.** It is a well-documented anti-pattern: the
TV discards the command, and the SOAP traffic makes the pairing worse.

**A better signal: watch your own HTTP server.** If the TV has made *any*
request (HEAD or GET) against the media URL, it has accepted. If no request
arrives within N seconds while the transport is stuck, the prompt is almost
certainly on screen. This is strictly better than SOAP polling because it is
unambiguous — and StreamCast already owns the media server, so it costs
nothing to watch.

**User-facing behaviour:**

> The TV is showing an allow-connection prompt — accept it to continue.

Budget 40–60 seconds. A human has to walk to the TV; this is not a normal
command timeout.

**LG:** there is **no prompt for DLNA push** on LG. LG's prompt is only for
SSAP remote pairing, and its "LG Connect Apps" setting gates SSAP, not the
DMR. This asymmetry is worth encoding in the per-vendor profile.

**Deny is remembered** on Samsung. A denied device stays denied with no
on-screen prompt until it is cleared in the TV's Device Connection Manager —
so a subsequent failure may present as "nothing happens" rather than as a
rejection.

---

## 3. Google Cast Protocol v2

For LG TVs from 2024 (2022–23 via firmware), Samsung from 2026, Chromecast,
and Google TV devices.

### 3.1 Discovery — mDNS

Service type `_googlecast._tcp` on `.local`. The TXT record carries:

| Key | Meaning |
|---|---|
| `id` | **Stable device identity.** Use this, not the resolved IP/port. |
| `md` | Model name |
| `fn` | Friendly name |
| `ca` | Capability flags (bit 0 = video receiver) |
| `rs` | Non-secure discovery |

**Critical:** key devices by the TXT `id`, falling back to the Bonjour
instance name. Never key by IP:port. The same device can resolve to different
address forms from different interfaces, which produces duplicate entries in a
refresh-based registry.

### 3.2 Connection

TLS to port 8009. The certificate is self-signed and must be accepted.

**Framing:** every message is a 4-byte big-endian length prefix followed by a
serialized `CastMessage` protobuf:

```
+-------------------+------------------------+
| length (4 bytes)  | protobuf payload      |
| big-endian uint32 |                       |
+-------------------+------------------------+
```

### 3.3 Namespaces

| Namespace | Purpose |
|---|---|
| `urn:x-cast:com.google.cast.tp.connection` | `CONNECT`, `CLOSE` |
| `urn:x-cast:com.google.cast.tp.heartbeat` | `PING`, `PONG` |
| `urn:x-cast:com.google.cast.receiver` | `LAUNCH`, `STOP`, `GET_STATUS` |
| `urn:x-cast:com.google.cast.media` | `LOAD`, `PLAY`, `PAUSE`, `STOP`, `SEEK`, `GET_STATUS` |

### 3.4 Session flow

1. `CONNECT` to `receiver-0` on the connection namespace.
2. Start the heartbeat: `PING` every 5 s, expect `PONG`.
3. `LAUNCH` the Default Media Receiver, `appId: CC1AD845`, on the receiver
   namespace.
4. Wait for `RECEIVER_STATUS`; extract `transportId` and `sessionId`.
5. `CONNECT` to the `transportId` on the connection namespace.
6. `LOAD` the media on the media namespace.

**Launch payload:**

```json
{
  "type": "LAUNCH",
  "requestId": 1,
  "appId": "CC1AD845",
  "sessionId": "streamcast-<sessionToken>"
}
```

**Load payload:**

```json
{
  "type": "LOAD",
  "requestId": 2,
  "sessionId": "streamcast-<sessionToken>",
  "source": {
    "type": "url",
    "url": "http://192.168.1.10:PORT/session/file",
    "contentType": "video/mp4",
    "metadata": {
      "metadataType": 0,
      "title": "Film Name",
      "subtitle": "1920x1080"
    }
  },
  "mediaSessionId": 1,
  "currentTime": 0,
  "autoplay": true
}
```

### 3.5 Media commands

Sent to `transportId` on the media namespace:

| Command | Payload |
|---|---|
| `PLAY` | `{"type":"PLAY","mediaSessionId":1,"requestId":N}` |
| `PAUSE` | `{"type":"PAUSE","mediaSessionId":1,"requestId":N}` |
| `STOP` | `{"type":"STOP","mediaSessionId":1,"requestId":N}` |
| `SEEK` | `{"type":"SEEK","mediaSessionId":1,"currentTime":30.5,"requestId":N}` |
| `GET_STATUS` | `{"type":"GET_STATUS","requestId":N}` |

To dismiss the Default Media Receiver from the TV screen, send `STOP` to
`receiver-0` on the **receiver** namespace.

### 3.6 Notes

- The Cast receiver pulls over HTTP exactly like DLNA. Same media server,
  same range support.
- Cast handles external subtitles natively and switchably: the `LOAD` payload
  carries a `tracks` array with a WebVTT track, `activeTrackIds` selects it,
  and `EDIT_TRACKS_INFO` changes it later. The subtitle resource **must**
  serve CORS headers (`Access-Control-Allow-Origin: *`) because the receiver
  is a web player. Only `text/vtt` is accepted — SRT must be converted.
  See [`SUBTITLES.md` §3.7](SUBTITLES.md#37-google-cast--webvtt-tracks).
- `mediaSessionId` is a small integer local to the receiver's media namespace.

---

## 4. AirPlay (video)

For AirPlay-capable receivers: Apple TV, and Samsung/LG sets running an
AirPlay receiver app.

### 4.1 Discovery — mDNS

Service type `_airplay._tcp`. The TXT record carries `features` — a
bitfield. **Only declare and implement what you support.**

| Bit | Feature |
|---|---|
| 0 | Video |
| 1 | Photo |
| 2 | Video FairPlay |
| 5 | Video conversion (HEVC → H.264) |
| 7 | Authentication (PIN) |
| 9 | Audio |
| 10 | Metadata (title, artwork) |
| 11 | Mirroring |
| 12 | System Pairing |

Declaring a feature you do not implement is worse than not declaring it — the
device will try and fail.

### 4.2 Video playback

AirPlay *video* is a narrow protocol: the receiver is given a URL, and the
receiver's own player handles decoding. It is NOT the RAOP/AES audio stack and
NOT screen mirroring.

Typical flow:

1. Discover the receiver via mDNS.
2. `POST /play` with `Content-Type: text/parameters`, containing a plist with
   the media URL and the stream metadata.
3. The receiver fetches the URL itself.

```http
POST /play HTTP/1.1
Content-Type: text/parameters
X-Apple-ProtocolVersion: 1

Content-Location: http://192.168.1.10:PORT/session/file
Content-Type: video/mp4
\r\n
```

AirPlay is an optional adapter and the least stable of the three. It is marked
Should in the spec (FR-PROTO-15) and is not on the critical path.

---

## 5. HTTP Range semantics

Essential for the seek bar. The TV issues `Range` requests; without proper
support, seeking does nothing.

**Request:**

```http
GET /session/<token>/<resource> HTTP/1.1
Range: bytes=1048576-2097151
```

**Response:**

```http
HTTP/1.1 206 Partial Content
Content-Type: video/mp4
Content-Length: 1048576
Content-Range: bytes 1048576-2097151/1073741824
Accept-Ranges: bytes
```

**Rules:**

- `Accept-Ranges: bytes` must be present on the `200` response to the initial
  full request, or the TV will not offer a seek bar at all.
- Unsatisfiable range → `416 Range Not Satisfiable` with a `Content-Range:
  bytes */<total>` header.
- `HEAD` must return the same headers as `GET` minus the body.
- `If-Range`: honour it — if the entity has not changed, serve `206`;
  otherwise serve the full `200`.
- Multiple ranges: serve `multipart/byteranges` or just the first range. Most
  TVs ask for a single range.
- Unknown total length (transcoding) → omit `Content-Length`, use chunked
  encoding, and set `Accept-Ranges: none`. Seeking in this mode must restart
  the transcode at the offset.

---

## 6. Transport-layer summary

| Protocol | Discovery | Control | Media transport | Port |
|---|---|---|---|---|
| DLNA / UPnP AV | SSDP multicast | SOAP/HTTP | HTTP + Range | 1900 (discovery), device's own port |
| Google Cast | mDNS | TLS + protobuf | HTTP + Range | 8009 (control), media server port |
| AirPlay (video) | mDNS | HTTP + plist | HTTP | device's own port |

All three share the same media server. That is the main architectural win:
one HTTP server, one range implementation, one transcoding pipeline, three
control adapters.
