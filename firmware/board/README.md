# 棋盤主韌體

負責讀棋子、亮燈、音效、Wi-Fi、跟後端溝通、斷線重試。協定見 [`docs/protocol/`](../../docs/protocol/README.md)。

接了感測板的橫排讀真的棋子、亮真的燈；沒接的橫排用打字模擬（`move e2 e4`）。一條都沒接也能用。亮燈的格子和音效名稱會印在畫面上，ESP32-S3 主控板還會從喇叭播出聲音。

| 按鈕 | 打字 | ESP32-C3 開發板 | 主控板（ESP32-S3） |
|---|---|---|---|
| 白鍵 = 確定 | `press` | **BOOT 鍵**（GPIO 9） | GPIO 4 |
| 黑鍵 = 選擇 | `choose` | GPIO 10，板子上沒有第二顆鍵，可以不接 | GPIO 8 |

想用實體的黑鍵，就在 C3 的 `10` 和 `GND` 兩支腳之間接一顆按鈕，或拿一條杜邦線碰一下。**只能碰 GND，不要碰到 5V 或 3V3。** 兩顆同時按不算，要都放開才重新開始。

> 0.2.0 已經在 I-Fan 的 ESP32-C3 開發板上跑過：Wi-Fi、區網裡的 Go 後端、走棋和斷線重送都正常。HTTPS、ESP32-S3、0.3.0 的音效，和 0.4.0 的感測板與燈條都**還沒在板子上驗證**。

## 需要什麼

- ESP32-C3-DevKitM-1，一條**能傳資料**的 USB 線（有些線只能充電，插了電腦不會有反應）
- 2.4 GHz 的 Wi-Fi，ESP32 看不到 5 GHz
- 電腦和棋盤要在同一個 Wi-Fi

