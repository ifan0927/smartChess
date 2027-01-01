# Board <-> backend protocol (v1)

Status: **v1, agreed 2026-12-13**; amended 2026-12-25 with the first backend
(resync, sync detection, promotion swap, button meanings) and 2026-12-31 with the simpler
play flow (no menus, no resume) and the second button (`src:"choose"`, `trail`, new `fx` and
`anim` values, `game.flip`; all additive, `proto` stays 1).
Any change here must be mirrored in `firmware/` and `backend/` in the same PR,
and in the browser board simulator.

Related files:
- `system-voices.md` – catalog of pre-recorded system voice keys (part of the protocol)
- `schema/` – JSON Schema (draft 2020-12) for every request / response body
- `examples/` – example bodies, validated against the schemas
- `user-stories.md` – power-on to game-over walkthrough used to check this design
- `simulator-findings.md` – open questions found with the browser simulator (`/simulator`), not yet part of v1

## 1. Design rules

1. **Board is dumb I/O.** Rules and the game state machine live in the backend.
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
- v1 tokens are created by hand in the backend configuration (no registration flow).
- The backend enables CORS for configured simulator origins.

## 3. Conventions

| Item | Format |
|---|---|
| Square | `"a1"` … `"h8"`. Bit index: `a1` = 0, `b1` = 1, … `h1` = 7, `a2` = 8, … `h8` = 63 |
| `occ` | uint64 occupancy bitmap as a 16-digit hex string with `0x` prefix, e.g. the start position is `"0xffff00000000ffff"`. A string, because JSON numbers can't hold uint64 in JavaScript |
| Color | `"#RRGGBB"`. Firmware applies its own brightness cap |
| Board orientation | Squares in `occ`, `events`, `leds` and `trail` are those of the **board**: rank 1 is the side with the buttons, where the player sits. If the white pieces stand on the far side, `game.flip` is `true` and square a1 of `game.fen` is the board's h8 (turned by 180°). The backend converts; firmware only needs `flip` for offline play |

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
| `occ` | Current occupancy, so the backend can start a game or setup guidance |
| `reason` | Optional. `"boot"` (default): first `/hello` after power-on. `"resync"`: this boot already had a successful `/hello` |

