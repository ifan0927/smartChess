# 模擬器走查發現的協定問題

> 2026-12-13 用瀏覽器模擬器（`simulator/`）+ mock 後端把整個使用情境走過一遍後整理。
> 2026-12-25 寫第一版 Go 後端時處理了大部分，規格已更新在 `README.md`，待 I-Fan review：

| 項目 | 處理 |
|---|---|
| A1 AI 吃子提早判定同步 | **已改**：用 `occ` + events 判斷，要「拿起 AI 的棋子之後，目標格又放下」才算 |
| A2 新語音打斷舊語音 | **已解決**（2027-01-01）：改用短音效，不再有 AI 台詞；新的音效馬上開始，正在播的那一段播完為止 |
| A3 升變換棋被當成不同步 | **已改**：升變格換棋不算不同步（後端規則） |
| A4 `/hello` 不分開機和重新同步 | **已改**：加選填欄位 `reason: "boot" / "resync"`；重新同步後棋盤保留 events 並補送，後端用 `t` 去掉已處理的 |
| B1、B2、B5、B6、B7 | **已寫進規格** |
| B3 input 和 events 的先後 | 不改，影響不大 |
| B4 離線後怎麼回來 | **已寫進規格**：沒有本機對局時，約每 15 秒用 `resync` 重試 |
| C 缺的語音 key | **不做**（2027-01-01）：選單和旋鈕已經拿掉，雙人將死用家人自己的 `win_family`，電腦思考只用燈光 |

以下是當時的原始紀錄。「Mock 做法」指的是瀏覽器內的 mock，不是 Go 後端。

依影響大小排序。

## A. 會讓功能出錯的

### A1. AI 吃子時，光看 `occ` 會提早判定「同步完成」
- 規格 §6：`await_opponent_sync` 是「從 `occ` 自動偵測」。
- 問題：AI 走 `exd5`（吃子）時，預期局面是「e4 空、d5 有子」。小朋友**一拿起 e4 的兵**，`occ`
  就已經等於預期局面了（d5 上還是被吃的那顆），後端會以為同步完成，但兵還在手上。
- Mock 做法：吃子時要求 events 裡「d5 被拿起，之後又被放下」才算完成（`simulator/test/mock.test.mjs`
  有測）。
- 建議：規格改成「從 `occ` + events 偵測」，並寫明吃子的判斷方式。

### A2. 新語音一律打斷舊語音 → AI 台詞幾乎聽不到
- 規格 §5：`voice` 有值就停掉正在播的。
- 問題：AI 移動的回應是 `[opponent_moved, ai:v_123]`。AI 台詞要等 TTS（最多 10 秒），而小朋友通常
  2–3 秒就把 AI 的棋擺好；同步完成的回應如果帶 `your_turn`，AI 台詞就被切掉。轉旋鈕、`out_of_sync`
  也一樣會切。
- 模擬器可以重現：Mock 設定裡「同步完播 your_turn」打勾，看「最近語音」會出現 `interrupted`。
- 建議（擇一）：
  1. 回應加 `voice_mode: "replace" | "queue"`（預設 replace，`your_turn` 這種提示用 queue）；
  2. 每個 clip 加 `prio`，低優先的不打斷高優先的；
  3. 規則：後端在同步完成時不送語音（最簡單，但 `your_turn` 就沒用了）。

### A3. 玩家升變後換棋子會被當成 `out_of_sync`
- v1 一律升后，小朋友要把兵拿掉換成皇后。換的時候在升變格會有 lift / place。
- 這時後端已經在 `opponent_thinking` 或 `await_opponent_sync`，升變格不在 AI 這步的範圍內 →
  進 `out_of_sync`，還會播「棋盤跟我記得的不一樣」。
- 建議：升變後給一個「換棋子」的寬限：升變格的 lift/place 不算不同步（後端規則，協定不用改，
  但要寫進 user stories）。

### A4. `/hello` 不分「開機」和「重新同步」
- 409 `stale_seq` / `need_hello` 時棋盤會重送 `/hello`，後端照開機流程回「要繼續上一盤嗎？」，
  小朋友下到一半突然被問。
- 另外重送 `/hello` 後，棋盤 event buffer 要不要清掉，規格沒寫。
- 建議：`/hello` 加 `reason: "boot" | "resync"`；`resync` 時後端直接回目前畫面。並寫明 hello 之後
  buffer 清空（`occ` 已經代表現況）。

