# AGENTS.md

Guidance for AI agents working in this repo.

## Project
Smart chessboard gift. Board = dumb I/O (ESP32-S3), logic = Go backend, hosted on the owner's k0s cluster
(pending review, see `docs/deploy-k0s.md`).
Design source of truth lives outside the repo (project plan); repo-level decisions go in `docs/decisions.md`.

## Rules
- Monorepo: `firmware/`, `backend/`, `simulator/` (browser board), `docs/`. Do not add top-level dirs without a reason.
- Protocol changes must update `docs/protocol/`, firmware, backend and simulator in the same PR.
- Board always sends full state; backend always returns a full LED frame (idempotent).
- Secrets stay in the backend only. Never commit tokens or Wi-Fi credentials.
- Don't pick a framework/library listed as open in `docs/decisions.md` without asking.
- Prefer the smallest playable version over extra features.
- Branch + PR for every change; the owner reviews and merges.

## Checks
- Backend: `cd backend && go vet ./... && go test ./...` (validates against `docs/protocol/schema`)
- Simulator: `cd simulator && npm test`
- Strip driver: `firmware/components/sensor_strip/host_test/run.sh` (needs only a C compiler)
- Board protocol logic: `firmware/components/board_link/host_test/run.sh` (needs `IDF_PATH`)
- Board lights against the simulator: `firmware/components/lights/host_test/run.sh` (needs `IDF_PATH` and Node.js)
- Sound mixer: `firmware/components/sound/host_test/run.sh` (needs a C compiler and Python)
- Main firmware against the Go backend in QEMU: `firmware/board/test/e2e_qemu.py`
- Firmware build: see `firmware/README.md` (ESP-IDF v5.5.7, Docker works)

## Conventions
- Code comments and commit messages in English.
- Discussion with the owner in Traditional Chinese. The owner is a backend engineer
  but new to hardware: explain wiring, part numbers and safety notes for hardware changes.
