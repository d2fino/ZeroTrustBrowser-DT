# neko protocol notes (verified against ghcr.io/m1k1o/neko/chromium:latest)

**This document records what was empirically observed** against the live `neko-single` pod
(namespace `zerotrust-rbi`, kind cluster `zerotrust-rbi`) on 2026-07-06/07, using
`scripts/probe-neko.sh` for the login call and a raw Node.js `WebSocket` client for the WS
session. The server binary reported itself as `Version dev@dev` (built from `m1k1o/neko`
`master` branch, Go 1.25.9, linux/arm64) — i.e. a rolling `:latest` build. Several details
below **differ from the brief's example** (Step 4 template) — those differences are called
out explicitly since Task 9 (broker WS relay) and Task 17 (extension client page) must be
built against this reality, not the template.

Server source for this exact behavior was cross-checked against
`github.com/m1k1o/neko` `master`:
`server/pkg/types/websocket.go`, `server/pkg/types/event/events.go`,
`server/pkg/types/message/messages.go`, `server/internal/websocket/handler/*.go`.

## Login

```
POST /api/login
Content-Type: application/json
{ "password": "<user-or-admin-password>" }
```

Real response (HTTP 200, `Content-Type: application/json`), captured verbatim (password
redacted, values change per-request since the token/id are freshly issued each login):

```json
{
  "id": "-E13gw",
  "token": "IxDBXXJvQvTpg0PQDNBo43bVeKfM8C_cpzekRKqF1Plmfc6aQo_9bzqno8qwISfE",
  "profile": {
    "name": "",
    "is_admin": false,
    "can_login": true,
    "can_connect": true,
    "can_watch": true,
    "can_host": true,
    "can_share_media": true,
    "can_access_clipboard": true,
    "sends_inactive_cursor": true,
    "can_see_inactive_cursors": false,
    "plugins": null
  },
  "state": {
    "is_connected": false,
    "is_watching": false
  }
}
```

