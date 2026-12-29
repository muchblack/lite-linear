# 部署與維運手冊

以下以 Linux amd64、systemd、Nginx 為例。網域 `lite-linear.example.com`、憑證路徑與異機目的地都是占位值，須自行替換。

## 從 Linear 匯入

目標 Workspace 與 Project 必須已存在。API key 只讀取環境變數 `LINEAR_API_KEY`，不接受旗標或設定檔欄位。可由祕密管理工具注入，或在互動 shell 中讀取（輸入不回顯、不留在歷史紀錄）：

```sh
read -r -s -p 'Linear API key: ' LINEAR_API_KEY
export LINEAR_API_KEY
lite-linear import linear --workspace personal --project APP --linear-project "原專案名稱或 ID" --config /etc/lite-linear/config.json
unset LINEAR_API_KEY
```

以上 `read` 範例使用 Bash。來源名稱不分大小寫；重名時改用錯誤訊息列出的 Project ID。命令先抓完所有分頁才寫入，最長執行 30 分鐘。遇到認證、網路、限流或回應格式錯誤時不匯入資料，可排除問題後重跑。

票號依來源建立時間重新編配，接續目標專案現有票號；建立時間轉為 UTC，精度為秒。留言以 `cli` 寫入，內文標明原作者及時間。匯入包含標籤、封存狀態、專案內父子關係、`blocks` 與 `related`（轉為 `relates`）。集合外的父票／關聯與其他關聯種類會列為 skipped；不匯入指派者、附件或變更歷程。

stdout 列出 imported／skipped／failed 計數及逐項結果；skipped／failed 包含票券、父票與關聯項目。有任何 failed 時結束碼為 1，其餘為 0。單張票券及其所有留言採同一交易，失敗可安全重跑；已匯入的票券即使 Linear 內容改變仍會跳過，不覆寫本地資料。標籤另行建立，票券失敗時可能保留未使用標籤。

## 列出與撤銷 OAuth 授權

CLI 與服務共用資料庫，請以服務帳號執行：

```sh
sudo -u lite-linear /usr/local/bin/lite-linear oauth list --config /etc/lite-linear/config.json
sudo -u lite-linear /usr/local/bin/lite-linear oauth revoke --id 1 --config /etc/lite-linear/config.json
```

`oauth list` 只列出仍有有效 access token，或未使用且有效 refresh token 的授權。每行以 Tab 分隔「整數 ID、用戶端名稱、授權時間、最後使用時間」，不含標題；時間為 UTC，格式為 `2006-01-02 15:04:05`，從未呼叫 `/mcp` 時最後使用時間顯示 `-`。最後使用時間最多每 60 秒更新一次；沒有有效授權時不輸出，結束碼為 0。

Token 外洩或停用用戶端時，用清單的整數 ID 撤銷授權。成功輸出 `revoked<Tab>ID`，結束碼為 0；該次授權及後續輪替的所有 access／refresh token 立即失效，其他授權與設定檔的固定 API token 不受影響。ID 缺漏、格式錯誤、不存在或已失效時，錯誤寫入 stderr，結束碼為 1，不刪除資料。清單不輸出 token 或內部雜湊；舊版沒有 grant_id 的 access token 不在此清單，會在原本的一小時期限到期。

## 建置執行檔

