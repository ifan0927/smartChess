# 瀏覽器棋盤模擬器

在瀏覽器裡模擬實體棋盤（ESP32），照 `docs/protocol/` 的 v1 協定跟 Go 後端溝通。

## 啟動

接真正的後端（建議）：

```bash
cd backend
go run ./cmd/server -dev
# 打開 http://localhost:8080/simulator/
```

只看前端、不跑 Go：用瀏覽器內的 mock 後端。從 **repo 根目錄**開靜態檔案 server：

```bash
python3 -m http.server 8000
# 打開 http://localhost:8000/simulator/
```

不需要 build，也不需要 `npm install`。「連線目標」可以隨時切換兩種後端。

測試（Node 22+，不用安裝套件）：

```bash
cd simulator && npm test
```

## 畫面

| 區塊 | 說明 |
|---|---|
| 提示 / 棋譜 | 棋盤上方說明現在該做什麼；右上是模式、輪到誰、棋譜和結果（實體棋盤沒有這些） |
| 棋盤 | 拖曳棋子就能走棋，拖到對方棋子上 = 吃子。也可以點棋子 = 拿起（`lift`），點空格 = 放下手上選中的棋子（`place`）。格子的光暈就是 LED，效果和實體棋盤用同一份公式（`js/effects.js`） |
| 手上 / 盒子 | 吃掉的棋子放手上或收進盒子；盒子裡有備用皇后，升變時拿來換 |
| 照棋局擺好 | 幫電腦走棋、走錯時放回原位，一鍵完成 |
| 確定（白） | Enter / 空白鍵。選邊時按 = 開始，走完棋按 = 好了。按住 1 秒會送 `long`，後端當成一樣 |
| 選擇（黑） | C 鍵。選邊時按 = 白光換邊，下棋中按 = 再看一次上一步 |
| 擺好，白棋／黑棋在前 | 感應器分不出顏色，所以兩種擺法送出去的資料一樣，要靠兩顆按鈕告訴棋盤 |
| 角色卡 | 換對手：電腦的三個角色、👨‍👩‍👧 一起學、🤝 兩個人自己下。接真正的後端時會打開手機會看到的那個網頁；mock 直接換 |
| 字幕 | 正在播的音效和意思（`docs/protocol/sounds.md`）。聲音和棋盤用同一批檔案（`firmware/board/sounds/low/`）。瀏覽器要先點過畫面才會出聲，所以剛開頁面的開機音效聽不到，按「重開機」就有 |
| 邊框效果 | 韌體本機燈效：白 = 開機中、藍 = 等回應超過 0.5 秒、橘 = 重試中、紅 = 離線、紫 = 需要大人 |
| 協定紀錄 | 每個請求 / 回應，點開看 JSON；每筆都用 `docs/protocol/schema` 驗證（✓ / schema ✗）。可下載 JSON |
| 故障注入 | 下一個請求：5xx、逾時、回應遺失（測冪等重送）、冷啟動、401、426、409；斷網開關 |
| Mock 後端設定 | 網路延遲、AI 思考時間（≥ 1 秒會走 `opponent_thinking` + `poll_ms`） |
| 連線目標 | 切換真實後端 / mock，填 URL、token、`X-Board-Id`（`-dev` 後端要用 `sim-` 開頭） |

棋子位置（和 mock 後端的棋局）存在 localStorage，重新整理頁面 = 拔插頭重開機，所以會開新的一盤。
「全部重設」會清掉，並換一個新的棋盤 id。

## 照協定 §8 實作的韌體規則

- 同時只有一個 `hello`/`report` 在路上；期間的變化排隊，旋鈕轉動累加成一個 `delta`
- 每格去抖動 80 ms
- 每次都送完整 `occ` + 上次 `commit` 之後的所有 events；`commit:true` 只清掉「這次請求帶的」events
- 拿起棋子的那格馬上微亮黃光，後端回應後熄掉（把「網路延遲」調大比較看得出來）
- 逾時 10 秒；0.5 秒沒回應顯示等待燈效；5xx / 逾時用同一個 `seq` 重送，退避 1, 2, 4, 8 秒
- 連續失敗約 30 秒 → 播 `offline_mode` 轉離線（**模擬器沒有本機引擎**，只停在離線狀態，每 15 秒自動重試）
- 401 / 426 → 播 `need_adult` 停止；409 → 重送 `/hello`（`reason:"resync"`）
- `poll_ms` 到了送一個沒有 input 的 `report`
- 音效：`voice` 有值就馬上播新的清單（正在播的那一段播完為止）、沒有就不動、`[]` 停止；拿起、放下、按鍵由棋盤自己馬上播

- 拿起、放下、吃子的裝飾、開機、螢火蟲（5 分鐘）、全暗（30 分鐘）、離線和求救的圖案都由棋盤自己畫
- 「兩個人自己下」完全由棋盤處理：把網路關掉也能繼續玩

## Mock 後端的範圍

`js/mock/backend.js` 是簡化的替身，方便只改前端時使用。行為以 Go 後端為準，mock 沒有跟上每一條規則，
例如：悔棋只看盤面、不檢查放下的紀錄；沒有「順手多按一下」的寬限；和棋不寫原因；
收棋、打翻和掉了棋子時沒有特別的燈。

- 棋規：[chess.js](https://github.com/jhlywa/chess.js) 1.4.0（BSD-2，放在 `vendor/`，不需要 npm）
- 對手：簡單 = 隨機、厲害 = 貪吃一步，幫忙 = 兩步 minimax。只是讓它能玩
- 棋步判斷：列出所有合法棋步，找走完後 `occ` 跟現在一樣的；有好幾個時（例如后可以吃兩顆不同的子）
  選「最近被拿起過」的目標格

## 檔案

```
simulator/
  index.html, style.css
  js/main.js          畫面、實體棋子（手上 / 盒子）
  js/firmware.js      模擬韌體（協定 §8）
  js/effects.js       燈光效果的公式，韌體照這份做
  js/lights.js        把後端的燈和棋盤自己的效果疊在一起
  js/transport.js     MockTransport（含故障注入）/ HttpTransport
  js/sound.js         播放音效、音效清單解析
  js/schema.js        小型 JSON Schema 驗證器（只支援 schema 用到的關鍵字）
  js/occ.js           格子 / bitmap 工具
  js/mock/            mock 後端與簡易引擎
  vendor/chess.js     棋規函式庫
  test/               node:test 測試（情境走查 + 韌體規則）
```
