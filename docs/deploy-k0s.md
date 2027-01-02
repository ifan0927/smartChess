# 部署後端到 k0s

給操作 k0s 叢集的人（或 agent）看的。repo 只提供映像檔和這份說明，叢集、tunnel、DNS 都在叢集那邊設定。

**狀態（2027-01-01）：還沒部署，託管方式待 I-Fan 確認。** 預計一月中試跑。

## 服務需要什麼

| 項目 | 值 |
|---|---|
| 平台 | `linux/amd64` |
| Port | `8080`，HTTP |
| 健康檢查 | `GET /healthz` 回 200。readiness 和 liveness 都用它；只代表程式活著，不檢查對手引擎 |
| 資料目錄 | `/data`，每塊棋盤一個小 JSON 檔。映像檔以 uid/gid 65532 執行，這個目錄要能寫入 |
| 副本數 | **固定 1**，`strategy: Recreate`。存檔和 rate limit 都只認得一個 process |
| 記憶體 | request `224Mi`，limit `256Mi`（實測見下面）。節點有餘裕時 limit 給 `320Mi` 更安心 |
| CPU | request `100m`，limit `1` |
| 對外連線 | 目前不需要。之後加 AI 語音時才要開放 |
| root 檔案系統 | 可以唯讀，不需要 `/tmp` |
| 停止 | 收到 SIGTERM 會先處理完手上的請求，最多 5 秒 |

重開不會弄丟棋局：狀態每個請求都會存檔，棋盤連不上時會自己重試。

### 環境變數

| 變數 | 必填 | 說明 |
|---|---|---|
| `BOARD_TOKENS` | 是，**Secret** | `nephew-01:<token>`，多塊棋盤用逗號分開。token 至少 24 個字元，太短或沒設會拒絕啟動。產生：`openssl rand -hex 24` |
| `CARDS` | 選填，**Secret** | 角色卡和家長卡（爸媽的設定頁）。產生：`docker run --rm <image> -new-cards nephew-01` |
| `OPPONENT_BEGINNER`、`OPPONENT_EASY`、`OPPONENT_STRONG` | 選填 | 三種對手的強度，1 到 5，預設 3、2、1（`opponents.md`） |
| `PORT`、`DATA_DIR`、`ENGINE`、`MAIA_DIR`、`GOMEMLIMIT` | 否 | 映像檔已經設好，不用改 |

不要加 `-dev`：那會開放固定 token 和除錯用的端點。

### 實測（2027-01-01，在開發用容器裡）

條件：`--memory 256m --cpus 1 --read-only`，用程式透過 HTTP 跟 Maia 下棋，每個容器下一盤、最多 30 步。

- 第一次輪到電腦時才啟動 Maia。之後峰值最高 207 MiB，沒有被 OOM kill。
- 其中約 130 到 185 MiB 回收不了，所以 limit 不要低於 256Mi。
- 改用 Stockfish 時約 157 MiB。
- 電腦回一步約 1 到 2 秒，最慢 2.1 秒。大部分是故意停的，Maia 自己只要約 25 ms。
- 正式的節點上還沒測過。部署後請再看一次實際用量。

## 建立映像檔

在 repo 根目錄執行，ARM 的 Mac 也可以，不需要模擬器：

```bash
TAG=$(git rev-parse --short HEAD)
docker buildx build --platform linux/amd64 -t <registry>/smartchess-backend:$TAG --push backend
```

- 映像檔壓縮後約 170 MB，內含 Maia（maia3-uci 0.1.1，AGPL-3.0，第三方專案）和 Stockfish 16.1 官方執行檔，都核對 SHA-256。**請放在私有 registry**，原因見 `opponents.md`。Stockfish 是 GPLv3，授權條款放在映像檔裡；映像檔如果要公開，要一併提供原始碼的取得方式。
- 沒有選 17.1 或 18，因為它們要多用約 30 到 130 MB 記憶體，對小朋友的對手沒有差別。
- 用 commit 當 tag，不要用 `latest`，出問題時才好退版。

本機試跑：

```bash
docker build --platform linux/amd64 -t smartchess-backend backend
docker run --rm -p 8080:8080 -e BOARD_TOKENS=nephew-01:$(openssl rand -hex 24) smartchess-backend
curl localhost:8080/healthz   # ok
```

## 範例 manifest

照叢集現有的 Helm chart 寫法改。重點是 securityContext、probe、資源和 Recreate。

```yaml
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: smartchess-data
  annotations:
    helm.sh/resource-policy: keep   # PV 也要改成 Retain
spec:
  storageClassName: local-path
  accessModes: [ReadWriteOnce]
  resources: {requests: {storage: 1Gi}}
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: smartchess
spec:
  replicas: 1
  strategy: {type: Recreate}
  selector: {matchLabels: {app: smartchess}}
  template:
    metadata:
      labels: {app: smartchess}
    spec:
      automountServiceAccountToken: false
      securityContext:
        runAsNonRoot: true
        runAsUser: 65532
        runAsGroup: 65532
        fsGroup: 65532
        seccompProfile: {type: RuntimeDefault}
      containers:
        - name: backend
          image: <registry>/smartchess-backend:<commit>
          envFrom:
            - secretRef: {name: smartchess}   # BOARD_TOKENS, CARDS
          ports: [{containerPort: 8080}]
          readinessProbe:
            httpGet: {path: /healthz, port: 8080}
          livenessProbe:
            httpGet: {path: /healthz, port: 8080}
            periodSeconds: 20
            failureThreshold: 3
          resources:
            requests: {cpu: 100m, memory: 224Mi}
            limits: {cpu: "1", memory: 256Mi}
          securityContext:
            allowPrivilegeEscalation: false
            readOnlyRootFilesystem: true
            capabilities: {drop: [ALL]}
          volumeMounts: [{name: data, mountPath: /data}]
      volumes:
        - name: data
          persistentVolumeClaim: {claimName: smartchess-data}
---
apiVersion: v1
kind: Service
metadata:
  name: smartchess
spec:
  selector: {app: smartchess}
  ports: [{port: 8080}]
---
# 這是叢集裡第一個公開服務：只有 cloudflared 連得進來，它自己也連不出去。
# 套用後要確認叢集的網路外掛真的有執行 NetworkPolicy，而且 probe 還是正常。
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: smartchess
spec:
  podSelector: {matchLabels: {app: smartchess}}
  policyTypes: [Ingress, Egress]
  ingress:
    - from:
        - podSelector: {matchLabels: {app: cloudflared-smartchess}}   # 改成實際的 label
      ports: [{port: 8080}]
  egress: []
```