使用 Go 1.27（專案工具鏈 go1.27.4），在原始碼根目錄執行：

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o lite-linear ./cmd/lite-linear
```

將執行檔、`deploy/` 範本與本手冊帶到主機。以下安裝指令從包含這些檔案的目錄執行，適用 Debian／Ubuntu；先安裝 Nginx、OpenSSL、rsync，並準備有效的 TLS 憑證。

## 首次安裝

建立專用系統帳號，無登入 shell、無家目錄；所有目錄均須在第一次啟動前建立。資料目錄之後由 unit 的 `StateDirectory` 管理，先建立可讓初始化 CLI 使用。

```sh
sudo useradd --system --user-group --no-create-home --home-dir /nonexistent --shell /usr/sbin/nologin lite-linear
sudo install -m 0755 -o root -g root lite-linear /usr/local/bin/lite-linear
sudo install -d -m 0750 -o root -g lite-linear /etc/lite-linear
sudo install -d -m 0700 -o lite-linear -g lite-linear /var/lib/lite-linear
sudo install -d -m 0700 -o lite-linear -g lite-linear /var/backups/lite-linear
/usr/local/bin/lite-linear password-hash
sudo install -m 0640 -o root -g lite-linear /dev/null /etc/lite-linear/config.json
sudoedit /etc/lite-linear/config.json
```

`password-hash` 在終端機互動讀取並確認密碼，不回顯；將輸出的 bcrypt 雜湊填入設定。不要把密碼或原始 Token 當作命令列參數，以免寫進 shell 歷史或被程序列表讀取。

設定檔是嚴格 JSON，拒絕未知欄位。下列列出全部欄位；先替換網域與密碼雜湊，`api_tokens` 可先留空：

```json
{
  "listen": "127.0.0.1:8080",
  "public_origin": "https://lite-linear.example.com",
  "database_path": "/var/lib/lite-linear/data.db",
  "password_hash": "<貼上 password-hash 產生的 bcrypt 雜湊>",
  "api_tokens": [],
  "backup_dir": "/var/backups/lite-linear"
}
```

`public_origin` 不含路徑或結尾斜線，必須與 Nginx 的 HTTPS 網域一致。服務只接受 loopback 監聽；資料與備份目錄缺少或不可寫時會拒絕啟動。

```sh
sudo chown root:lite-linear /etc/lite-linear/config.json
sudo chmod 0640 /etc/lite-linear/config.json
sudo install -m 0644 deploy/lite-linear.service /etc/systemd/system/lite-linear.service
sudo systemctl daemon-reload
sudo systemctl enable --now lite-linear
sudo systemctl status lite-linear --no-pager
curl --fail http://127.0.0.1:8080/healthz
sudo journalctl -u lite-linear -n 50 --no-pager
```

unit 使用 `UMask=0077`，僅允許寫入資料目錄、備份目錄與隔離的暫存空間；設定保持 root 管理。不要把服務帳號改成 root，也不要為方便操作而放寬設定與備份權限。

## 建立 Workspace、專案與標籤

CLI 與服務共用資料庫；以下每個命令均以服務帳號執行並明確指定設定檔。個人與公司 Workspace 的專案、標籤各自獨立。

```sh
sudo -u lite-linear /usr/local/bin/lite-linear workspace create --config /etc/lite-linear/config.json --key personal --name 個人
sudo -u lite-linear /usr/local/bin/lite-linear workspace create --config /etc/lite-linear/config.json --key company --name 公司
sudo -u lite-linear /usr/local/bin/lite-linear project create --config /etc/lite-linear/config.json --workspace personal --key HOME --name 生活
sudo -u lite-linear /usr/local/bin/lite-linear project create --config /etc/lite-linear/config.json --workspace company --key WORK --name work --name-zh 工作
sudo -u lite-linear /usr/local/bin/lite-linear label create --config /etc/lite-linear/config.json --workspace personal --name 待辦 --color '#2563EB'
sudo -u lite-linear /usr/local/bin/lite-linear label create --config /etc/lite-linear/config.json --workspace company --name 待確認 --color '#D97706'
```

專案建立時可用 `--name-zh` 選填中文名稱（`name_zh`），省略時儲存為 NULL。有填時去除頭尾空白後須為 1–100 個 Unicode 字元，空字串或只有空白會失敗。UI 顯示「中文名稱（KEY）」，未填則顯示「name（KEY）」。

建立後可在專案頁按「編輯專案」修改 key、英文與中文名稱，以及勾選「公開瀏覽」；中文名稱輸入留空即可清除。公開專案的票券與文件分頁會在標題旁顯示「公開」；訪客權限與開關檢查步驟見[公開瀏覽](#公開瀏覽)。修改 key 後介面會切換到新 key 的專案路徑，若正在文件分頁則保留該分頁。REST 也可使用 Bearer Token 更新：

```sh
curl --fail -X PATCH 'https://lite-linear.example.com/api/workspaces/company/projects/WORK' \
  -H "Authorization: Bearer $LITE_LINEAR_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"key":"TEAM","name_zh":"工作"}'
