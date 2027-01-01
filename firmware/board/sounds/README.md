# 棋盤音效

`low/` 是目前用的，`mid/` 是同樣的音效高 5 個半音，喇叭低音太弱時可以換（見 [board/README.md](../README.md#音效)）。每段代表什麼，見 [`docs/protocol/sounds.md`](../../../docs/protocol/sounds.md)。

格式：WAV，16 kHz、單聲道、16-bit。一組 56 段，約 3.5 MB。

## 來源和授權

用 [Versilian Community Sample Library（VCSL）](https://github.com/sgossner/VCSL) 的真實樂器錄音排出來的，授權是 **CC0 1.0**：可以放進成品和公開的 repo，不用標示出處。這裡做好的 WAV 也一樣以 CC0 釋出。

| 誰 | 樂器 |
|---|---|
| 棋盤本身 | 鐵琴（vibraphone） |
| 新手 | 鐘琴 |
| 簡單 | 馬林巴琴 |
| 厲害 | 陶笛 |
| 家人 | 手搖鐘 |

## 修改

旋律和樂器都寫在 `make_sounds.py`，改完重跑就會重做兩組檔案（需要 ffmpeg、numpy 和一份 VCSL）：

```sh
python3 firmware/board/sounds/make_sounds.py <VCSL 的資料夾>
```