第一次先不要接線，USB 供電就好。接感測板見[下面](#接上感測板)。

## 第一次使用

### 1. 在電腦上開後端

```sh
cd backend
go run ./cmd/server -dev -addr 0.0.0.0:8080
```

平常只聽 localhost，這裡要改成 `0.0.0.0`，板子才連得到。macOS 問要不要允許連入時，選「允許」。這個模式的 token 是固定的 `dev`，只在家裡的網路用。

查電腦的 IP：macOS 用 `ipconfig getifaddr en0`，Linux 用 `hostname -I`。

### 2. 編譯和燒錄

ESP-IDF 的安裝方式見[上一層的 README](../README.md)。

```sh
cd firmware/board
idf.py set-target esp32c3
idf.py build flash monitor     # 離開按 Ctrl+]
```

「燒錄」就是把編好的程式經由 USB 寫進板子，寫完會自己重開。如果一直停在 `Connecting...`：按住 BOOT，按一下 RESET，再放開 BOOT，然後重試。

### 3. 設定 Wi-Fi 和後端

燒錄完會看到 `chess>`。直接打字輸入，名稱或密碼有空格就用雙引號包起來：

```
wifi add "你家的 Wi-Fi" "密碼"
backend http://192.168.1.23:8080 sim-c3 dev
restart
```

這些只存在板子的 flash 裡，不會進 repo，重燒韌體也還在。最多存 5 組 Wi-Fi，會先連訊號最強的。

> flash 沒有加密，拿到板子的人讀得出 Wi-Fi 密碼。要清掉用 `idf.py erase-flash`。

### 4. 下一步棋試試

```
setup            把 32 顆棋子擺到開局位置，出現 state=choose_side
choose           黑鍵：白光換到另一邊，再打一次換回來
press            白鍵：開始
lift e2          拿起棋子：馬上出現 local=e2#664C00，接著後端回可以走的格子
place e4         放下，那格變成白色呼吸（~）= 等你按白鍵
press            白鍵：走好了
show             看盤面、亮燈的格子、連線狀態
```

`local=` 是板子自己先亮的黃光，不用等後端。拿起加放下也可以一次打完：`move e2 e4`。

後端會回例如 `state=await_opponent_sync leds=e5#0080FF*,e7#0080FF trail=e7>e6>e5`，意思是電腦要從 e7（恆亮）走到 e5（`*` = 閃爍）。輸入 `move e7 e5` 幫它走，就又輪到你。

### 5. 測斷線

在電腦按 Ctrl+C 關掉後端，再走一步棋。會看到 `connection=connecting`，隔 1、2、4、8 秒重試，約 30 秒後變成 `offline`。重開後端，最多等 15 秒會自己接回來，剛剛走的棋不會掉。也可以關掉 Wi-Fi 分享器再打開來試。

## 接上感測板

先用[感測板測試韌體](../strip-test/README.md)確認那條板子是好的，再換成這個韌體。**接線完全一樣，照那份說明的第 2、3 節接和檢查，5V 和 3V3 絕對不能接反，通電時不要插拔。**

| | ESP32-C3 開發板 | 主控板 v0.2（ESP32-S3） |
|---|---|---|
| SDA／SCL／LED 資料 | GPIO 4／5／6 | GPIO 16／17／18，已經接好 |
| 條數 | **只接一條**，由電腦 USB 供電 | 最多 8 條，由主控板的 5V 3A 供電 |
| 所有燈加起來的電流上限（估算） | 200 mA | 1.2 A |

超過上限時整個畫面一起變暗。主控板沒有保險絲，所以程式不接受 1.2 A 以上的設定。

棋盤照玩家這一側看：

- 第 1 條（位址 0x20）是第 1 橫排，靠近按鈕；第 2 條是第 2 橫排，依此類推。
- 接頭在右邊，所以第 1 格是 h 檔，第 8 格是 a 檔。
- 裝反了不用重接，`idf.py menuconfig` 的 `Smart chessboard` 裡可以改方向。

只有一條時可以這樣試：在 8 格都放磁鐵，重開板子，再打 `setup`，其他橫排就由打字補齊。按白鍵開始後，拿起 g1（第 2 格）的磁鐵，再打 `place f3`，就走了一步真的棋。拿起來的瞬間那格要亮黃光；f3 那排沒有燈條，用 `leds` 看。

`show` 會列出找到的感測板，以及開機以來最長的掃描、畫圖和送燈號時間。三個加起來應該遠低於 33 ms（一格畫面的時間），**第一次接上時請把這行記下來**。

## 燈光

後端決定哪些格子亮什麼顏色，動畫由板子自己畫，每秒約 30 格。規則見協定的[第 5 節](../../docs/protocol/README.md)和第 8 節。

- 拿起、放下、吃子的紫色和粉紅色效果不用等網路。後端的燈一定蓋過它們。
- 開機是日出；連不上是會呼吸的 Wi-Fi 圖示；token 被拒絕是紅色驚嘆號。
- 5 分鐘沒人碰變成螢火蟲，30 分鐘全暗，碰一下就恢復。
- 「兩個人自己下」的卡片：燈和音效全由板子自己做，沒有網路也能玩，重開機後還記得。

沒有接燈條時，打 `leds` 會印出這一刻每一格的顏色，包含動畫。

公式和 `simulator/js/effects.js`、`lights.js` 一樣，要改就兩邊一起改，測試會逐格比對。

## 狀態燈

開發板上的 RGB LED（C3 是 GPIO8；Waveshare S3 開發板是 GPIO38，查文件得知，還沒實測）：

| 顏色 | 意思 |
|---|---|
| 紫 | 還沒設定後端 |
| 藍，閃爍 | 連線中或重試中 |
| 綠 | 已連線 |
| 青 | 等後端回應超過 0.5 秒 |
| 橘 | 離線，每 15 秒重試 |
| 紅，閃爍 | token 或協定版本被拒絕。修好後重開板子 |

## 指令

`help` 會列出全部。`sound <名稱>` 試喇叭（見下面），`leds` 看每一格現在的顏色。`wifi list`、`wifi remove <名稱>`、`backend`（看目前設定，不顯示 token）、`clear`（收走全部棋子）、`restart`。

重開板子 = 新的一盤，模擬的棋子也會清空。

## 音效

只有 ESP32-S3（主控板上的 MAX98357A 放大器）會出聲；C3 開發板的 flash 只有 4 MB，放不下音效，只會印出 `sound=…`。`idf.py flash` 會連同音效一起燒進去，約 3.5 MB，所以第一次比較久。

```
sound win_easy         播一段，名稱見 docs/protocol/sounds.md
sound volume 8         音量 0–10（平常是後端設定的 6），重開後恢復
```

現在用的是「低」音高。喇叭聽起來太小聲的話，換成「中」（高 5 個半音）：`idf.py menuconfig`，選 `Smart chessboard` → `Pitch of the sounds` → `Medium`，再 `idf.py build flash`。

接線（主控板已經接好，不用動手）：資料 GPIO 6、BCLK 7、LRCLK 15、放大器開關 5。安靜半秒後會關掉放大器，避免底噪。**喇叭兩條線都不能接 GND。**

> 還沒在真的喇叭上聽過。在模擬器裡只確認了音效讀得到，聽不到聲音。

S3 的 flash 分割改成 `partitions_16mb.csv`：兩格各 2 MB 的程式（以後可以用網路更新）、6 MB 音效。

## 正式後端

```
backend https://chess.fanofcode.online nephew-01 <token>
```

`http://` 只接受 `sim-` 開頭的棋盤，正式的 token 不會在沒加密的連線上傳送。

## 結構

| 檔案 | 內容 |
|---|---|
| `../components/sound/` | 混音和 I2S 播放。混音沒有 I/O，可以在電腦上測 |
| `sounds/` | [音效檔、來源和授權](sounds/README.md) |
| `../components/lights/` | 燈光：動畫、哪個燈優先、吃子判斷、自由玩、閒置。沒有 I/O，可以在電腦上測 |
| `../components/sensor_strip/` | 感測板和 LED 驅動，限制電流 |
| `../components/board_link/` | 協定邏輯：事件緩衝、`seq`、重試、重新同步、離線、剛拿起的棋子先亮燈、兩顆按鈕。沒有 I/O，可以在電腦上測 |
| `main/main.c` | 主迴圈，唯一會改狀態的 task，其他 task 只傳訊息給它 |
| `main/strips.c` | 感測板的格子對應到棋盤的格子 |
| `main/backend.c` | HTTP(S)：保持連線、10 秒逾時 |
| `main/net_wifi.c` | 多組 Wi-Fi、自動重連 |
| `main/app_config.c` | flash 裡的設定 |
| `main/console.c` | 序列埠指令和模擬的棋子 |

## 測試

```sh
../components/board_link/host_test/run.sh      # 協定邏輯，要先載入 ESP-IDF
../components/lights/host_test/run.sh          # 燈光，和模擬器逐格比對，還要有 Node.js
../components/sound/host_test/run.sh           # 混音，不需要 ESP-IDF

idf.py -B build-qemu -DSDKCONFIG=build-qemu/sdkconfig \
  -DSDKCONFIG_DEFAULTS="sdkconfig.defaults;sdkconfig.qemu" -DIDF_TARGET=esp32c3 build
test/e2e_qemu.py build-qemu                    # 模擬的 C3 接真的 Go 後端，約 1.5 分鐘
```

最後一個需要 Go 和 QEMU（`python $IDF_PATH/tools/idf_tools.py install qemu-riscv32`）。它會真的下幾步棋，中間穿插回應遺失、500、409、閒置斷線、後端消失 30 秒以上，並檢查棋步沒有掉也沒有重複。

## 還沒做

- 在真的燈條上調整：紫色和粉紅色透過木頭的樣子、亮度、淡入淡出。QEMU 不模擬 I2C 和 LED，所以時序也要等實物
- 沒網路時在本機繼續下棋（第一版決定不做）：離線時只會一直重連
- 連不上 Wi-Fi 時，用手機設定的頁面
- ESP32-S3 N16R8 只確認能編譯
