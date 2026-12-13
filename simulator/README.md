# 瀏覽器棋盤模擬器

在瀏覽器裡模擬實體棋盤（ESP32），照 `docs/protocol/` 的 v1 協定跟後端溝通。
後端還沒寫好之前，內建一個 **mock 後端**（在瀏覽器裡跑，回應都符合 JSON Schema），
可以把「開機 → 選單 → 擺棋 → 下棋 → AI 走棋 → 結束」整個流程走一遍，找協定的設計問題。

走查發現的問題整理在 [`docs/protocol/simulator-findings.md`](../docs/protocol/simulator-findings.md)。

## 啟動

不需要 build，也不需要 `npm install`。從 **repo 根目錄**開一個靜態檔案 server
（模擬器會讀 `docs/protocol/` 裡的 schema 和系統語音清單）：

```bash
cd smartChess
python3 -m http.server 8000
# 打開 http://localhost:8000/simulator/
```

測試（Node 22+，不用安裝套件）：

```bash
cd simulator && npm test
```

## 畫面

| 區塊 | 說明 |
|---|---|
| 棋盤 | 點棋子 = 拿起（`lift`），點空格 = 放下手上選中的棋子（`place`）。格子的光暈就是 LED，`blink` 會閃 |
| 手上 / 盒子 | 吃掉的棋子放手上或收進盒子；盒子裡有備用皇后，升變時拿來換 |
| 旋鈕 | ⟲ ⟳ 轉一格（也可以用滾輪或 ← →），「按」短按 = `press`、按住 0.7 秒 = `long` |
| 確認鍵 | 短按 = `clock press`（Enter / 空白鍵），按住 = `long` |
| 字幕 | 正在播的語音。系統語音用瀏覽器 TTS 念 `system-voices.md` 的文字；AI 語音用比較高的音調 |
| 邊框效果 | 韌體本機燈效：白 = 開機中、藍 = 等回應超過 0.5 秒、橘 = 重試中、紅 = 離線、紫 = 需要大人 |
| 協定紀錄 | 每個請求 / 回應，點開看 JSON；每筆都用 `docs/protocol/schema` 驗證（✓ / schema ✗）。可下載 JSON |
| 故障注入 | 下一個請求：5xx、逾時、回應遺失（測冪等重送）、冷啟動、401、426、409；斷網開關 |
| Mock 後端設定 | 網路延遲、AI 思考時間（≥ 1 秒會走 `opponent_thinking` + `poll_ms`）、AI 語音生成時間 / 失敗 |
| 連線目標 | 之後 Go 後端好了，切到「真實後端」填 URL / token / `X-Board-Id`（請用 `sim-` 開頭） |

棋子位置和 mock 後端的棋局存在 localStorage，重新整理頁面 = 拔插頭重開機（可以測「接續上一盤」）。
「全部重設」會清掉。

## 照協定 §8 實作的韌體規則

- 同時只有一個 `hello`/`report` 在路上；期間的變化排隊，旋鈕轉動累加成一個 `delta`
- 每格去抖動 80 ms
- 每次都送完整 `occ` + 上次 `commit` 之後的所有 events；`commit:true` 只清掉「這次請求帶的」events
- 逾時 10 秒；0.5 秒沒回應顯示等待燈效；5xx / 逾時用同一個 `seq` 重送，退避 1, 2, 4, 8 秒
- 連續失敗約 30 秒 → 播 `offline_mode` 轉離線（**模擬器沒有本機引擎**，只停在離線狀態）
- 401 / 426 → 播 `need_adult` 停止；409 → 重送 `/hello`
- `poll_ms` 到了送一個沒有 input 的 `report`
- 語音：`voice` 有值就打斷重播、沒有就不動、`[]` 停止；AI 語音另外用 `GET /v1/voice/{id}` 抓

## Mock 後端的範圍

`js/mock/backend.js` 是丟棄式的替身，目的是讓協定能走完，不是後端的參考實作。
規格沒寫清楚、mock 自己決定的地方都標了 `MOCK CHOICE`，並列在 `simulator-findings.md`。

- 棋規：[chess.js](https://github.com/jhlywa/chess.js) 1.4.0（BSD-2，放在 `vendor/`，不需要 npm）
- 對手：簡單 = 隨機、普通 = 貪吃一步、困難 = 兩步 minimax。只是讓它能玩
- 棋步判斷：列出所有合法棋步，找走完後 `occ` 跟現在一樣的；有好幾個時（例如后可以吃兩顆不同的子）
  選「最近被拿起過」的目標格
- AI 語音：mock 回文字，模擬器用 TTS 念；真實後端會回 WAV

## 檔案

```
simulator/
  index.html, style.css
  js/main.js          畫面、實體棋子（手上 / 盒子）
  js/firmware.js      模擬韌體（協定 §8）
  js/transport.js     MockTransport（含故障注入）/ HttpTransport
  js/voice.js         語音佇列、系統語音清單解析
  js/schema.js        小型 JSON Schema 驗證器（只支援 schema 用到的關鍵字）
  js/occ.js           格子 / bitmap 工具
  js/mock/            mock 後端與簡易引擎
  vendor/chess.js     棋規函式庫
  test/               node:test 測試（情境走查 + 韌體規則）
```
