# Board <-> backend protocol (v1)

Status: **v1, agreed 2026-12-13**; amended 2026-12-25 with the first backend
(resync, sync detection, promotion swap, button meanings; all additive, `proto` stays 1).
Any change here must be mirrored in `firmware/` and `backend/` in the same PR,
and in the browser board simulator.

Related files:
- `system-voices.md` – catalog of pre-recorded system voice keys (part of the protocol)
- `schema/` – JSON Schema (draft 2020-12) for every request / response body
- `examples/` – example bodies, validated against the schemas
- `user-stories.md` – power-on to game-over walkthrough used to check this design
- `simulator-findings.md` – open questions found with the browser simulator (`/simulator`), not yet part of v1

## 1. Design rules

1. **Board is dumb I/O.** Rules, menus and the game state machine live in the backend.
2. **Board always sends full state** (`occ` + all events since the last commit), never diffs.
3. **Backend always returns a full LED frame.** Squares not listed are off. Receiving the
   same response twice gives the same result.
4. **One endpoint drives everything** (`POST /v1/report`). A browser simulator only needs
   to implement `hello`, `report` and `voice`.
5. **Move replies are immediate.** AI (LLM + TTS) voice is fetched separately and never
   blocks play.

## 2. Transport and auth

- HTTPS only. Firmware embeds the root CA. HTTP/1.1 keep-alive.
- All paths are prefixed with `/v1/`. Protocol version is also sent in `/hello` (`proto`).
- Every request carries:
  ```
  Authorization: Bearer <token>     # stored in ESP32 NVS, revocable
  X-Board-Id: nephew-01             # simulator boards use the "sim-" prefix
  Content-Type: application/json
  ```
- v1 tokens are created by hand in Firestore (no registration flow).
- The backend enables CORS for configured simulator origins.

## 3. Conventions

| Item | Format |
|---|---|
| Square | `"a1"` … `"h8"`. Bit index: `a1` = 0, `b1` = 1, … `h1` = 7, `a2` = 8, … `h8` = 63 |
| `occ` | uint64 occupancy bitmap as a 16-digit hex string with `0x` prefix, e.g. the start position is `"0xffff00000000ffff"`. A string, because JSON numbers can't hold uint64 in JavaScript |
| Color | `"#RRGGBB"`. Firmware applies its own brightness cap |
| Board orientation | Fixed: rank 1 is always on the same physical side. Playing black does not flip squares |

## 4. Endpoints

### 4.1 `POST /v1/hello`

Sent after every boot once Wi-Fi is up (it also wakes Cloud Run), and again to resync
after a `409` or an offline spell.

```json
{"proto":1,"fw":"0.1.0","voice_pack":1,"boot_id":"9f2c1a7e","occ":"0xffff00000000ffff","reason":"boot"}
```

| Field | Meaning |
|---|---|
| `proto` | Protocol major version (this document = 1) |
| `fw` | Firmware version |
| `voice_pack` | Version of the system voice catalog burned into flash (`system-voices.md`) |
| `boot_id` | Random id generated at each boot (8+ hex chars). Scopes `seq` |
| `occ` | Current occupancy, so the backend can resume a game or start setup guidance |
| `reason` | Optional. `"boot"` (default): first `/hello` after power-on. `"resync"`: this boot already had a successful `/hello` |

