# firmware

棋盤韌體。目標是 ESP32-S3 N16R8，實驗階段用 ESP32-C3-DevKitM-1。

框架是 **ESP-IDF v5.5（C 語言）**，開發時用 v5.5.7。

| 目錄 | 內容 |
|---|---|
| `components/sensor_strip/` | 感測板驅動：讀 Hall 感測器、去抖動、控制 LED、限制 LED 電流。支援 1–8 條板 |
| `components/board_link/` | 棋盤和後端的協定邏輯：重試、重新同步、離線 |
| `components/lights/` | 燈光和動畫，公式和模擬器一樣 |
| `components/sound/` | 播放音效：從 flash 讀、混音、送到喇叭放大器 |
| `board/` | [棋盤主韌體](board/README.md)：感測板、燈光、音效、Wi-Fi、跟後端溝通。沒接感測板的橫排用序列埠指令模擬 |
| `strip-test/` | [感測板測試韌體](strip-test/README.md)：放磁鐵的格子亮燈 |

## 編譯和燒錄

### 方法一：安裝 ESP-IDF（建議，可以一個指令燒錄）

照[官方安裝說明](https://docs.espressif.com/projects/esp-idf/en/v5.5.7/esp32c3/get-started/index.html)安裝 v5.5.7，每次開新的終端機先載入環境，再進到專案目錄：

```sh
. ~/esp/esp-idf/export.sh
cd firmware/strip-test
idf.py set-target esp32c3      # 第一次或換晶片時才需要
idf.py build flash monitor     # 離開按 Ctrl+]
```

### 方法二：用 Docker 編譯

不用安裝工具鏈，在 repo 根目錄執行：

```sh
docker run --rm -v "$PWD":/project -w /project/firmware/strip-test \
  espressif/idf:v5.5.7 idf.py -DIDF_TARGET=esp32c3 build
```

macOS 和 Windows 的 Docker 通常碰不到 USB，所以燒錄要在本機做：

```sh
pip install esptool
cd firmware/strip-test/build
esptool --chip esp32c3 write-flash @flash_args
```

## 測試

感測板驅動可以在電腦上測，不需要硬體或 ESP-IDF，只要有 C 編譯器：

```sh
firmware/components/sensor_strip/host_test/run.sh
```

協定邏輯和主韌體的測試見 [board/README.md](board/README.md#測試)。
