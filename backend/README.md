# backend

棋盤的 Go 後端：棋規、盤面追蹤、AI 對手、角色卡、LED 畫面。協定見 [`docs/protocol/`](../docs/protocol/README.md)。

## 在本機玩

需要 Go 1.24 以上。

```bash
cd backend
go run ./cmd/server -dev
# 打開 http://localhost:8080/simulator/
```

`-dev` 會一起提供模擬棋盤，並接受 `sim-` 開頭的棋盤用 token `dev` 連線；預設只聽 localhost。
棋盤狀態存在 `backend/.data/`，重開後端也能接續；重開「棋盤」則一律是新的一盤。

### 對手用 Maia

正式的對手是 [Maia](../docs/opponents.md)，會像真人一樣犯錯。本機要另外下載（約 100 MB，不要 commit）。Apple 晶片的 Mac，macOS 14 以上：

```bash
mkdir -p ~/maia && cd ~/maia
curl -LO https://github.com/ekedal/maia3-uci/releases/download/v0.1.1/maia3-uci-0.1.1-macos-aarch64.zip
echo "463afd3c9d940d6278cd5d5b655ee8b7488b51c26c0280bd73351f687200f58d  maia3-uci-0.1.1-macos-aarch64.zip" | shasum -a 256 -c -
unzip maia3-uci-0.1.1-macos-aarch64.zip

# 回到 repo 的 backend 目錄
OPPONENT_BEGINNER=3 go run ./cmd/server -dev -maia ~/maia
```

log 出現 `using Maia` 就對了。沒有指定 Maia 時用 Stockfish（`brew install stockfish` 後會自動找到），再沒有就用內建的小引擎。

| 參數 / 環境變數 | 說明 |
|---|---|
| `-engine` / `ENGINE` | `auto`（預設）、`builtin`，或 Stockfish 的路徑 |
| `-maia` / `MAIA_DIR` | 解壓縮後的 maia3-uci 目錄。有設就由 Maia 下棋 |
| `OPPONENT_BEGINNER`、`OPPONENT_EASY`、`OPPONENT_STRONG` | 三種對手的強度，1 到 5，預設 3、2、1。爸媽在設定頁選過的棋盤，以設定頁為準。下一盤開始生效，對照見 [`opponents.md`](../docs/opponents.md) |
| `-hints` / `HINTS=1` | 沒動棋子時按一下會提示該走哪一步（預設關閉） |
| `-ai-delay 3s` | 讓電腦每步固定想這麼久（平常是隨機 0.5 到 2.2 秒），用來試「思考中」的畫面 |
| `-data` / `DATA_DIR` | 存檔目錄，`memory` = 不存檔 |
| `-addr` / `PORT` | 監聽位址 |
| `-max-searches` | 引擎同時最多算幾步，所有棋盤合計（預設 1） |
| `BOARD_TOKENS` | `棋盤id:token,棋盤id:token`。沒有 `-dev` 時必填，token 至少 24 個字元 |
| `CARDS` | 角色卡和家長卡：`code:棋盤id:對手,…`，對手是 `beginner`、`easy`、`strong`、`family`（一起學）、`two`（兩個人自己下），家長卡寫 `parent`。見下面 |
| `CORS_ORIGINS` | 允許的模擬器來源，逗號分隔（`-dev` 時 localhost 都可以） |

## 角色卡

每張 NFC 卡（或 QR code）存一個網址 `https://<後端>/c/<code>`。手機一碰就打開網頁，網頁通知後端換對手。

```bash
go run ./cmd/server -new-cards nephew-01
# 印出 CARDS 的內容，每張卡一個隨機 code。放進環境變數（這是秘密，不要 commit），
# 再把 https://<後端>/c/<code> 寫進卡片。最後一個 parent 是家長卡，寫 https://<後端>/p/<code>。
```

- 還沒走第一步：棋盤最慢 2 秒內換好並播對手的招呼音效。已經開始下：下一盤才換。
- 卡片只換對手。下白棋還是黑棋，擺好後在棋盤上用按鈕選。
- code 只能換那塊棋盤的對手和哪一邊，看不到棋局。外流或卡片不見了，從 `CARDS` 拿掉就失效。
- 開網頁（GET）不會改變任何東西，要網頁裡的程式送 POST 才算，所以通訊軟體的預覽不會換到對手。
- `-dev` 而且沒設 `CARDS` 時，`/c/dev.easy.sim-xxxxxx` 這種網址可以給模擬棋盤用。

