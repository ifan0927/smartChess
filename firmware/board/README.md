# 棋盤主韌體

負責 Wi-Fi、跟後端溝通、斷線重試。協定見 [`docs/protocol/`](../../docs/protocol/README.md)。

感測板還沒接上，所以棋子先用打字模擬（`move e2 e4`），亮燈的格子和語音也先印在畫面上。確認鍵可以用開發板上的 **BOOT 鍵**：短按是確認，按住 1 秒是長按。

> **還沒在真的板子上跑過。** 目前是在 ESP32-C3 模擬器（QEMU）裡接 Go 後端測的。模擬器沒有 Wi-Fi，所以 Wi-Fi、BOOT 鍵、狀態燈，還有 HTTPS，都要等上板才能驗證。

## 需要什麼

- ESP32-C3-DevKitM-1，一條**能傳資料**的 USB 線（有些線只能充電，插了電腦不會有反應）
- 2.4 GHz 的 Wi-Fi，ESP32 看不到 5 GHz
- 電腦和棋盤要在同一個 Wi-Fi

不用接任何線，USB 供電就好。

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
press            選單選第一項，按到出現 state=setup
setup            把棋子擺到開局位置
press            開始
move e2 e4       走棋
press            確認
show             看盤面、亮燈的格子、連線狀態
```

後端會回例如 `state=await_opponent_sync leds=e5#FFB000*,e7#FFB000`，意思是電腦要從 e7（恆亮）走到 e5（`*` = 閃爍）。輸入 `move e7 e5` 幫它走，就又輪到你。

### 5. 測斷線

在電腦按 Ctrl+C 關掉後端，再走一步棋。會看到 `connection=connecting`，隔 1、2、4、8 秒重試，約 30 秒後變成 `offline`。重開後端，最多等 15 秒會自己接回來，剛剛走的棋不會掉。也可以關掉 Wi-Fi 分享器再打開來試。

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

`help` 會列出全部。`wifi list`、`wifi remove <名稱>`、`backend`（看目前設定，不顯示 token）、`lift e2`、`place e4`、`clear`、`long`（長按）、`restart`。

重開板子後模擬的棋子會清空，要接續上一盤就照亮燈的提示用 `place` 擺回去。

## 正式後端

```
backend https://<Cloud Run 網址> nephew-01 <token>
```

`http://` 只接受 `sim-` 開頭的棋盤，正式的 token 不會在沒加密的連線上傳送。

## 結構

| 檔案 | 內容 |
|---|---|
| `../components/board_link/` | 協定邏輯：事件緩衝、`seq`、重試、重新同步、離線、按鍵長短按。沒有 I/O，可以在電腦上測 |
| `main/main.c` | 主迴圈，唯一會改狀態的 task，其他 task 只傳訊息給它 |
| `main/backend.c` | HTTP(S)：保持連線、10 秒逾時 |
| `main/net_wifi.c` | 多組 Wi-Fi、自動重連 |
| `main/app_config.c` | flash 裡的設定 |
| `main/console.c` | 序列埠指令和模擬的棋子 |

接上感測板時，`console.c` 的模擬棋子換成 `sensor_strip` 的讀值，`render()` 改成點亮 LED，協定那層不用動。

## 測試

```sh
../components/board_link/host_test/run.sh      # 協定邏輯，要先載入 ESP-IDF

idf.py -B build-qemu -DSDKCONFIG=build-qemu/sdkconfig \
  -DSDKCONFIG_DEFAULTS="sdkconfig.defaults;sdkconfig.qemu" -DIDF_TARGET=esp32c3 build
test/e2e_qemu.py build-qemu                    # 模擬的 C3 接真的 Go 後端，約 1 分鐘
```

第二個需要 Go 和 QEMU（`python $IDF_PATH/tools/idf_tools.py install qemu-riscv32`）。它會真的下幾步棋，中間穿插回應遺失、500、409、閒置斷線、後端消失 30 秒以上，並檢查棋步沒有掉也沒有重複。

## 還沒做

- 感測板、棋盤 LED、播放語音
- 沒網路時在本機繼續下棋：現在離線只會一直重連
- 連不上 Wi-Fi 時，用手機設定的頁面
- ESP32-S3 N16R8 只確認能編譯