## B. 規格沒寫清楚的

### B1. `voice` / `anim` 是「一次性效果」，跟「完整畫面」的冪等性不一樣
- `leds` 每次都是完整畫面，重送沒差；但 `voice`、`anim:"celebrate"` 是「轉換的那一下」才該有。
  後端如果在之後每個回應都帶，就會一直重播。
- `anim:"thinking"` 則相反：規格說「循環到下一個回應」，所以思考中小朋友碰一下棋子，後端回應如果
  沒帶 `thinking`，動畫就停了。
- 建議：規格寫明 `leds`/`anim:"thinking"` 是「狀態」（每次都要帶），`voice`/`anim:"celebrate"` 是
  「事件」（只在轉換時帶）。

### B2. `/v1/voice` 算不算「同時只有一個請求」？
- 如果算，後端 hold 住語音請求最多 10 秒，這段時間棋盤的 `report` 都送不出去。
- Mock 做法：語音走另一條連線，跟 report 平行（AI clip 一收到就預先抓）。
- 建議：規格寫明「一個 hello/report 在路上 + 最多一個 voice 下載」。ESP32-S3 有 PSRAM，兩條 TLS
  連線記憶體夠。

### B3. 一個 report 只能帶一個 `input`，和 events 的先後順序會遺失
- 請求進行中如果先按確認、再放下棋子，下一個 report 會變成「events 有 place + input press」，後端
  看起來像是「放好才按」。
- 影響不大（反而比較寬容），但要知道。若要精確，可以給 `input` 加 `t`。

### B4. 離線後怎麼回到線上？
- 規格只寫「約 30 秒失敗後轉離線」，沒寫什麼時候再試。
- 建議：離線時每 N 分鐘試一次 `/hello`（只在不是對局中，或離線那盤結束後）。模擬器先用「重新連線」
  按鈕手動做。

### B5. 按鈕的意義沒定義
- 規格列了 `clock press/long`、`knob press/long/rotate`，但沒說各自做什麼。
- Mock 做法：旋鈕轉 = 移動選項；確認鍵或旋鈕按 = 選定；對局中旋鈕按 = 叫出對局選單；旋鈕長按 =
  返回；確認鍵長按 = 目前沒用（規劃書說之後拿來選升變）。
- 建議：寫進 `user-stories.md`，後端照這個做。

### B6. 阿公阿嬤模式的 `game.side`
- 規格：`side` = 棋盤前玩家控制的那一邊；雙人模式 = 輪到的一方。阿公阿嬤模式兩邊都是真人，
  `side` 要放哪一邊？
- Mock 做法：放「有輔助的那一邊」。離線接手時引擎需要知道這個。

### B7. 對局中打開選單時 `commit` 要是 `false`
- 小朋友走到一半（棋子拿在手上）按旋鈕叫選單，如果選單的回應 `commit:true`，走到一半的 events
  就被清掉，回來後後端判斷不出吃子。
- Mock 做法：對局中的選單一律 `commit:false`，只有悔棋這種會改基準局面的動作才 `commit:true`。
  這是後端規則，但值得寫進規格的範例。

## C. 語音清單缺的 key（voice_pack 1）

| 建議 key | 用途 |
|---|---|
| `menu_title_mode` / `menu_title_level` / `menu_title_side` | 選單只念選項，小朋友不知道現在在選什麼 |
| `hint_shown` | 「幫我想」之後亮了藍燈，但沒有語音說明 |
| `value_up` / `value_down`（或嗶聲） | 調音量 / 亮度時沒有回饋 |
| `white_wins` / `black_wins` | 雙人模式將死時，`win`（「你贏了！」）不知道在說誰 |
| `opponent_thinking` | AI 想很久時說「讓我想一想…」，不然小朋友會以為壞了 |

## D. 不用改協定，但要記得

- 走錯棋（`commit:false`）後 events 會一直累積到下一次 commit。後端判斷吃子時要用「最近一次拿起」
  的格子，不然舊的 events 會干擾。Mock 已這樣做。
- `await_player` 時棋子被撞倒，要到按確認才會發現（當成不合法或沒走完）。可以接受。
- `/hello` 回應的 `commit` 沒有意義（hello 不帶 events），可以寫明「hello 忽略 commit」。