**Differs from the brief's example** (`-> 200 { "token": "<jwt-like-opaque-token>" }`):
the response is NOT just `{"token": ...}`. It is a larger object with `id` (a short
session id, e.g. `-E13gw`), a flat top-level `token` (confirmed: not nested), a `profile`
object describing the caller's permissions, and a `state` object. `token` is an opaque
random string (not JWT — no `.` segments, doesn't decode as base64/JSON).

Logging in with the **admin** password: real response, captured verbatim from the live
pod (password and token redacted/regenerated same as above):

```json
{
  "id": "-jsmZV",
  "token": "H-wDYpjH4fU8xXTv2nnDI8Qq9ybaynhPDHUQ173TEpkXCIdkW8FmRNrcabucxOJN",
  "profile": {
    "name": "",
    "is_admin": true,
    "can_login": true,
    "can_connect": true,
    "can_watch": true,
    "can_host": true,
    "can_share_media": true,
    "can_access_clipboard": true,
    "sends_inactive_cursor": true,
    "can_see_inactive_cursors": true,
    "plugins": null
  },
  "state": {
    "is_connected": false,
    "is_watching": false
  }
}
```

Confirmed: same shape as the user-password login, with `profile.is_admin: true` and
`profile.can_see_inactive_cursors: true` (all other `profile` fields identical). No other
differences observed in this response.

Bad password:

```
HTTP/1.1 401 Unauthorized
{"code":401,"message":"Unauthorized"}
```

Each login call issues a **new** `id` and `token` — logging in twice with the same
password produces two distinct sessions (both appear later in `system/init`'s `sessions`
map, see below). There is no session limit observed within this probe.

## WebSocket

```
GET /api/ws?token=<token>   (upgrade)
```

Confirmed working with the token from `/api/login` as a query parameter, against this
server build.

**Message envelope (both directions) is `{"event": "<name>", "payload": {...}}`.**
This was verified two ways: (1) every inbound message we captured has this exact shape,
and (2) the server's Go type is `WebSocketMessage{ Event string; Payload json.RawMessage
}` (`server/pkg/types/websocket.go`), used symmetrically for both parsing inbound
messages and serializing outbound ones. One exception: `system/heartbeat` arrives with
**no `payload` key at all** (just `{"event":"system/heartbeat"}`) — the field is
`omitempty` server-side and heartbeat carries no data.

This matters for Task 9/17: **outbound client messages must also nest fields under
`payload`**, e.g. `{"event":"signal/request","payload":{"video":{},"audio":{},"auto":true}}`.
A flat `{"event":"signal/request","video":{},...}` (no `payload` wrapper) is silently
accepted by the WS but produces no effect — confirmed by direct experiment (see
"Investigation notes" below).

### Inbound events observed on connect (before requesting video/audio)

Captured verbatim, in order, immediately after WS upgrade:

**1. `system/init`** — sent once, immediately on connect:

```json
{
  "event": "system/init",
  "payload": {
    "session_id": "-bx6bf",
    "control_host": { "id": "", "has_host": false },
    "screen_size": { "width": 1920, "height": 1080, "rate": 30 },
    "sessions": {
      "-bx6bf": {
        "id": "-bx6bf",
        "profile": { "name": "", "is_admin": false, "can_login": true, "can_connect": true, "can_watch": true, "can_host": true, "can_share_media": true, "can_access_clipboard": true, "sends_inactive_cursor": true, "can_see_inactive_cursors": false, "plugins": null },
        "state": { "is_connected": true, "connected_since": "2026-07-06T22:30:55.363252629Z", "is_watching": false }
      }
      /* ...one entry per session ever logged in, keyed by session id... */
    },
    "settings": {
      "private_mode": false,
      "locked_logins": false,
      "locked_controls": false,
      "control_protection": false,
      "implicit_hosting": false,
      "inactive_cursors": false,
      "merciful_reconnect": true,
      "heartbeat_interval": 10,
      "plugins": null
    },
    "touch_events": true,
    "screencast_enabled": false,
    "webrtc": { "videos": ["main"] }
  }
}
```

Notably richer than the brief's `{ session_id, control_host, screen_size }` template: it
also includes a full `sessions` map (all known sessions and their connection state), a
`settings` object (including `heartbeat_interval: 10`, which matches the observed
`system/heartbeat` cadence below), `touch_events`, `screencast_enabled`, and
`webrtc.videos` (list of available video stream IDs — `"main"` is the only one here).

**2. `session/state`** — the caller's own connection state flips to connected:

```json
{"event":"session/state","payload":{"id":"-bx6bf","is_connected":true,"connected_since":"2026-07-06T22:30:55.363252629Z","is_watching":false}}
```

**3. `filetransfer/update`**:

```json
{"event":"filetransfer/update","payload":{"enabled":false,"root_dir":"/home/neko/Downloads","files":null}}
```

**4. `chat/init`**:

```json
{"event":"chat/init","payload":{"enabled":true}}
```

None of these four are mentioned in the brief's template at all — they are real,
unconditional events sent to every connecting client before any WebRTC negotiation
starts.

**No `signal/provide` is pushed automatically.** The brief's template assumes
`signal/provide` arrives as part of the initial push; empirically it does **not** — the
client must actively request it (see below). A 10-second idle connection produced only
the four events above, then nothing further until the periodic heartbeat.

### Triggering WebRTC signaling (client-initiated)

The client must send `signal/request` (nested payload) to get video/audio offered:

```json
{"event":"signal/request","payload":{"video":{},"audio":{},"auto":true}}
```

This produced the following inbound sequence, verbatim (SDP/ICE values are
connection-specific and will differ per session; shape is what matters):

**`signal/candidate`** (ICE trickle can arrive *before* `signal/provide`):

```json
{"event":"signal/candidate","payload":{"candidate":"candidate:232188840 1 udp 2130706431 150.228.85.2 59090 typ host","sdpMid":"","sdpMLineIndex":0,"usernameFragment":null}}
```

**`signal/provide`** — the actual SDP offer plus ICE server list and per-track state:

```json
{
  "event": "signal/provide",
  "payload": {
    "sdp": "v=0\r\no=- 4261926525914210285 1783377379 IN IP4 0.0.0.0\r\n...(full SDP, audio+video+datachannel m-lines)...",
    "iceservers": [ { "urls": ["stun:stun.l.google.com:19302"] } ],
    "video": { "disabled": false, "id": "main", "video": "main", "auto": false },
    "audio": { "disabled": false }
  }
}
```

**Differs from the brief's example** (`{ sdp, iceservers, video, audio }` was assumed —
this part matched) but note the field is **`iceservers`** (all lowercase, one word), not
`iceServers`, and each entry is a plain `{"urls": [...]}` object (no `username`/
`credential` observed since only a public STUN server is configured here — expect those
keys to appear once a TURN server with credentials is configured for Task 9+).
`video`/`audio` here are **state objects** describing the negotiated track (`id`,
`disabled`, etc.), not booleans.

**`signal/video`** and **`signal/audio`** — echoed back separately after `signal/provide`:

```json
{"event":"signal/video","payload":{"disabled":false,"id":"main","video":"main","auto":false}}
{"event":"signal/audio","payload":{"disabled":false}}
```

These two events are **not mentioned in the brief's template at all**.

More `signal/candidate` events continue to trickle in as ICE gathering proceeds
(srflx candidates after host candidates), e.g.:

```json
{"event":"signal/candidate","payload":{"candidate":"candidate:880823151 1 udp 1694498815 150.228.85.2 22257 typ srflx raddr 0.0.0.0 rport 59034","sdpMid":"","sdpMLineIndex":0,"usernameFragment":null}}
```

### Heartbeat

```json
{"event":"system/heartbeat"}
```

Sent by the server periodically (interval matches `settings.heartbeat_interval` from
`system/init`, i.e. every 10s in this deployment). Has no `payload` key at all.
`event/events.go` also defines a client-side `client/heartbeat` the client can send (also
with no payload) — not required to be sent for the server to keep pushing its own
`system/heartbeat`, but real clients send it to avoid being treated as inactive/timed out.

### Outbound events (client -> server), confirmed via server source

These are the message types the Go server's WS handler (`server/internal/websocket/handler/handler.go`)
actually switches on. All require the `{"event":..., "payload": {...}}` envelope
(`payload` omitted only for events that take no arguments, e.g. `control/release`,
`control/request`, `signal/restart`, `client/heartbeat`).

Signaling (confirmed live above, except `signal/restart`/`signal/answer` which were
confirmed by reading server source but not separately round-tripped in this probe):
- `signal/request` `{ video: {...PeerVideoRequest}, audio: {...PeerAudioRequest}, auto: bool }` -> triggers `signal/provide`
- `signal/answer` `{ sdp }`
- `signal/candidate` `{ candidate, sdpMid, sdpMLineIndex, usernameFragment }` (standard `RTCIceCandidateInit` shape)
- `signal/video` / `signal/audio` — change track selection after negotiation
- `signal/restart` — request a fresh offer on the existing peer

Control (confirmed present in server's `event/events.go` registry; **the brief's
`control/move`, `control/buttonpress`, `control/keypress` names are correct** per this
server version — an older bundled frontend JS asset served by this same pod, chunk
`js/app.<hash>.js`, uses different/legacy names (`control/keyboard`, no `signal/request`
at all, `?password=&username=` query-string WS auth) and should **not** be treated as
authoritative; it is stale relative to the server binary. The server source is ground
truth):
- `control/request` (no payload) -> `control/host` pushed back, e.g. `{"event":"control/host","payload":{"id":"-L7CdM","has_host":true,"host_id":"-L7CdM"}}`
- `control/release` (no payload)
- `control/move` `{ x, y }`
- `control/scroll` `{ x, y, delta_x, delta_y, control_key }`
- `control/buttonpress` / `control/buttondown` / `control/buttonup` `{ x, y, code }` (`ControlPos` embedded + button `code`)
- `control/keypress` / `control/keydown` / `control/keyup` `{ x, y, keysym }` (`ControlPos` embedded + `keysym`)
- `control/cut`, `control/copy`, `control/select_all` (no payload)
- `control/paste` `{ ...ClipboardData }`

Other:
- `client/heartbeat` (no payload) — keepalive from client
- `screen/set` `{ ...ScreenSize }` — admin-only, changes resolution
- `clipboard/set` `{ ...ClipboardData }`

## Investigation notes / pitfalls found during this probe

- **Sending `signal/request` without the `payload` wrapper does nothing.** Two earlier
  attempts sent `{"event":"signal/request","video":{},"audio":{},"auto":true}` (fields at
  top level, no `payload` key) and got no `signal/provide`, no error, and no visible
  server-side reaction at all — the message is valid JSON so it upgrades/parses fine, but
  `Payload` is empty so the unmarshal-and-dispatch closure in the Go handler is presumably
  never invoked with real data. Only after nesting the fields under `"payload"` did
  `signal/provide` arrive. Any WS client implementation (Task 9 broker, Task 17 extension)
  must nest all outbound event arguments under `payload`.
- **`control/request` works without a payload** and produces `control/host` — confirming
  payload-less events really are payload-less, it's specifically `signal/request`'s
  arguments that were being dropped when sent flat.
- The web app's bundled JS (`/js/app.<hash>.js`, served by this exact pod) uses an older
  protocol dialect (`?password=&username=` on the WS URL, no `/api/login` REST call at
  all, no `signal/request`, event `control/keyboard` instead of `control/keypress`/
  `control/keydown`/`control/keyup`). This is because the frontend static bundle baked
  into `ghcr.io/m1k1o/neko/chromium:latest` is older than the server binary (`dev@dev`,
  built from `master`) it ships next to. **Do not use the served frontend JS as a
  protocol reference for this image — use the live server responses and/or the
  `m1k1o/neko` `master` Go source** (`server/pkg/types/event/events.go` and
  `server/pkg/types/message/messages.go` are the two files that enumerate every
  event/payload pair).
- Login is idempotent-ish but not singleton: repeated logins with the same password
  create additional sessions (visible growing in `system/init`'s `sessions` map across
  probe runs) — there is no server-side dedup of "logged in as this user already."

## Raw capture reference

The exact commands used to gather this data (also see `scripts/probe-neko.sh`):

```bash
kubectl -n zerotrust-rbi port-forward pod/neko-single 8080:8080 &
USER_PW=$(kubectl -n zerotrust-rbi get secret neko-credentials -o jsonpath='{.data.user-password}' | base64 -d)
./scripts/probe-neko.sh localhost:8080 "${USER_PW}"
# then a Node.js `new WebSocket("ws://localhost:8080/api/ws?token=<token>")` client,
# capturing onmessage for ~10-20s, and sending
# {"event":"signal/request","payload":{"video":{},"audio":{},"auto":true}} partway through.
```
