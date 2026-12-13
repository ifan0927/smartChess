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

## Open
- [ ] Firmware framework (Arduino / ESP-IDF / PlatformIO / other)
- [ ] Offline engine + rules library on the ESP32
- [ ] Backend layout / HTTP framework, deploy tooling
- [ ] Square size, magnet, panel thickness, DRV5033 AJ vs FA (after phase 1 experiments)
