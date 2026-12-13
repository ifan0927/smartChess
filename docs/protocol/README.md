# Board <-> backend protocol (v1, draft)

Any change here must be mirrored in `firmware/` and `backend/` in the same PR.

## Conventions
- Squares: `a1` = bit 0 ... `h8` = bit 63. `occ` is a 64-bit occupancy bitmap (hex string).
- Board always sends full state, never diffs.
- Response always carries the full LED frame; squares not listed are off.
- Every request: `board_id` + token headers, HTTPS only (root CA pinned in firmware).
- Transport is abstracted: v1 is HTTP POST + keep-alive.

## Messages
```jsonc
// Board -> backend
POST /hello  {"board_id":"nephew-01","fw":"0.1.0"}
POST /move   {"board_id":"nephew-01","seq":42,"occ":"0x...",
              "events":[{"sq":"f3","op":"lift"},{"sq":"e5","op":"lift"},{"sq":"e5","op":"place"}]}
POST /input  {"src":"knob","event":"rotate","delta":1}   // knob: rotate/press/long; clock: press/long

// Backend -> board (response body)
{"leds":[{"sq":"e7","c":"#FFB000"}],"voice_id":"v_123","state":"await_opponent_sync"}

GET /voice/{id}  -> 16 kHz mono PCM/WAV, streamed
```
Move responses return immediately; voice is fetched separately.
