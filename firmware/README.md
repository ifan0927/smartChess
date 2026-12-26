# firmware

Board firmware. Target: ESP32-S3 N16R8 (experiments on ESP32-C3-DevKitM-1).

Responsibilities: read 64 Hall sensors (via MCP23017), drive 64 WS2812B LEDs,
read the confirm button (press / 1 s hold), play audio over I2S, talk to the backend over HTTPS,
offline fallback play.

Not scaffolded yet: framework is undecided (see `../docs/decisions.md`).