Response: a normal [Response](#5-response) describing the current screen
(setup guidance or the game).
- `boot`: greeting, then **always a new game**: setup guidance, or the game itself if all
  pieces already stand on the start position. An unfinished game is dropped.
- `resync`: the screen the player was on, without greeting. The game goes on.

`commit` has no meaning in a `/hello` response, because the request carries no events. The
board keeps its event buffer and, if it is not empty, sends a `report` right away. `seq`
keeps counting. The backend drops events it had already committed (the board may not have
received that response) by their `t`.

### 4.2 `POST /v1/report`

Sent on **every** change: a debounced lift/place, a button press, or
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
| `input` | `null`, or one user input: `{"src":"clock","event":"press"}`, `{"src":"clock","event":"long"}`, the same with `"src":"choose"`, `{"src":"knob","event":"press"}`, `{"src":"knob","event":"long"}`, `{"src":"knob","event":"rotate","delta":-2}` |

**Buttons.** There are two. The names on the wire are historical and stay:

| Button | `src` | Main board (`hardware/main-board/`) |
|---|---|---|
| Confirm, white cap with a tick | `clock` | GPIO 4 |
| Choose, black cap with two arrows | `choose` | GPIO 8 |

Each is a normally open contact between its GPIO and GND. Firmware switches on the internal
pull-up (pressed = 0) and debounces every button on its own, ~30 ms. A held button sends `long`
after 1 s, while still held, and no `press` follows; the backend treats it like a short one. If both
buttons are down at the same time, neither counts until both are released.

What a button does is decided by the backend:

| Situation | Confirm (white) | Choose (black) |
|---|---|---|
| `choose_side`: all 32 pieces are in place | Start the game | Move the white light to the other side |
| The player has moved a piece | Confirm the move | Show the way of that move again |
| Nothing has moved | Nothing. With the backend option `-hints` (off): first press = which piece, second = also where to | Show the last move again. Before anybody has moved: back to `choose_side` |
| Pieces are gone from their squares and nothing else is wrong (still in hand, fallen off, only the captured piece taken away) | Light the squares that lack a piece | Nothing |
| Three or more pieces are off their squares in the middle of a game (packing up, board fell over) | Switch between the lights for the start position and the lights for the running game | Nothing |
| Setup | Repeat the instruction | Nothing |
| Opponent's move to be made on the board | Not needed. Repeats the instruction, or settles it if an event was missed | Repeat the instruction |
| Game over | Nothing | Show the last move again, unless the player won |

A press within 3 s after the board went on by itself (game started, opponent's move made,
move taken back) means "done" and does not count as asking for a hint.

The knob inputs stay in the schema for old firmware; the backend ignores them.

What the pieces do, without a press:

| Action | Result |
|---|---|
| All 32 pieces on the start squares, at any time | New game, first `choose_side` (unless a legal move leads there or it takes back the very first move) |
| Pieces put back as they were before the player's last move | That move is taken back, together with the computer's answer. If the answer was not made on the board yet, only the own piece goes back |

**Choosing the side.** The sensors cannot tell white from black. When all 32 pieces are in place
the response has `anim:"ready"`, voice `choose_side` and white light on the two ranks where the
backend believes the **white pieces** stand: near the buttons at first. The choose button
moves the light to the far side and back, the confirm button starts. A player who wants black puts
the black pieces in front and moves the light to the far side. Lifting a piece leads back to setup.

**Start.** `anim:"start"` with `game_start`, or `game_start_black` and `poll_ms:1500` if the
computer moves first; its move comes with the next response.

**Your turn.** The player's pieces have `fx:"glow"` in yellow. When a piece is lifted, only its legal
squares are lit. When it stands on one of them, that square is white with `fx:"breathe"`: press
confirm.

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

### 4.4 Character cards: `GET` and `POST /c/{code}`

Not used by the board. A card (NFC tag or QR code) holds the address
`https://<backend>/c/<code>`; it chooses the opponent of one board.

- `GET` shows a page and changes nothing, because messengers and browsers fetch links for
  previews. The page sends the `POST` itself.
- `POST` without a body selects the opponent:
  `200 {"opponent":"easy","applies":"now"}`. `applies` is `"next_game"` if the running game
  already has moves. `404` = unknown or disabled code. A card reader can use the same `POST`.
- The code is the only credential: at least 20 random characters. It can change the opponent and
  nothing else, and is disabled by removing it from the backend's configuration.

The board learns about it from its next `report`. While nobody has made the first move the
backend sets `poll_ms: 2000`, until the board was left alone for 10 minutes. The opponent
stays until another card is used; the first one is `easy`.

### 4.5 Later (not in v1)
- `POST /v1/games` – upload games played offline (PGN).
- Firmware OTA: an optional `fw_update` field in the `/hello` response.

## 5. Response

Every `200` from `/hello` and `/report` has this shape. `leds`, `poll_ms`, `game` and
`anim:"thinking"` and a `trail` without `times` describe the current screen and are repeated in
every response while they apply; `voice`, the other `anim` values and a `trail` with `times` are
one-shot and only sent at the transition:

```json
{
  "state": "await_opponent_sync",
  "commit": true,
  "leds": [{"sq":"e7","c":"#0080FF"},{"sq":"e5","c":"#0080FF","fx":"blink"}],
  "voice": [{"sys":"opponent_moved"},{"ai":"v_123"}],
  "anim": null,
  "trail": {"path":["e7","e6","e5"],"c":"#0080FF"},
  "poll_ms": null,
  "game": {"id":"g_20261213_01","fen":"rnbqkbnr/pppp1ppp/8/4p3/4P3/8/PPPP1PPP/RNBQKBNR w KQkq - 0 2",
           "side":"w","mode":"vs_ai","level":1},
  "settings": null
}
```

| Field | Required | Meaning |
|---|---|---|
| `state` | yes | See [§6](#6-states). Informational: firmware must not branch on it (except for logging); the simulator shows it |
| `commit` | yes | `true` = the backend has absorbed the events of **this request** into a new base. The board deletes those events from its buffer (events that happened while the request was in flight stay) |
| `leds` | yes | Full frame. `fx`: see below, default `"solid"`; firmware shows a value it does not know as solid. Squares not listed are off |
| `voice` | no | Ordered list of clips: `{"sys":"<key>"}` (pre-recorded, see `system-voices.md`) or `{"ai":"<id>"}` (fetch via `/v1/voice/{id}`). **Present** → stop whatever is playing and play this list. **Absent / null** → leave current playback alone. `[]` → stop playback |
| `anim` | no | Built-in firmware animation, played instead of `leds` until done, see below |
| `trail` | no | A light that runs along `path` (2–8 squares, first to last) in color `c`, on top of `leds`: about 1 s, then 0.5 s pause. `times` = how often; without it for as long as the screen is shown |
| `poll_ms` | no | If set, the board sends a `report` with no new input after this many ms even if nothing changed (e.g. AI still thinking, or waiting for a character card before the first move, §4.4). Absent = don't poll |
| `game` | no | Current game, `null` when no game is active. `side` = the side the player at the board controls (`"w"`/`"b"`; `two_player`: the side to move). `mode` = `"vs_ai"` / `"two_player"`. `level` = 0 easy, 1 strong, 2 beginner (not in order of strength). `flip`: see §3. Used for offline takeover |
| `settings` | no | `{"volume":0-10,"brightness":0-100}`. Absent = unchanged. Firmware stores them in NVS |

Light effects. The times are a guideline; the simulator shows them (`simulator/js/main.js`).

| | Value | What it looks like |
|---|---|---|
| `fx` | `solid` | Steady |
| | `blink` | On and off, 0.4 s each |
| | `breathe` | Slowly between half and full brightness |
| | `glow` | One soft second (0 → 75 % → 0), then dark; again every 20 s. Counts from the moment the lights changed |
| `anim`, loops | `thinking` | A blue light circles in the middle until the next response |
| `anim`, once | `ready` | All squares with a piece flash white three times (~1.7 s) |
| | `start` | A green wave from the buttons to the far side (~1.5 s) |
| | `celebrate` | Rainbow over the whole board (~3 s) |

A one-shot `anim` or `trail` plays to its end even if the next response arrives (polling), unless
that response has different `leds`, its own `anim` or its own `trail`.

## 6. States

| State | Meaning |
|---|---|
| `setup` | Guiding the initial setup: green = piece missing, blinking red = square should be empty. `choose_side` follows when it is complete. Also sent in the middle of a game while three or more pieces are off their squares: `game` is still the running game, which goes on if its position is restored |
| `choose_side` | All pieces are in place: white light on the side where the white pieces should stand, see §4.2 |
| `await_player` | Player's turn. The legal squares of a lifted piece are green. A press confirms the move |
| `opponent_thinking` | Engine still computing; response carries `poll_ms` and usually `anim:"thinking"` |
| `await_opponent_sync` | Opponent move shown: blue = piece to move, blinking blue = where to, and a blue `trail` until the piece is lifted. A piece to be captured blinks red first. Detected automatically from `occ` + `events` (see below) |
| `out_of_sync` | After a press during that tidying: guidance back to the running game. Otherwise other pieces are out of place while the opponent's move waits (knocked over, wrong piece moved). Green/red guidance to the position after that move |
| `menu`, `promotion_select` | Reserved, not sent. v1 always promotes to a queen (voice `promote_queen`) |
| `game_over` | Checkmate or draw. A win shows a smile in yellow, a defeat the king in red. Moving a piece leads to `setup` |

**Captures need events.** With the opponent's capture, lifting the capturing piece already
gives the expected `occ` (origin empty, target still occupied). The backend therefore waits
for a `place` on the target *after* the `lift` of the origin. The same rule picks the victim
of the player's own capture. If an event was missed, a clock press with a matching `occ`
settles it for the opponent's move.

**Promotion.** Swapping the pawn for a queen on the promotion square is not `out_of_sync`,
even though the backend is already waiting for the opponent's move.

**Takeback.** Every square whose piece changes back needs a `place` event, so that two
swapped pieces do not pass as the old position. A legal move always wins over a takeback.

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
| 5xx (also when a board sends too many requests) / timeout / network | – | Retry the same request (same `seq`) with backoff 1 s, 2 s, 4 s … max 8 s; local "connecting" effect |

## 8. Firmware behaviour rules (the simulator must follow them too)

1. **One request in flight** (`/hello` or `/report`; one `/voice` download may run in
   parallel). Changes that happen meanwhile are queued and go in the next
   `report`. Knob rotations during that time are summed into one `delta`.
2. **Debounce** every square (buttons: §4.2): a change counts only after it is stable for ~80 ms.
3. **Timeouts:** 10 s for `/hello` and `/report` (Cloud Run cold start), 12 s for `/voice`.
   If no response after 0.5 s, show the local "waiting" effect.
4. **Offline takeover** (later, not in the first version, see `../decisions.md`; until then the
   board only plays `sys:offline_mode` and keeps retrying)**:** after ~30 s of failed retries, play `sys:offline_mode` and
   continue locally from the last `game` (fen, side, mode, level). While no local game is
   running, retry `/hello` with `reason:"resync"` every 15 s or so. Button presses made
   offline are not queued. In v1 that game stays
   local until it ends; it is not merged back into the backend mid-game.
   **Reuse the connection.** Keep the HTTPS connection open between requests: a new TLS
   handshake costs several round trips. If a reused connection turns out to be closed, open a
   new one and send the same request again (same `seq`).
5. **Idle:** firmware dims LEDs on its own after a few minutes without changes. No heartbeat.
6. **Voice:** system clips play from flash by key. If a key is unknown (older
   `voice_pack`), skip it.
7. **Local light:** when a piece is lifted, light its square in soft yellow (`#664C00`, steady) at once,
   without waiting for the response. It goes off when the piece is put back, or with the first
   response to a request that was built after the lift. If the backend's frame already lights that
   square, that light stays, except for `glow`.

## 9. Versioning

- Additive optional fields do not change `proto`. Clients ignore unknown fields.
- Breaking changes bump `proto` and the path (`/v2/`).
- Adding system voice keys bumps `voice_pack`; the backend only sends keys the board's
  `voice_pack` has.