```

此操作接受 `key`、`name`、`name_zh`、`public`，至少須提供一個欄位；未提供的欄位保留原值。`key` 必須是字串，去除頭尾空白並轉大寫後須符合 `^[A-Z][A-Z0-9]{1,9}$`，不可為 `null`。名稱字串須在去除頭尾空白後為 1–100 個 Unicode 字元；`name` 必須是字串，傳入 `{"name_zh":null}` 會清除中文名稱。`public` 只接受 JSON 布林值，例如 `{"public":true}`；`null`、字串、數字、物件與陣列均回 400。多欄位一起提交時，只要任一無效就都不修改（400 `INVALID_ARGUMENT`）；未知欄位也回 400。同值提交不寫入或記錄更新日誌，公開設定變更使用既有「Project 已更新」INFO 記錄，包含 actor、workspace_key、key 與新布林值 public。

REST 專案的列表、建立與 PATCH 回應均包含布林值 `public`。REST POST 與 MCP `save_project` 不接受 `public`；REST、MCP、CLI 建立的專案預設不公開，沒有 CLI 公開設定旗標。MCP 可讀取但不能修改公開設定。匯出 JSON 維持原格式、不含 `public`；`import linear` 不讀取或寫入此設定，匯入既有公開專案也不會清除它。單獨改 key 保留公開值，PATCH 舊 key 別名仍可切換設定。

改 key 後，票券會立即使用新編號，例如 `WORK-41` 改為 `TEAM-41`；舊 key 會保留為專案別名，舊票券編號仍可查詢。建立票券／文件、依專案 key 列出票券／文件，以及 PATCH 專案的 URL 也接受舊 key。別名限同一 workspace，會阻擋其他專案建立或改用該 key（409 `KEY_EXISTS`）。連續改名會保留所有舊 key；改回自己的別名時會移除該別名，並保留剛取代的 key。舊 key 的網頁專案路徑不會自動導向，全文搜尋舊編號的行為不變。

MCP 可用 `save_project` 建立專案（同樣不可重用別名），或帶入 `list_projects` 回傳的數字字串 `id` 修改專案。修改時至少提供 `key`、`name`、`name_zh` 其中一項；省略的欄位維持原值，`name_zh: null` 清除中文名稱。修改 key 會保留舊 key 為別名，舊的 Issue 識別碼仍可解析。

## 公開瀏覽

公開瀏覽讓未登入訪客唯讀查看指定專案。開啟前，先檢查既有票券描述與留言是否含密碼、內部網址或個人資料；系統不會自動偵測或遮蔽這些內容。

訪客看得到公開專案的未封存票券（列表、看板、搜尋、單張票券、描述、留言與日期）、這些票券使用的標籤，以及公開專案和所屬 Workspace。訪客看不到私人專案、封存票券、文件、活動歷程、工時、Token 用量，以及本身不可見的關聯票券、子票券與父票券；也不能匯出、使用 MCP 或執行任何寫入。

### 開啟與關閉

登入網頁後，進入專案頁的「編輯專案」，勾選「公開瀏覽」並儲存即可開啟；取消勾選並儲存即可關閉。也可以用 REST PATCH；以下使用已安全注入環境變數的 Token，不要把 Token 值直接寫進命令列：

```sh
curl --fail -X PATCH 'https://lite-linear.example.com/api/workspaces/company/projects/WORK' \
  -H "Authorization: Bearer $LITE_LINEAR_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"public":true}'
```

關閉時使用同一個 URL，將內容改為 `{"public":false}`：

```sh
curl --fail -X PATCH 'https://lite-linear.example.com/api/workspaces/company/projects/WORK' \
  -H "Authorization: Bearer $LITE_LINEAR_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"public":false}'
