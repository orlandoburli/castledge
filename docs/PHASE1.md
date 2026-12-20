# Phase 1 — Discovery + Media Server (Samsung-first)

The first vertical slice: find a Samsung TV on the LAN, serve a file to it
over HTTP with correct Range semantics, and drive it via DLNA/UPnP AV.

## Why Samsung first

Samsung is the most demanding target, and getting it right makes the rest
easier:

- Its DMR lives on **port 9197** (`/dmr`).
- It **ignores SSDP M-SEARCH** — discovery relies on NOTIFY.
- It **HEAD-probes** the media URL before accepting `SetAVTransportURI`.
- It returns **705 "transport locked"** unless a `Stop` precedes the call.
- It shows an **allow-connection prompt** that has no protocol-level signal.
- Its device description is at a UUID-scoped or flat control URL.

A sender that handles all of that handles LG and everything else.

## Deliverables

| # | Item | Module |
|---|---|---|
| 1 | **Samsung TV emulator** — a fake DMR that models the quirks above | `internal/testsim` |
| 2 | SSDP discovery: M-SEARCH + passive NOTIFY listener | `internal/discovery/ssdp` |
| 3 | Device description XML parsing | `internal/discovery/description` |
| 4 | Device registry with stable identity | `internal/discovery/registry` |
| 5 | Media server: sessions, opaque IDs, Range, DLNA headers | `internal/media` |
| 6 | DLNA control point: SOAP, DIDL-Lite, Stop-before-Set, prompt wait | `internal/protocol/dlna` |
| 7 | CLI: `devices`, `cast`, `status`, `pause`, `stop`, `seek` | `cmd/streamcast` |

## Emulator design

The emulator is a **test fixture**, not a product feature. It runs on
localhost, speaks real SSDP and SOAP, and models Samsung's behaviours so the
sender can be tested end to end without hardware.

It must reproduce:

- `NO_MEDIA_PRESENT` until `SetAVTransportURI` arrives.
- **705** on `SetAVTransportURI` when the transport is not `STOPPED` — unless
  a `Stop` was sent first. This is the permanent-lock regression.
- A **HEAD probe** before accepting the media URI: it fetches the URL with
  HEAD and refuses to play if the response is missing, chunked, or has a
  zero `Content-Length`.
- An **allow-connection prompt**: the first `SetAVTransportURI` puts the
  transport in a "waiting" state; the renderer only starts fetching after
  the test approves it (via a control endpoint, standing in for the user
  pressing "Allow" on the TV).
- The `SEC_` User-Agent check on subtitle requests.

Each quirk is toggleable, so the sender can be tested both with and without.

## Test strategy

| Level | What |
|---|---|
| Unit | Range parsing (the full RFC 7233 matrix), DIDL-Lite generation, SOAP escaping |
| Integration | The emulator + the sender, over real HTTP on localhost |
| Golden | Recorded SOAP exchanges from real Samsung TVs (added as they are collected) |
| Manual | A real Samsung TV, per the device checklist |

The emulator is what makes the integration tier runnable in CI with no
hardware.

## Definition of done

- `streamcast devices` finds a TV (real or emulated).
- `streamcast cast file.mkv --device "Living Room"` makes the TV play it.
- The seek bar works — the TV issues Range requests and gets 206s.
- Pause, resume, stop, and seek work.
- A TV that was stopped with its own remote still accepts a new cast.
- The allow-connection prompt is handled without a false failure.
- A file the TV cannot decode is reported, not silently failed.
