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

## Open
- [ ] Firmware framework (Arduino / ESP-IDF / PlatformIO / other)
- [ ] Offline engine + rules library on the ESP32
- [ ] Deploy tooling (Cloud Run, Firestore store), Maia
- [ ] Magnet, panel thickness, DRV5033 AJ vs FA (after testing the first sensor strip)
- [ ] Sensor strip v0.2 (`hardware/sensor-strip/`), pending review:
  one MCP23017 per 8-cell strip (addresses 0x20-0x27, GPA7/GPB7 unused because they are output only),
  8-pin daisy chain, FA in cells 1-4 and AJ in cells 5-8 so the first strip settles the FA/AJ question
- [ ] Main board v0.2 (`hardware/main-board/`), pending review and not built yet: socketed Waveshare
  ESP32-S3-DEV-KIT-N16R8-M, all other parts factory soldered, MAX98357A on the board (optional BOM without
  sound), one 2-pin screw terminal per push button (white = confirm on GPIO4, black = choose on GPIO8;
  two real buttons decided by the owner 2026-12-31, replacing the copper foil). Pin map in its README.