```

MCP 與 CLI 不能修改公開設定。關閉後下一次請求即生效，但無法收回已被看過、下載或複製的內容。網頁回應的 `X-Robots-Tag: noindex` 是請搜尋引擎不要索引，不是存取控制；任何知道網址的人仍能讀取公開內容。

新建立的專案一律不公開；匯出 JSON 不包含公開設定，匯入也不攜帶它。`import linear` 匯入既有公開專案時會保留公開設定，匯入的未封存票券會立即公開。資料庫備份與還原會保留公開設定；還原較舊備份也會恢復當時的設定，還原後務必重新檢查公開專案。備份與還原依[資料庫備份與還原](backup-restore.md)操作。

### 用未登入請求檢查

先準備同一 Workspace 內一個公開專案與一個私人專案。以下 `company`、`WORK`、`PRIVATE`、`MISSING` 都是占位值，請替換；`MISSING` 必須是確定不存在的專案 key。這些請求不帶 Cookie 或 Authorization，也不使用 HEAD（訪客只放行 GET）。

```sh
base='https://lite-linear.example.com'
workspace='company'
public_project='WORK'
private_project='PRIVATE'
missing_project='MISSING'

curl -sS -i "$base/api/workspaces/$workspace/issues?project_key=$public_project"
curl -sS -i "$base/api/workspaces/$workspace/issues?project_key=$private_project"
curl -sS -i "$base/api/workspaces/$workspace/issues?project_key=$missing_project"
curl -sS -i -X PATCH "$base/api/workspaces/$workspace/projects/$public_project" \
  -H 'Content-Type: application/json' -d '{"public":false}'
```

預期第一個回 200（公開專案沒有票券時仍是 200、空列表），並有 `X-Read-Only: true` 與 `Cache-Control: no-store`。私人與不存在專案都回相同的 401 `UNAUTHENTICATED`；未登入的 PATCH 也回 401、不修改設定。訪客 API 回應都有上述唯讀與禁止快取標頭。

接著用網頁或前述帶 Token 的 REST 請求關閉公開，再執行：

```sh
curl -sS -i "$base/api/workspaces/$workspace/issues?project_key=$public_project"
curl -sS -i "$base/api/workspaces/$workspace/projects"
```

原公開專案的查詢應回 401。專案列表若仍有其他公開專案則回 200、只列出那些專案；該 Workspace 完全沒有公開專案時，列表也回 401。整個服務都沒有公開專案時，未登入的 `GET /api/workspaces` 也回 401。

### API 頻率限制

Nginx 範本按用戶端 IP 限制所有 `/api/` 請求，包含未登入訪客、已登入使用者和 Bearer API 腳本；同一 IP 共用額度。預設平均每秒 10 次（`rate=10r/s`），可額外突發 40 次（`burst=40`），額度內立即通過（`nodelay`），超過回 429。這是代理層設定，應用程式本身沒有這項 API 限流。`/`、`/assets/` 靜態檔與 `/mcp` 不套用此限制；`/auth/login` 使用應用程式既有的登入限流。

畫面只在分頁可見時輪詢，每次完成後再等 5 秒；票券列表會循序重新讀取所有已載入分頁，每頁一個請求。預設值可容納一般瀏覽與輪詢，但數十個已載入分頁、多個頁籤或同一 IP 的多位訪客仍可能碰到限制，API 腳本也會占用額度。提高 `rate` 可放寬持續流量，提高 `burst` 可容納更多瞬間請求；降低則收緊。移除 `nodelay` 會讓突發請求排隊延遲。`zone=lite_linear_api:10m` 的 10 MB 用來記錄 IP 狀態，訪客 IP 數多時可增加，減少會縮小可追蹤的 IP 數量。修改後先 `sudo nginx -t`，成功才 `sudo systemctl reload nginx`。

部署後先執行上面的單次 GET，確認回 200，再於可接受短暫限流的時段從同一 IP 並行送出請求：

```sh
seq 1 100 | xargs -P 20 -I REQUEST curl -sS -o /dev/null -w '%{http_code}\n' \
  'https://lite-linear.example.com/api/workspaces/company/issues?project_key=WORK'
