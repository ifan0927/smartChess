# smartChess

A physical chessboard for a kid to play against an AI, with no screen. The board
(ESP32-S3) only does I/O: Hall sensors, LEDs, buttons, speaker. Game logic, engines
and voice live in a Go backend on Cloud Run, with state in Firestore.

```
[Board ESP32-S3] --HTTPS POST--> [Go backend @ Cloud Run] --> [Firestore]
```

## Layout

| Path | What |
|---|---|
| `firmware/` | Board firmware (ESP32-S3; ESP32-C3 for early experiments) |
| `backend/` | Go backend: rules, board-state tracking, engines, voice |
| `simulator/` | Browser board simulator with an in-browser mock backend (no build step) |
| `docs/protocol/` | Board <-> backend protocol (single source of truth) |
| `docs/` | Design notes and decisions |

## Status

Skeleton only. Framework choices are still open, see `docs/decisions.md`.
Target: playable minimum version before 2027-02-06.
