# Decisions

## Settled
- Board MCU: ESP32-S3 N16R8 (ESP32-C3 for experiments). No Raspberry Pi.
- Backend: Go on Cloud Run `asia-east1`, Firestore for state.
- v1 move confirmation: physical confirm button.
- Board <-> backend protocol v1 (2026-12-13), see `protocol/README.md`:
  single `POST /v1/report` for every change + `POST /v1/hello` + `GET /v1/voice/{id}`;
  `boot_id` + `seq` for idempotent retries; `commit` flag clears the board's event buffer;
  bearer token + `X-Board-Id`; v1 always promotes to queen.
- Voice is split: pre-recorded system voices in flash (`protocol/system-voices.md`, work offline)
  and AI character lines via LLM + TTS fetched from the backend.
- Offline: every response carries the current `game` so the board can take over locally;
  an offline game is not merged back mid-game in v1.
- Square size 40 mm; skip the breadboard experiment and test on the first sensor strip PCB (2026-12-25).
- Backend (2026-12-25, proposed with the first version): standard library `net/http`, no
  framework; `notnil/chess` for the rules; storage behind an interface (local JSON files now,
  Firestore later). The state is loaded and saved on every request.
- Draws by threefold repetition and the fifty-move rule end the game automatically.
- Opponent: Stockfish when installed, otherwise a small built-in engine (also the fallback).
- No knob (accepted 2026-12-26). Volume and brightness use defaults until the parents' web page.
- Simpler play flow for a child (I-Fan, 2026-12-31), replaces the menus of 2026-12-26:
  - Every power-on is a new game; a network loss still continues the game (resync).
  - A press confirms every move, no automatic acceptance. One button, no long press.
  - No menus: the opponent comes from a character card, everything else from the pieces
    (`protocol/README.md` §4.2). No resign, no "normal" level, no grandparent mode.
  - Three LED colors, see `led-colors.md` (basis for the printed guide). Legal squares light
    up in every mode.
- No help button (I-Fan, 2026-12-31): a press without a move does nothing. The code stays
  behind the backend option `-hints`. Legal squares and the other guidance stay.
- No offline play in the first version (I-Fan, 2026-12-31). Instead the board stores the
  nephew's home Wi-Fi and the parents' phone hotspots (the firmware keeps up to 5).
- The player's side is chosen on the card's web page, white by default (proposed 2026-12-31,
  I-Fan to try). It replaces the hidden gesture with the black king.
- Character cards (I-Fan, 2026-12-31): read by the parents' phones (NFC, web page of the
  backend), not wired to the board. A separate reader may follow and use the same endpoint.

## Open
- [ ] Firmware: dim the LEDs when nobody plays (proposed: dim after 5 min, off after 30 min, back at
  the first touch, the game stays). Do it when the main firmware drives the strip LEDs.
- [ ] Firmware framework (Arduino / ESP-IDF / PlatformIO / other)
- [ ] Offline engine + rules library on the ESP32
- [ ] Deploy tooling (Cloud Run, Firestore store), Maia
- [ ] Magnet, panel thickness, DRV5033 AJ vs FA (after testing the first sensor strip)
- [ ] Sensor strip v0.2 (`hardware/sensor-strip/`), pending review:
  one MCP23017 per 8-cell strip (addresses 0x20-0x27, GPA7/GPB7 unused because they are output only),
  8-pin daisy chain, FA in cells 1-4 and AJ in cells 5-8 so the first strip settles the FA/AJ question