```

將網址替換成已開啟公開的專案，預期快速超出額度時可看到 429，停止後等待額度恢復，再做單次 GET 應回 200。若網路較慢、請求未超過每秒 10 次，這次檢查可能沒有 429，可在維護時段增加並行數後重試。此檢查會暫時影響同 IP 的瀏覽與腳本。

### 前方還有代理、CDN 或 Tunnel

範本的 IP key 是 Nginx 看到的 `$remote_addr`（以 `$binary_remote_addr` 儲存）。前方若還有反向代理、CDN 或 Tunnel，這個 IP 通常是代理，因此所有訪客會共用一份額度，直到 Nginx 還原真實 IP。以同主機 cloudflared 透過 IPv4 loopback 連入 Nginx、並由 Cloudflare 提供訪客 IP 為例，在 HTTPS `server` 區塊加入：

```nginx
set_real_ip_from 127.0.0.1;
real_ip_header CF-Connecting-IP;
```

僅信任代理實際連入的地址；若走 IPv6 loopback 才另加 `set_real_ip_from ::1;`，外部代理則填其確實受信任的來源地址或網段。不要信任所有來源，否則用戶端能偽造標頭與 IP、繞過限流。還原後仍保持範本覆寫 `X-Forwarded-For $remote_addr`，不要追加用戶端自帶的轉送鏈，信任邊界見[Nginx 與 TLS](#nginx-與-tls)。若 Tunnel 或代理直接連應用程式的 8080 埠，就會繞過這份 Nginx 範本及其限流；須讓流量經過 Nginx 才生效。

## Nginx 與 TLS

```sh
sudo install -m 0644 deploy/nginx-lite-linear.conf /etc/nginx/sites-available/lite-linear
sudoedit /etc/nginx/sites-available/lite-linear
sudo ln -s /etc/nginx/sites-available/lite-linear /etc/nginx/sites-enabled/lite-linear
sudo nginx -t
sudo systemctl reload nginx
curl --fail https://lite-linear.example.com/healthz
```

編輯時替換所有網域及 `ssl_certificate`／`ssl_certificate_key` 路徑，確保憑證已存在。只有 `nginx -t` 成功才能 reload；沒有 `sites-available` 慣例的系統可改放 `conf.d`。

每個代理 location 都覆寫 `Host`、`X-Forwarded-Proto`、`X-Forwarded-For`，來源 IP 使用 `$remote_addr`。應用程式只信任 loopback 代理送來的最後一筆 IP，因此不可改為追加任意用戶端送入的轉送鏈。範本假設 Nginx 直接面向用戶端；另加 CDN／代理時須重新核對信任邊界。

`/mcp` 關閉 buffering，使用 HTTP/1.1、清空 Connection 標頭，讀取逾時設為 300 秒。應用程式只設 5 秒 `ReadHeaderTimeout`，不設整體 Read／WriteTimeout，以容許串流；Nginx 的 300 秒是兩次上游讀取間的閒置期限。Web 使用內建登入，MCP 使用 Bearer Token。

## API Token 與 Agent MCP

在可信任的管理主機離線產生隨機 Token，限制檔案權限。以下將原始 Token 存於檔案，不把值放入命令列歷史；執行前確認該檔案不存在，避免覆寫既有憑證。

```sh
umask 077
openssl rand -hex 32 > lite-linear-agent.token
tr -d '\n' < lite-linear-agent.token | openssl dgst -sha256 -r | cut -d ' ' -f 1
sudoedit /etc/lite-linear/config.json
```

雜湊的是 Token 文字本身，不含檔案結尾換行。將輸出的 64 位小寫十六進位 SHA-256 放入 `api_tokens`，例如下列結構；占位值須替換，原始 Token 不得寫入伺服器設定。

```json
"api_tokens": [
  {"name": "agent-main", "digest": "<64 位小寫 SHA-256 十六進位雜湊>"}
]
```

```sh
sudo systemctl restart lite-linear
curl --fail http://127.0.0.1:8080/healthz
```

每個 Agent 使用不同名稱與 Token，便於撤銷。設定只在啟動時載入；新增或輪替後須 restart。撤銷方式是移除相應項目，再 restart。Token 可存取全部 Workspace，`workspace_key` 是工具的操作範圍，並非權限隔離；只交給可讀取全部資料的 Agent。

MCP endpoint 為 `https://lite-linear.example.com/mcp`，傳輸使用 Streamable HTTP，標頭為 `Authorization: Bearer <原始 Token>`。下面是支援 `url`／`headers` 的用戶端設定範例；依用戶端格式調整，將 Token 檔內容以安全方式貼入受保護的設定或憑證儲存區，去除結尾換行，不要提交版本庫。

