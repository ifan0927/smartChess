# smartChess

A physical chessboard for a kid to play against an AI, with no screen. The board
(ESP32-S3) only does I/O: Hall sensors, LEDs, buttons, speaker. Game logic and engines
live in a Go backend, planned to run on a k0s cluster behind a Cloudflare Tunnel
(`docs/deploy-k0s.md`).

```
[Board ESP32-S3] --HTTPS POST--> [Cloudflare Tunnel] --> [Go backend @ k0s] --> [JSON files]
```

## Layout

| Path | What |
|---|---|
| `firmware/` | Board firmware (ESP32-S3; ESP32-C3 for early experiments) |
| `hardware/` | PCB designs (KiCad), fabrication files, bring-up notes |
| `backend/` | Go backend: rules, board-state tracking, engines |
| `simulator/` | Browser board simulator with an in-browser mock backend (no build step) |
| `docs/protocol/` | Board <-> backend protocol (single source of truth) |
| `docs/` | Design notes and decisions |

## Status

First playable version: Go backend + browser board simulator (`cd backend && go run ./cmd/server -dev`).
Not deployed yet; the firmware has no sensors or LEDs connected so far. Open choices: `docs/decisions.md`.
Target: playable minimum version before 2027-02-06.
