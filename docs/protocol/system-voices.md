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
| `offline_mode` | 現在沒有網路，我們用離線模式下。 | Offline takeover / offline boot |
| `need_adult` | 棋盤需要大人幫忙設定一下喔。 | 401 / 426 / setup problem |
| `resume_ask` | 要繼續上一盤嗎？ | Unfinished game found at `/hello` |
| `pick_by_piece` | 把一顆棋子放到亮燈的格子來選，再按一下按鈕。 | Opening a piece menu |
| `pick_by_button` | 按一下換下一個，按住就選它。 | Opening the in-game menu |
| `confirm_ask` | 確定嗎？ | Before resigning or dropping a game |
| `menu_resume` | 繼續上一盤 | Menu option |
| `menu_new_game` | 開新的一盤 | Menu option |
| `menu_mode_vs_ai` | 跟電腦下 | Menu option |
| `menu_mode_two_player` | 雙人對下 | Menu option |
| `menu_mode_grandparent` | 阿公阿嬤模式 | Menu option |
| `menu_level_easy` | 簡單 | Menu option |
| `menu_level_normal` | 普通 | Menu option |
| `menu_level_hard` | 困難 | Menu option |
| `menu_side_white` | 你下白棋 | Menu option |
| `menu_side_black` | 你下黑棋 | Menu option |
| `menu_hint` | 幫我想 | In-game menu |
| `menu_undo` | 悔棋 | In-game menu |
| `menu_resign` | 認輸 | In-game menu |
| `menu_volume` | 音量 | Not used for now (settings move to the parents' web page) |
| `menu_brightness` | 亮度 | Not used for now |
| `menu_back` | 回到棋局 | In-game menu |
| `setup_start` | 請照著燈號把棋子擺好。 | Entering `setup` |
| `setup_ready` | 擺好了！按一下按鈕開始。 | Setup complete |
| `your_turn` | 輪到你了。 | Optional cue after sync |
| `not_finished` | 你還沒走完喔。 | Confirm with no move / piece still lifted |
| `illegal_move` | 這步不能走喔，把棋子放回去再試一次。 | Illegal move |
| `opponent_moved` | 換我了，幫我把亮燈的棋子移過去。 | Opponent move shown |
| `out_of_sync` | 棋盤跟我記得的不一樣，照燈號擺回去。 | Entering `out_of_sync` |
| `promote_queen` | 升變成皇后！記得把兵換成皇后喔。 | Promotion (v1 always queen) |
| `check` | 將軍！ | Check |
| `win` | 將死！你贏了！ | Player wins |
| `lose` | 將死，這盤我贏了。再來一盤吧！ | Player loses |
| `draw` | 和棋！ | Any draw |
| `resigned` | 好，這盤先到這裡。 | Player resigned |
| `undo_done` | 已經退回去了，照燈號擺好。 | After undo |