```json
{
  "mcpServers": {
    "lite-linear": {
      "url": "https://lite-linear.example.com/mcp",
      "headers": {
        "Authorization": "Bearer <原始 Token>"
      }
    }
  }
}
```

每次工具呼叫都必須傳入 `workspace_key`，例如 `personal` 或 `company`；切換 Workspace 時也須明確變更此參數。

提供的 tools：`list_projects`、`list_labels`、`list_issues`、`get_issue`、`list_documents`、`get_document`（唯讀），以及 `save_project`、`save_issue`、`save_comment`、`manage_relation`、`save_document`。`list_projects` 回傳的 `key` 就是 `project_key`，並包含中文名稱 `name_zh`（未填時為 null）；`list_labels` 回傳的 `id` 填進 `save_issue` 的 `label_ids`。`save_project` 不帶 `id` 時建立 Project：必填 `workspace_key`、`key`、`name`，選填 `name_zh`（省略或 null 表示無中文名稱）；帶 `list_projects` 回傳的數字字串 `id` 時修改該工作區內的專案，不接受 key 或別名作為 id。修改時至少提供 `key`、`name`、`name_zh` 其中一項，省略的欄位維持原值，`name_zh: null` 清除中文名稱，修改 key 會保留舊 key 為別名。建立結果不確定時，先呼叫 `list_projects` 確認，再決定是否重送。建立 Label 仍須透過 REST API 或 CLI。

`list_documents` 與 REST 文件列表 `GET /api/workspaces/{workspace_key}/documents` 均接受 `query` 關鍵字搜尋（支援中文）；多個字詞以空白分隔，必須全部符合，英文比對完整字詞。

## 更新與回退

先完成[手動備份與驗證](backup-restore.md)，記錄目前 binary／schema 版本，保留升級前快照。下例 `lite-linear` 是已建置的新版本；保留的 `.previous` 不可被後續失敗重試覆寫。

票券狀態支援 `backlog`、`todo`、`in_progress`、`paused`（暫停）、`done`、`canceled`。`paused` 表示已開始但刻意暫停，與尚待處理的 `todo`／`backlog`、放棄工作的 `canceled` 不同；暫停保留起日且不自動填訖日，恢復進行時保留既有起日。REST 與 MCP 可建立、更新及篩選此狀態，前端操作另由 LITE-49 提供。

Migration 0010 會重建 `issues` 表以加入 `paused`。部署前務必用目前版本執行手動 `backup` 與 `backup verify`（步驟見上述備份文件），驗證成功才部署；啟動後確認 `/healthz` 正常。回退舊版須連同升級前備份還原。

Migration 0011 新增專案 `public` 欄位，既有專案預設不公開；遷移僅向前，回退須還原升級前備份並搭配對應版本執行檔。

```sh
sudo -u lite-linear /usr/local/bin/lite-linear backup --config /etc/lite-linear/config.json
sudo cp -p /usr/local/bin/lite-linear /usr/local/bin/lite-linear.previous
sudo systemctl stop lite-linear
sudo install -m 0755 -o root -g root lite-linear /usr/local/bin/lite-linear
sudo systemctl start lite-linear
curl --fail http://127.0.0.1:8080/healthz
sudo journalctl -u lite-linear -n 50 --no-pager
```

再確認 HTTPS、登入、兩個 Workspace 與 MCP，並透過公開網址檢查前端資源標頭：