## 家長卡：爸媽的設定頁

`https://<後端>/p/<code>` 可以調三種對手的強度（各五級）、聲音和燈光亮度，也看得到棋盤多久前有動靜。爸媽在 iPhone 上把它加到主畫面，之後就像 App 一樣打開。

- code 留在網址裡，不存在瀏覽器：iPhone 主畫面上的網頁跟 Safari 不共用 cookie 和儲存空間。所以加到主畫面時，網址要是完整的 `/p/<code>`。
- 家長卡和角色卡互不相通：角色卡的 code 打不開設定頁，家長卡的 code 也換不了對手。
- 聲音和亮度跟著棋盤的下一個請求送過去：開局前約 2 秒內，下棋中是下次拿起棋子或按按鈕。強度從下一盤算起，還沒走第一步就是這一盤。
- 外流時，把 `CARDS` 裡 `parent` 那個 code 換成新的（再跑一次 `-new-cards`，只拿最後一個），重寫家長卡，爸媽重新加到主畫面。
- 模擬器按 ⚙️ 就會打開（要接 Go 後端）。自己打網址是 `/p/dev.parent.sim-xxxxxx`。

## 部署

`Dockerfile` 會做出含 Maia 和 Stockfish 的 `linux/amd64` 映像檔。建置、設定和限制見 [`docs/deploy-k0s.md`](../docs/deploy-k0s.md)。

## 結構

```
cmd/server          啟動、設定、-dev 時提供模擬器檔案
internal/protocol   協定的型別與檢查
internal/rules      棋規（包一層 notnil/chess）：合法棋步、盤面 bitmap、終局判斷
internal/game       狀態機：擺棋、判斷棋步、同步、幫忙、悔棋、LED。沒有 I/O
internal/engine     對手：Maia 和 Stockfish（UCI）、內建引擎、背景思考
internal/store      儲存介面：記憶體、檔案
internal/httpapi    /v1 端點、角色卡網頁、驗證、rate limit、CORS
```

每個請求都是「讀狀態 → 處理 → 存狀態」，記憶體裡只有正在跑的引擎搜尋，instance 被回收也能接續。
檔案存檔只能給一個 process 用，所以正式環境固定一個副本。

## 規則重點

- **只看得到有沒有棋子**：玩家按確認時，找出走完後 `occ` 相同的合法棋步；吃子另外要求 events 裡「拿起自己的棋子之後，目標格又放下」。
- **沒有選單**：32 顆擺好就選邊，按白鍵開始；擺回開局位置 = 新的一盤。
- **兩顆按鈕**：白鍵 `clock` = 確認，黑鍵 `choose` = 換邊或再看一次，不會改變棋局。各種情況見協定 §4.2。長按跟短按一樣。「幫忙」預設關閉，`-hints` 可以打開。
- **黑棋在前面**：`State.Flip`。`internal/game` 收到格子時轉 180°，送出時再轉回去，中間的棋規都用正常座標。
- **悔棋**：棋子放回上一步之前的位置就收回，不用按。換回來的每一格都要有放下的紀錄；如果剛好也是合法棋步，當成走棋。
- **收棋或打翻**：對局中三顆以上離開位置，燈改成教人擺開局；按一下改成教人擺回原本那盤。擺好哪一個就照哪一個繼續。
- **順手多按一下**：盤面自己往下走之後 3 秒內的第一次按，不會當成幫忙（只在 `-hints` 時有差）。
- **和棋**：逼和、子力不足、同一局面三次、五十步，都自動結束。
- **升變**一律升后。

對手的強度和實測見 [`docs/opponents.md`](../docs/opponents.md)。內建引擎只給開發和緊急時用，強的那幾級常常走一樣的開局。

## 測試

```bash
go test ./...
MAIA_DIR=~/maia go test ./internal/engine   # 連 Maia 一起測
```

`internal/httpapi` 的測試用一塊「有真棋子」的模擬棋盤走 HTTP，每筆訊息都用協定的 JSON Schema 驗證，
並檢查實體棋子和後端棋局一致；另外有 40 盤隨機對局，中間穿插走錯、悔棋和重新連線。

## 還沒做

實際部署、接 Lichess。
