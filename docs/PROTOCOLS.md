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
- Deduplicate by `USN`, not by IP.
- Also listen for unsolicited `NOTIFY` messages (`NTS: ssdp:alive` /
  `ssdp:byebye`), which devices emit on join/leave. This is a better discovery
  signal than polling, but not all TVs emit it.
- **Some Samsung TVs do not respond to M-SEARCH** in certain network
  configurations (AP isolation, guest networks, some mesh setups). Mitigations:
  unicast M-SEARCH to the TV's known IP; manual device entry by IP; wake the TV
  via the Samsung WOL/remote API and retry.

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
approve the sender. The protocol-level behaviour:

- The renderer does **not** error. It accepts the SOAP call and then sits in
  `TRANSITIONING` or `STOPPED` until the user accepts.
- The sender must **wait and poll** rather than declare failure.
- If the user denies, the state stays `STOPPED` and no media is fetched.

**Implementation:** after `SetAVTransportURI` + `Play`, poll `GetTransportInfo`
for up to 60 s. If still not `PLAYING` and no HTTP request has arrived at the
media server, show: *"The TV is showing an allow-connection prompt — accept it
to continue."*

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
- Cast handles external subtitle sidecars more gracefully than DLNA — the
  receiver accepts a `subtitle` field pointing at a WebVTT URL.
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