## Cloudflare（`chess.fanofcode.online`）

1. **新建一個 tunnel**，只給這個服務用，不動現有的兩筆 DNS 紀錄。路由：`chess.fanofcode.online` → `http://smartchess.<namespace>.svc.cluster.local:8080`。不要套 Access，棋盤過不了登入頁。
2. **Configuration Rule，只套用 `http.host eq "chess.fanofcode.online"`**：關閉 Browser Integrity Check，Security Level 調到最低。後者是避免姪子家的 IP 信譽不好時跳出驗證頁，棋盤過不了驗證頁。
3. **Bot Fight Mode 維持關閉**。它是整個網域一起開關，[不能用規則排除](https://developers.cloudflare.com/bots/get-started/bot-fight-mode/#limitations)單一主機名稱。以後要為別的服務打開之前，先想到棋盤。
4. **Rate limiting rule**：同一個 IP 10 秒內超過 150 次就擋 10 秒。棋盤正常用量遠低於這個數字。
   - 如果是 Free 方案：只有 1 條規則，而且[條件只能用路徑，不能用主機名稱](https://developers.cloudflare.com/waf/rate-limiting-rules/#availability)，所以寫 `starts_with(http.request.uri.path, "/v1/") or starts_with(http.request.uri.path, "/c/")`。這會套用到整個網域，先確認根網域的服務沒有用這兩個路徑。
   - 付費方案可以再加上 `http.host` 條件。
5. 網址一律用 `https://`。韌體已經會拒絕正式棋盤用 `http://`；角色卡寫入的網址也要是 `https://`。

## 後端自己的限制

Tunnel 後面看到的來源 IP 都一樣，所以後端不看 IP，照身分分開算：

| 對象 | 平均 | 瞬間 | 超過時 |
|---|---|---|---|
| 每塊棋盤（token 正確） | 每秒 10 次 | 50 次 | 503，棋盤會自動重試 |
| 每塊棋盤的角色卡 | 每秒 1 次 | 10 次 | 429 |
| 每塊棋盤的設定頁 | 每秒 5 次 | 30 次 | 429 |
| 其他全部（token 或卡片代碼錯誤） | 合計每秒 20 次 | 40 次 | 503，卡片頁是 429 |

有人狂送錯誤的 token 時，用的是最後一格的額度，不會影響棋盤。但是這擋不住「猜」：真正的防線是 token 夠長，依 IP 擋人交給 Cloudflare。

引擎同時只算一步（`-max-searches`，預設 1）。輪不到的棋盤會看到「思考中」，再問一次就好。

## 部署後檢查

```bash
curl https://chess.fanofcode.online/healthz                       # ok
curl -i -X POST https://chess.fanofcode.online/v1/hello           # 401，而且是後端的 JSON，不是 Cloudflare 的網頁
curl -i -X POST https://chess.fanofcode.online/v1/hello \
  -H 'Authorization: Bearer <token>' -H 'X-Board-Id: nephew-01' \
  -A 'ESP32 HTTP Client/1.0' \
  -d '{"proto":1,"fw":"test","voice_pack":1,"boot_id":"00000001","occ":"0xffff00000000ffff"}'   # 200
```

然後讓真的棋盤連上去下幾步，並看 log：

- `using Maia`：啟動時應該出現。
- `engine failed, using the fallback`：不應該出現。出現代表 Maia 跑不起來，已經換成內建的小引擎。
- `rate limit reached`：正常下棋不應該出現。

從備份還原後，如果某塊棋盤一直收到 500，多半是它的存檔壞了。刪掉 volume 裡的 `<棋盤 id>.json` 就好，只會少掉目前那一盤。

## 韌體要改什麼

目前不用改。查過 `firmware/board` 的設定和 ESP-IDF v5.5.7 的原始碼，HTTPS 本身還沒用實體板子試過：

- **校時**：不需要。ESP-IDF 預設不檢查憑證日期（`CONFIG_MBEDTLS_HAVE_TIME_DATE` 預設關閉，我們也沒有打開），棋盤沒有校時也能連線。代價是過期的憑證不會被擋下；簽發者和主機名稱還是會檢查。以後如果要打開日期檢查，必須同時加上 SNTP 校時，否則開機時一定連不上。
- **root CA**：韌體帶的是完整的憑證清單，包含 Google（GTS Root R1–R4）、Let's Encrypt（ISRG X1、X2）和 SSL.com。Cloudflare 換簽發者不用重燒。
- **User-Agent**：固定送 `ESP32 HTTP Client/1.0`，不是空白。

## 退回原本的做法

後端沒有綁定 k0s。同一個映像檔可以在任何能跑容器的地方執行；要換地方時，搬走 `/data`（不搬也行，只會少掉目前那盤），再把網域指過去。