```sh
curl -sI https://lite-linear.example.com/assets/app/main.js
curl -sI https://lite-linear.example.com/assets/vendor/htm-3.1.1/htm.module.js
```

App 資源應有 `Cache-Control: no-cache` 與 `ETag`；vendor 資源應有 `Cache-Control: public, max-age=31536000, immutable`。vendor 路徑取自 `index.html` 的 import map，版本更新時須跟著調整檢查指令。

這次修正前的資源回應沒有快取標頭，Cloudflare／瀏覽器可能仍保留舊資源最多約 4 小時（Cloudflare 預設 `max-age=14400`）。若更新後仍看到舊前端，可強制重新整理（Ctrl+Shift+R／Cmd+Shift+R），或等待約 4 小時過期；有 Cloudflare 操作權限時，也可清除 `/assets/app/*` 的快取。

若單純 binary 更新失敗且 schema 未變更，可回退：

```sh
sudo systemctl stop lite-linear
sudo install -m 0755 -o root -g root /usr/local/bin/lite-linear.previous /usr/local/bin/lite-linear
sudo systemctl start lite-linear
curl --fail http://127.0.0.1:8080/healthz
```

啟動會執行 migration；資料庫 schema 比 binary 新時，舊版 binary 會拒絕啟動。因此 migration 後的回退必須使用升級前備份，依[還原步驟](backup-restore.md#還原步驟)連同相容 binary 還原；不要直接拿舊 binary 開啟新版資料庫，也不要混用不同快照的 WAL／SHM。還原到升級前快照會失去快照之後的寫入，操作前須先保留現況。

## 備份、還原與異機同步

手動備份、驗證、還原與演練統一依[資料庫備份與還原](backup-restore.md)操作。備份包含所有 Workspace，切勿直接複製運行中的正式 db。

建議把備份同步到另一台主機。下面是主機層排程的單向 rsync 範例，只選擇已完成的兩種檔名，排除暫存、鎖檔、目錄及符號連結；不使用 `--delete`，避免本機保留期刪除傳播至異機。請先替換 `backup.example.com` 與路徑，並以實際排程帳號手動驗證 SSH 主機金鑰及傳輸。

```sh
sudo find /var/backups/lite-linear -regextype posix-extended -maxdepth 1 -type f -regex '.*/data-[0-9]{4}-[0-9]{2}-[0-9]{2}(-[0-9]{6})?\.db' -printf '%f\0' | sudo rsync -a --from0 --files-from=- -- /var/backups/lite-linear/ backup-sync@backup.example.com:/srv/backup/lite-linear/
```

將此命令交由主機的 root cron 或 systemd timer 每天執行，例如 UTC 03:00（主機時區不同須換算），並監控失敗；此排程應晚於 UTC 02:00 的備份工作。同步前確認沒有手動替換完成檔的操作。SSH 私鑰放在主機排程帳號的受保護位置，目的端只授權必要的備份目錄；不要把異機憑證交給應用程式或服務帳號。定期從異機取回並驗證還原，僅同步成功不代表可還原。

## 停止、重啟與日誌

```sh
sudo systemctl stop lite-linear
sudo systemctl restart lite-linear
sudo journalctl -u lite-linear -f
```

SIGTERM／SIGINT 會取消備份排程與進行中的備份、停止接收新連線，等待既有 HTTP 請求完成，然後等待備份工作結束才關閉資料庫。正常關閉記錄 `shutdown` 並以 0 結束。HTTP 關閉期限為 20 秒；逾時記錄 `deadline`、強制關閉連線，以 1 結束。unit 的 `TimeoutStopSec=30` 為整個程序保留餘裕；MCP 的 `subscriptions/listen` 串流（2026-07-28 協定，用戶端會一直開著）在關閉開始時就會直接結束，不會等到期限；用戶端須能重新連線。

`Restart=on-failure` 會在異常結束後等待 3 秒重啟；明確執行 `systemctl stop` 不會觸發自動重啟。登入 session 存於記憶體，restart 後全部失效，使用者須重新登入；API Token 依設定檔重新載入。
