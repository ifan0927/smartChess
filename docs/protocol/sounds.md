# Sounds (voice_pack 1)

The board does not speak: every event has a short sound, one melody per meaning. Sounds that
belong to the opponent are played by the opponent's own instrument. There is no music and no
speech (decided 2027-01-01).

The files are `firmware/board/sounds/<set>/<key>.wav` (16 kHz, mono, 16-bit) and are written to
the board's flash. There are two sets with the same sounds: `low` (in use) and `mid`, five
semitones higher, in case the small speaker is too weak for `low`. Origin and license:
`firmware/board/sounds/README.md`.

The backend refers to a sound as `{"sys":"<key>"}` in the field `voice`. That name, `sys` and
`voice_pack` date from the time of the spoken lines and stay.

Rules:
- Keys are `snake_case` and never change meaning. Changing how a sound sounds is fine.
- Adding keys bumps `voice_pack` once a board with these files is in use. Until then pack 1 still
  grows. The backend only sends keys the board's `voice_pack` (from `/hello`) contains.

## Played by the board itself

At once and without the backend, also offline.

| Key | Meaning | Played when |
|---|---|---|
| `boot` | 開機 | Power-on |
| `lift` | 拿起棋子 | A piece is lifted (debounced) |
| `place` | 放下棋子 | A piece is put down (debounced) |
| `press` | 按下按鈕 | Either button |
| `offline_mode` | 網路斷了 | The board goes offline |
| `online` | 網路好了 | The first answer after that |
| `need_adult` | 請大人幫忙 | 401 / 426 |

In free play (§8.9 of the README) the board also plays `player_captures_family`, `game_start_family` and
`win_family` itself, and neither `offline_mode` nor `online`.

## Sent by the backend

| Key | Meaning | Played when |
|---|---|---|
| `setup_1` … `setup_8` | 擺對一顆棋子 | Setup: a missing square got its piece. One note higher for every piece, again from the start after eight |
| `choose_side` | 選白棋在哪一邊 | All pieces are in place |
| `illegal_move` | 這步不能走 | Illegal move. In check, `check_<who>` follows |
| `out_of_sync` | 有棋子跑掉了 | Entering `out_of_sync`, or a press while pieces are gone |
| `promote_queen` | 升變成皇后 | State `promote`: the pawn waits to be exchanged (v1 always queen). Again with the choose button |
| `draw` | 和棋 | Any draw |

With the opponent's instrument: `<who>` is `beginner` (glockenspiel), `easy` (marimba), `strong`
(ocarina) or `family` (hand chimes), the opponent of the running game.

| Key | Meaning | Played when |
|---|---|---|
| `opponent_<who>` | 對手打招呼 | After a character card. The card `two` uses `opponent_family` |
| `game_start_<who>` | 開局 | A new game started. About 2.5 s: the computer's first move waits for it (`poll_ms`, §4.2 of the README) |
| `opponent_moved_<who>` | 對手走棋 | Opponent move shown. Not for `family` |
| `opponent_captures_<who>` | 對手要吃子 | The same, if the opponent captures. Not for `family` |
| `your_turn_<who>` | 換你走 | The opponent's move was made on the board. `family`: a move was confirmed |
| `check_<who>` | 你被將軍 | Instead of `your_turn_<who>` in check, together with `anim:"check"` |
| `player_captures_<who>` | 你吃子 | The player's capture was confirmed |
| `player_checks_<who>` | 你將軍對手 | The player's move gives check. Not for `family`, which plays `check_family` |
| `win_<who>` | 你贏了 | Player wins; `family`: checkmate |
| `lose_<who>` | 你輸了 | Player loses. Not for `family` |
