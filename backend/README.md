# backend

棋盤的 Go 後端：棋規、盤面追蹤、選單、AI 對手、LED 畫面。協定見 [`docs/protocol/`](../docs/protocol/README.md)。

## 在本機玩

需要 Go 1.24 以上。

```bash
cd backend
go run ./cmd/server -dev
# 打開 http://localhost:8080/simulator/
```

`-dev` 會一起提供模擬棋盤，並接受 `sim-` 開頭的棋盤用 token `dev` 連線；預設只聽 localhost。
對局存在 `backend/.data/`，重開後端也能接續。

想要比較強的對手就裝 Stockfish（`brew install stockfish`），後端啟動時會自動找到；沒有的話用內建的小引擎。

| 參數 / 環境變數 | 說明 |
|---|---|
| `-engine` / `ENGINE` | `auto`（預設）、`builtin`，或 Stockfish 的路徑 |
| `-ai-delay 3s` | 讓電腦至少想這麼久，用來試「思考中」的畫面 |
| `-data` / `DATA_DIR` | 存檔目錄，`memory` = 不存檔 |
| `-addr` / `PORT` | 監聽位址 |
| `BOARD_TOKENS` | `棋盤id:token,棋盤id:token`。沒有 `-dev` 時必填 |
| `CORS_ORIGINS` | 允許的模擬器來源，逗號分隔（`-dev` 時 localhost 都可以） |

## 結構

```
cmd/server          啟動、設定、-dev 時提供模擬器檔案
internal/protocol   協定的型別與檢查
internal/rules      棋規（包一層 notnil/chess）：合法棋步、盤面 bitmap、終局判斷
internal/game       狀態機：選單、擺棋、判斷棋步、同步、悔棋、LED。沒有 I/O
internal/engine     對手：Stockfish（UCI）、內建引擎、背景思考
internal/store      儲存介面：記憶體、檔案（之後加 Firestore）
internal/httpapi    /v1 端點、驗證、CORS
```

每個請求都是「讀狀態 → 處理 → 存狀態」，記憶體裡只有正在跑的引擎搜尋，instance 被回收也能接續。
存檔用版本號檢查，兩個 instance 同時寫同一塊棋盤時，後到的會回 503 讓棋盤重送。

## 規則重點

- **只看得到有沒有棋子**：玩家按確認時，找出走完後 `occ` 相同的合法棋步；吃子另外要求 events 裡「拿起自己的棋子之後，目標格又放下」。
- **選單不需要旋鈕**：對局前把任一顆棋子放到亮燈的格子選，按確認；對局中長按確認鍵開選單，短按換選項、長按選定。
- **悔棋**：對電腦時退到玩家的上一步，逐步亮燈引導擺回去；雙人時退一步。
- **和棋**：逼和、子力不足、同一局面三次、五十步，都自動結束。
- **升變**一律升后。

| 難度 | Stockfish | 內建引擎 |
|---|---|---|
| 簡單 | Skill 0、深度 1 | 深度 1，評分加很大的亂數 |
| 普通 | Skill 4、深度 5 | 深度 2，加一點亂數 |
| 困難 | Skill 12、300 ms | 深度 4（最多 2 秒） |

強度是先猜的，等實際下過再調（`internal/engine/stockfish.go`、`builtin.go`）。

## 測試

```bash
go test ./...
```

`internal/httpapi` 的測試用一塊「有真棋子」的模擬棋盤走 HTTP，每筆訊息都用協定的 JSON Schema 驗證，
並檢查實體棋子和後端棋局一致；另外有 40 盤隨機對局，中間穿插走錯、悔棋、重開機和重新連線。

## 還沒做

AI 語音（`/v1/voice` 一律回 404）、Firestore、Cloud Run 部署、Maia、接 Lichess。
