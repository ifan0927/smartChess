# Decisions

## Settled
- Board MCU: ESP32-S3 N16R8 (ESP32-C3 for experiments). No Raspberry Pi.
- Backend: Go. Hosting was Cloud Run `asia-east1` + Firestore, being replaced, see the next point.
- Hosting (2027-01-01, **pending I-Fan's review**): I-Fan's own k0s cluster behind a new Cloudflare
  Tunnel at `chess.fanofcode.online`, state in JSON files on a volume. Not deployed yet; a trial is planned for
  mid-January. How: `deploy-k0s.md`.
  - Why: no cold start, and the file store is enough, so no Firestore code. Accepted: one node, so
    maintenance interrupts the service (the board retries), and a restore can lose a day of states.
  - Always one replica (`Recreate`): the file store and the rate limits live in one process.
  - Rate limits count per board, per card and for everybody else together, never per IP, because a
    tunnel hides the addresses. A limited board gets a 503, which it already retries (protocol §7).
  - One engine search at a time over all boards. Stockfish 16.1, because newer versions need more memory.
  - Easy to go back: the image runs anywhere, storage is still behind an interface.
- v1 move confirmation: physical confirm button (two buttons since 2026-12-31, see below).
- Board <-> backend protocol v1 (2026-12-13), see `protocol/README.md`:
  single `POST /v1/report` for every change + `POST /v1/hello`;
  `boot_id` + `seq` for idempotent retries; `commit` flag clears the board's event buffer;
  bearer token + `X-Board-Id`; v1 always promotes to queen.
- Sound effects only (I-Fan, 2027-01-01): no spoken lines, no AI voice, no music. Replaces the
  split into system voices and AI lines. Catalog: `protocol/sounds.md`.
  - I-Fan picked the chimes set at the low pitch, made from CC0 recordings (`firmware/board/sounds/`).
    The same set five semitones higher is included in case the speaker is too weak.
  - Plain WAV data in a flash partition of its own (about 3.5 MB), read in place: no decoder and no file system.
- Lights (I-Fan, 2027-01-01, picked in a demo with 28 effects): lift = closing ring, place = cross, capture =
  splinters, check = ring closing on the king, thinking = circle, win = fireworks and a smile, start = two
  armies meet, power-on = sunrise, idle = fireflies. Table: `led-colors.md`; formulas: `simulator/js/effects.js`.
  - Chosen by Claude to replace words, pending review: crown + exchange for a promotion, face with a straight mouth
    for a draw, the winner's pieces in a two-player game, Wi-Fi sign, exclamation mark.
  - Decoration is purple or pink, which mean nothing, and never covers a light that means something.
- Two-player card `two` (**proposed 2027-01-01, not confirmed by I-Fan**): no press per move, no judging, effects
  only, made by the board itself. The `family` card stays for learning together. Protocol §8.9. To undo it: remove the card.
- Offline: every response carries the current `game` so the board can take over locally;
  an offline game is not merged back mid-game in v1.
- Square size 40 mm; skip the breadboard experiment and test on the first sensor strip PCB (2026-12-25).
- Backend (2026-12-25, proposed with the first version): standard library `net/http`, no
  framework; `notnil/chess` for the rules; storage behind an interface (local JSON files now,
  Firestore later). The state is loaded and saved on every request.
- Draws by threefold repetition and the fifty-move rule end the game automatically.
- Opponents (2027-01-01, **pending I-Fan's review**): Maia-3 instead of Stockfish, because it plays and errs
  like a person and varies. Three computer characters (`beginner`, `easy`, `strong`) with five steps each on one shared
  ladder; a game keeps the strength it started with. Measurements, source and license: `opponents.md`.
- Opponent before that, still the alternative: Stockfish when installed, otherwise a small built-in engine (also the fallback). The deployed
  backend must include Stockfish: the built-in "strong" level repeats its openings.
- No knob (accepted 2026-12-26). Volume and brightness are on the parents' settings page.
- Simpler play flow for a child (I-Fan, 2026-12-31), replaces the menus of 2026-12-26:
  - Every power-on is a new game; a network loss still continues the game (resync).
  - A press confirms every move, no automatic acceptance. No long press.
  - No menus: the opponent comes from a character card, everything else from the pieces
    (`protocol/README.md` §4.2). No resign, no "normal" level, no grandparent mode.
  - One meaning per LED color, see `led-colors.md` (basis for the printed guide). Legal squares light
    up in every mode.
- No help button (I-Fan, 2026-12-31): a press without a move does nothing. The code stays
  behind the backend option `-hints`. Legal squares and the other guidance stay.
- No offline play in the first version (I-Fan, 2026-12-31). Instead the board stores the
  nephew's home Wi-Fi and the parents' phone hotspots (the firmware keeps up to 5).
- Two buttons (I-Fan, 2026-12-31, after trying the demo): white = confirm, black = choose. White light
  means "press the white button". The black one moves the light to the side where the white
  pieces stand, or shows the last move again; it can never change a running game.
  - The player always sits at the buttons. With black in front the backend turns the squares
    (`flip`), so nobody has to turn the board.
  - A soft yellow glow on the player's pieces says whose turn it is.
  - This replaces choosing the side on the card's web page.
  - Electrical: `protocol/README.md` §4.2; main board v0.2 has GPIO 4 (confirm) and GPIO 8 (choose).
- Character cards (I-Fan, 2026-12-31): read by the parents' phones (NFC, web page of the
  backend), not wired to the board. A separate reader may follow and use the same endpoint.
- Parents' settings page (I-Fan, 2027-01-01, after the mockup): a web page of the backend for the home
  screen of the parents' phones, opened with its own NFC card (`protocol/README.md` §4.5). Strength of
  the three opponents, volume, brightness, last sign of the board. No login: the secret is in the
  address, because home-screen pages on the iPhone do not share storage with Safari. Not on it:
  Wi-Fi (the board is offline then). Maybe later: changing the opponent, quiet hours, past games.
- Firmware framework (2026-12-26, chosen by Claude, pending I-Fan's review): ESP-IDF v5.5 in C.
  Maintained by Espressif, same code for C3 and S3, builds from the command line or Docker.

## Open
- [ ] Firmware: apply `settings.brightness` when the main firmware drives the strip LEDs (it is only
  stored so far), and check that the darkest step is still visible through the wood.
- [ ] Try the settings page on a real iPhone: NFC card, "Add to Home Screen", volume on the speaker.
- [ ] Sound: listen on the real speaker, choose between `low` and `mid`, set the volume.
- [ ] Firmware, lights. The main firmware only prints the lights so far; `board_link` already parses `leds`, `fx`,
  `trail`, `anim`, `anim_at` and free play. Still to do, in this order:
  1. Drive the strips from the main firmware (the driver exists in the strip test). Plain `leds` are enough to play.
  2. A frame loop (about 30 per second) next to the sensor scan. Measure how long it takes to send 64 LEDs.
  3. `fx` and `trail` (`simulator/js/lights.js`), then the `anim` values and the board's own effects
     (`simulator/js/effects.js` in C; the host test can compare both). Keep `strip_render()` and its 1.2 A limit.
  4. Which light wins, capture detection, no effect for a piece put back (protocol §8.8).
  5. Free play: buttons, start position, sounds, state in NVS (protocol §8.9).
  6. Idle after 5 and 30 minutes, Wi-Fi sign and exclamation mark.
  7. On the real board: purple and pink through the wood, brightness, dots beside the pieces.
- [ ] Network delay. Every light after a lift comes from the backend: 80 ms debounce + one round trip.
  The backend itself needs 2–4 ms for it (measured locally, without Firestore); the round trip from
  the nephew's home is unknown. PR 8 already reuses the HTTPS connection. Proposed, in this order:
  1. Done 2027-01-01: firmware lights the lifted square softly in yellow at once, until the
     response arrives (`protocol/README.md` §8). Still open: dim the white square on a press.
  2. If it still feels slow: the response at the start of a turn also carries the legal squares of
     every piece (`"legal":{"e2":["e3","e4"]}`, below 1 KB in normal positions), and the firmware lights them
     without asking. The backend's next response stays the authority.
- [ ] Offline engine + rules library on the ESP32
- [ ] Confirm the move to k0s, then deploy and measure memory and the round trip from a real board.
- [ ] Opponents: compare the Maia model with the official file, tune the steps with the nephew.
- [ ] Firmware checks no certificate dates (ESP-IDF default), so it needs no clock. Turning that on needs
  SNTP first (`deploy-k0s.md`).
- [ ] Magnet, panel thickness, DRV5033 AJ vs FA (after testing the first sensor strip)
- [ ] Sensor strip v0.2 (`hardware/sensor-strip/`), pending review:
  one MCP23017 per 8-cell strip (addresses 0x20-0x27, GPA7/GPB7 unused because they are output only),
  8-pin daisy chain, FA in cells 1-4 and AJ in cells 5-8 so the first strip settles the FA/AJ question
