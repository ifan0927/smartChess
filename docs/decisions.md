# Decisions

## Settled
- Board MCU: ESP32-S3 N16R8 (ESP32-C3 for experiments). No Raspberry Pi.
- Backend: Go on Cloud Run `asia-east1`, Firestore for state.
- v1 move confirmation: physical confirm button.

## Open
- [ ] Firmware framework (Arduino / ESP-IDF / PlatformIO / other)
- [ ] Offline engine + rules library on the ESP32
- [ ] Backend layout / HTTP framework, deploy tooling
- [ ] Square size, magnet, panel thickness, DRV5033 AJ vs FA (after phase 1 experiments)