Response: a normal [Response](#5-response) describing the current screen
(resume prompt, menu, setup guidance, or the game in progress).
- `boot`: greeting, then the resume prompt or the mode menu.
- `resync`: the screen the player was on, without greeting or prompt.

`commit` has no meaning in a `/hello` response, because the request carries no events. The
board keeps its event buffer and, if it is not empty, sends a `report` right away. `seq`
keeps counting. The backend drops events it had already committed (the board may not have
received that response) by their `t`.

### 4.2 `POST /v1/report`

Sent on **every** change: a debounced lift/place, a button press, a knob rotation, or
when `poll_ms` asks for it.

```json
{"boot_id":"9f2c1a7e","seq":42,"occ":"0xffff00000000efff",
 "events":[{"sq":"e2","op":"lift","t":51234}],
 "input":null}
```

| Field | Meaning |
|---|---|
| `boot_id` | Same value as the `/hello` of this boot |
| `seq` | Starts at 1 after each boot, +1 for every new request. A retry after a timeout or 5xx resends the identical body with the same `seq` |
| `occ` | Current occupancy |
| `events` | All `lift` / `place` events since the last `commit`, oldest first. `t` = ms since boot; optional in the schema, but firmware must send it (needed after a resync) |
| `overflow` | Optional, `true` if the board had to drop oldest events (buffer holds at least 128) |
| `input` | `null`, or one user input: `{"src":"clock","event":"press"}`, `{"src":"clock","event":"long"}`, `{"src":"knob","event":"press"}`, `{"src":"knob","event":"long"}`, `{"src":"knob","event":"rotate","delta":-2}` |

The confirm button is just `{"src":"clock","event":"press"}`; there is no separate
"move" endpoint.

What the buttons do is decided by the backend:

| Input | Menu before a game | In-game menu | Setup | During a game | Game over |
|---|---|---|---|---|---|
| piece placed on a lit square | Move the cursor there | – (moving any piece closes the menu) | – | – | – |
| clock press | Select | Next option | Start (when complete) | Confirm the move; while pieces have to be moved for the backend: "done", or repeat the instruction | Back to the menu |
| clock long (held 1 s, sent while still held; no `press` follows) | One level back | Select | Back to the menu | Open the in-game menu | – |

The board needs no knob. The knob inputs stay in the protocol for boards that have one:
rotate moves the cursor, press selects (during a game: opens the menu), long goes back.

**Idempotency.** The backend stores the last `(boot_id, seq)` and its response.
- Same `(boot_id, seq)` again → return the stored response, do nothing else.
- Lower `seq` for the current `boot_id` → `409 stale_seq`.
- A new `boot_id` is accepted only after `/hello` for it.

### 4.3 `GET /v1/voice/{id}`

Fetches an AI voice line (LLM + TTS) referenced by `{"ai":"<id>"}` in a response.

- `200` – `audio/wav`, 16 kHz, mono, 16-bit PCM, streamed. The backend may hold the
  request until TTS is ready (up to ~10 s), then starts streaming.
- `204` – not ready in time or generation failed: skip it.
- `404` – unknown id: skip it.

### 4.4 Later (not in v1)
- `POST /v1/games` – upload games played offline (PGN).
- Firmware OTA: an optional `fw_update` field in the `/hello` response.

## 5. Response

Every `200` from `/hello` and `/report` has this shape. `leds`, `poll_ms`, `game` and
`anim:"thinking"` describe the current screen and are repeated in every response while they
apply; `voice` and `anim:"celebrate"` are one-shot and only sent at the transition:

```json
{
  "state": "await_opponent_sync",
  "commit": true,
  "leds": [{"sq":"e7","c":"#FFB000"},{"sq":"e5","c":"#FFB000","fx":"blink"}],
  "voice": [{"sys":"opponent_moved"},{"ai":"v_123"}],
  "anim": null,
  "poll_ms": null,
  "game": {"id":"g_20261213_01","fen":"rnbqkbnr/pppp1ppp/8/4p3/4P3/8/PPPP1PPP/RNBQKBNR w KQkq - 0 2",
           "side":"w","mode":"vs_ai","level":2},
  "settings": null
}
```

| Field | Required | Meaning |
|---|---|---|
| `state` | yes | See [§6](#6-states). Informational: firmware must not branch on it (except for logging); the simulator shows it |
| `commit` | yes | `true` = the backend has absorbed the events of **this request** into a new base. The board deletes those events from its buffer (events that happened while the request was in flight stay) |
| `leds` | yes | Full frame. `fx`: `"solid"` (default) or `"blink"`. Squares not listed are off |
| `voice` | no | Ordered list of clips: `{"sys":"<key>"}` (pre-recorded, see `system-voices.md`) or `{"ai":"<id>"}` (fetch via `/v1/voice/{id}`). **Present** → stop whatever is playing and play this list. **Absent / null** → leave current playback alone. `[]` → stop playback |
| `anim` | no | Built-in firmware animation, played instead of `leds` until done: `"celebrate"` (one-shot, then show `leds`), `"thinking"` (loops until the next response) |
| `poll_ms` | no | If set, the board sends a `report` with no new input after this many ms even if nothing changed (e.g. AI still thinking). Absent = don't poll |
| `game` | no | Current game, `null` when no game is active. `side` = the side the player at the board controls (`"w"`/`"b"`; `two_player`: the side to move; `grandparent`: the assisted side). `mode` = `"vs_ai"` / `"two_player"` / `"grandparent"`. `level` = difficulty index. Used for offline takeover |
| `settings` | no | `{"volume":0-10,"brightness":0-100}`. Absent = unchanged. Firmware stores them in NVS |

## 6. States

| State | Meaning |
|---|---|
| `menu` | Choosing resume / mode / level / side with a piece, or the in-game menu (back, hint, undo, resign, new game) with the button. One lit square per option, the cursor blinks, voice reads it |
| `setup` | Guiding the initial setup: green = piece missing, red = square should be empty |
| `await_player` | Player's turn. A lifted piece is lit; legal targets too in `two_player` and for the assisted side in `grandparent`. Confirm submits the move |
| `opponent_thinking` | Engine still computing; response carries `poll_ms` and usually `anim:"thinking"` |
| `await_opponent_sync` | Opponent move shown on LEDs; waiting for the player to move it physically. Detected automatically from `occ` + `events`, no confirm needed (see below) |
| `out_of_sync` | Physical board differs from the expected position (knocked piece, wrong move during sync, after undo). Red/green guidance until it matches. After an undo: the move to take back in amber (solid = piece to move, blinking = where to), then green blinking for a captured piece to bring back |
| `promotion_select` | Reserved for later. v1 always promotes to a queen (voice `promote_queen`) |
| `game_over` | Checkmate / draw / resign. Confirm returns to `menu` |

**Captures need events.** With the opponent's capture, lifting the capturing piece already
gives the expected `occ` (origin empty, target still occupied). The backend therefore waits
for a `place` on the target *after* the `lift` of the origin. The same rule picks the victim
of the player's own capture. If an event was missed, a clock press with a matching `occ`
settles it for the opponent's move and undo.

**Promotion.** Swapping the pawn for a queen on the promotion square is not `out_of_sync`,
even though the backend is already waiting for the opponent's move.

**Piece menus** light one *empty* square per option, each in its own color (`../led-colors.md`): b, d, f on the
first free rank of 4, 5, 3, 6, or any empty squares when the board is still full of pieces
after a game. Any piece may be used, also one from the box. Confirming without placing one
takes the first option. The piece goes back afterwards: setup or `out_of_sync` shows where.

**The in-game menu** starts on "back", so a long press by accident can be undone by another
one. Resign and new game ask once more, again starting on "back".

**Menus during a game** answer `commit:false`, so a move in progress survives them.

An illegal move is **not** an error: `200`, `state` stays `await_player`, `commit:false`,
red LEDs and `{"sys":"illegal_move"}`.

## 7. Errors

Non-2xx responses have the body `{"error":{"code":"<code>","message":"<text>"}}`.
The board keeps its current LED frame and overlays a local status effect.

| HTTP | `code` | Board behaviour |
|---|---|---|
| 400 | `bad_request` | Log, do not retry the same body; continue with the next change |
| 401 | `unauthorized` | Stop online play, play `sys:need_adult`, go offline |
| 409 | `stale_seq` | Send `/hello` again (resync) |
| 409 | `need_hello` | Send `/hello` again |
| 426 | `proto_unsupported` | Go offline, play `sys:need_adult` |
| 5xx / timeout / network | – | Retry the same request (same `seq`) with backoff 1 s, 2 s, 4 s … max 8 s; local "connecting" effect |

## 8. Firmware behaviour rules (the simulator must follow them too)

1. **One request in flight** (`/hello` or `/report`; one `/voice` download may run in
   parallel). Changes that happen meanwhile are queued and go in the next
   `report`. Knob rotations during that time are summed into one `delta`.
2. **Debounce** every square: a change counts only after it is stable for ~80 ms.
3. **Timeouts:** 10 s for `/hello` and `/report` (Cloud Run cold start), 12 s for `/voice`.
   If no response after 0.5 s, show the local "waiting" effect.
4. **Offline takeover:** after ~30 s of failed retries, play `sys:offline_mode` and
   continue locally from the last `game` (fen, side, mode, level). While no local game is
   running, retry `/hello` with `reason:"resync"` every 15 s or so. Button presses made
   offline are not queued. In v1 that game stays
   local until it ends; it is not merged back into the backend mid-game.
5. **Idle:** firmware dims LEDs on its own after a few minutes without changes. No heartbeat.
6. **Voice:** system clips play from flash by key. If a key is unknown (older
   `voice_pack`), skip it.

## 9. Versioning

- Additive optional fields do not change `proto`. Clients ignore unknown fields.
- Breaking changes bump `proto` and the path (`/v2/`).
- Adding system voice keys bumps `voice_pack`; the backend only sends keys the board's
  `voice_pack` has.
