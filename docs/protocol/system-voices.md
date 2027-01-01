# System voices (voice_pack 1)

Pre-recorded clips burned into the board's flash (`/voice/<key>.wav` on LittleFS,
16 kHz mono 16-bit WAV). The backend refers to them as `{"sys":"<key>"}`; the board
plays them locally, so they also work offline.
AI character lines are **not** here: they come from LLM + TTS via `GET /v1/voice/{id}`.

Rules:
- Keys are `snake_case` and never change meaning. Rewording a line is fine.
- Adding keys bumps `voice_pack` once a board with recordings exists. Until then pack 1 still grows. The backend only sends keys the board's
  `voice_pack` (from `/hello`) contains.
- The simulator ships the same files; until recordings exist it may read the text
  with the browser's speech synthesis.

| Key | Text (zh-TW, draft) | Used when |
|---|---|---|
| `hello` | 嗨！我們來下棋吧！ | Boot greeting (also offline) |
| `setup_start` | 請照著燈號把棋子擺好。 | Entering `setup`, or a press before it is complete |
| `choose_side` | 白棋在哪一邊？讓白光亮在白棋上，再按白色按鈕。 | All pieces are in place |
| `game_start` | （叮！）開始囉，白棋先走！ | A new game started and the player moves first. The recording begins with a chime |
| `game_start_black` | （叮！）開始囉，我先走，照著燈幫我移棋子。 | A new game started and the computer moves first |
| `opponent_beginner` | 這次跟剛學會下棋的對手下。 | After a character card |
| `opponent_easy` | 這次跟簡單的對手下。 | After a character card |
| `opponent_strong` | 這次跟厲害的對手下。 | After a character card |
| `opponent_family` | 這次跟家人一起下。 | After a character card |
| `illegal_move` | 這步不能走喔，把棋子放回去再試一次。 | Illegal move |
| `opponent_moved` | 換我了，照著燈幫我移棋子。 | Opponent move shown, except the first move of a game |
| `opponent_captures` | 我要吃這顆，先幫我拿走。 | The same, if the opponent captures |
| `your_turn` | 換你囉。 | The opponent's move was made on the board |
| `out_of_sync` | 有棋子跑掉了，照燈號擺回去。 | Entering `out_of_sync` |
| `promote_queen` | 升變成皇后！記得把兵換成皇后喔。 | Promotion (v1 always queen) |
| `check` | 將軍！ | Check |
| `win` | 將死！你贏了！ | Player wins |
| `lose` | 將死，這盤我贏了。再來一盤吧！ | Player loses |
| `draw` | 和棋！ | Any draw |
| `offline_mode` | 現在沒有網路，我們用離線模式下。 | Offline takeover / offline boot |
| `need_adult` | 棋盤需要大人幫忙設定一下喔。 | 401 / 426 / setup problem |

The keys of the menus, resume, resign and takeback were removed on 2026-12-31, before
anything was recorded. The characters' real names and voices are still open.
