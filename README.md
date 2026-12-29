# Lite-Linear

[![CI](https://github.com/muchblack/lite-linear/actions/workflows/ci.yml/badge.svg)](https://github.com/muchblack/lite-linear/actions/workflows/ci.yml)

> A tiny self-hosted issue tracker for one person and their AI agents: a single Go binary with SQLite, a built-in web UI, and an MCP server so Claude Code, Codex, ChatGPT and other agents can read and write tickets. Runs comfortably in 256 MB of RAM. Docs are in Traditional Chinese.

給一個人和他的 AI Agent 用的極簡自架票券系統。單一 Go 執行檔，內含 SQLite 資料庫、網頁介面與 MCP Server，256 MB 記憶體的小主機就跑得動。

## 適合誰

- 想自己架一套輕量的專案管理系統，不想付訂閱費、也不想跑一整組容器的人。
- 讓 Claude Code、Codex 等 AI Agent 直接開票、更新狀態、留言、寫文件的人。

不適合多人團隊：只有一組登入密碼，沒有使用者、權限與通知。

## 功能

- **Workspace／專案／票券**：多個互相隔離的 Workspace（例如個人與公司），票號如 `WEB-12`；專案 key 改名後舊票號仍可查詢。
- **票券**：狀態（backlog、todo、in_progress、paused、done、canceled）、優先度、標籤、父子票、blocks／relates 關聯、留言、預估與實際工時、起訖日（換狀態自動填）、各 Agent 的 token 用量。
- **專案文件**：Markdown 文件，保留每次修改的版本。
- **專案公開唯讀**：可指定專案讓訪客免登入查看未封存票券與留言，開關與檢查步驟見[公開瀏覽](docs/operations.md#公開瀏覽)。
- **網頁介面**：列表與看板（可拖曳換狀態）、全文搜尋（中文可用）、深色模式、鍵盤快捷鍵。前端用 Preact + htm，免打包，全部嵌在執行檔裡。
- **MCP Server**：11 個工具（`list_issues`、`save_issue`、`save_comment`、`save_document`…），支援 Bearer Token 與 OAuth（ChatGPT 連接器）。
- **維運**：內建排程備份與 `backup verify`、從 Linear 匯入、SIGTERM 正常關機、systemd 沙箱化範本。

## 快速開始

需要一台 Linux 主機、一個網域，以及前面擋一層 TLS 反向代理（Nginx、Caddy 或 Cloudflare Tunnel）。服務只監聽 loopback，`public_origin` 必須是 HTTPS。

1. **取得執行檔**：從 [Releases](https://github.com/muchblack/lite-linear/releases) 下載，或自行建置（需要 Go 1.27）：

   ```sh
   go install github.com/muchblack/lite-linear/cmd/lite-linear@latest
   # 或
   CGO_ENABLED=0 go build -o lite-linear ./cmd/lite-linear
   ```

2. **產生登入密碼的雜湊**（互動輸入，不回顯）：

   ```sh
   lite-linear password-hash
   ```

3. **寫設定檔**：複製 [`deploy/config.example.json`](deploy/config.example.json) 到 `/etc/lite-linear/config.json`，填入網域與上一步的雜湊。`database_path` 所在目錄與 `backup_dir` 須先建好且可寫入，否則服務拒絕啟動。

4. **建立 Workspace 與專案**，然後啟動：

   ```sh
   lite-linear workspace create --config /etc/lite-linear/config.json --key personal --name 個人
   lite-linear project create --config /etc/lite-linear/config.json --workspace personal --key HOME --name home
   lite-linear serve --config /etc/lite-linear/config.json
   ```

網頁要從 `public_origin` 的網域經反向代理開啟；直接連 `127.0.0.1` 會被拒絕（403）。正式部署（專用系統帳號、systemd、Nginx、備份）請照[部署與維運手冊](docs/operations.md)，範本在 [`deploy/`](deploy/)。

## 接上 AI Agent（MCP）

MCP endpoint 是 `https://<你的網域>/mcp`。在設定檔的 `api_tokens` 加一把 Token 後，用戶端這樣設定：

```json
{
  "mcpServers": {
    "lite-linear": {
      "url": "https://lite-linear.example.com/mcp",
      "headers": { "Authorization": "Bearer <Token>" }
    }
  }
}
```

Token 的產生方式、工具清單與呼叫範例見 [MCP 使用說明](docs/mcp.md)。

## 從 Linear 匯入

先建立目標 Workspace 與 Project，再以環境變數提供 `LINEAR_API_KEY`（不可放進設定檔或命令列旗標）：

```sh
lite-linear import linear --workspace personal --project APP --linear-project "原專案名稱或 ID" --config /etc/lite-linear/config.json
```

保留原始建立時間、封存狀態、標籤、留言與專案內的父子／關聯；票號重新編配。中斷後可直接重跑，不會重複匯入。詳細限制見[維運手冊](docs/operations.md#從-linear-匯入)。

## 更換登入密碼

1. `lite-linear password-hash` 產生新雜湊。
2. 換進設定檔的 `password_hash`。
3. 重啟服務；所有登入 Session 會失效。

密碼只在第 1 步輸入，不要寫進設定檔、命令列參數或版本庫。

## 架構

- **後端**：Go 標準庫 `net/http` + `embed.FS`、[`modernc.org/sqlite`](https://pkg.go.dev/modernc.org/sqlite)（純 Go，不需要 CGO；WAL + FTS5）、[MCP Go SDK](https://github.com/modelcontextprotocol/go-sdk)
- **前端**：Preact + htm，以 import map 載入，沒有建置步驟
- **部署**：單一靜態執行檔 + systemd + TLS 反向代理

## 開發

```sh
go test ./...
node --test web/tests/
```

## 授權

[MIT](LICENSE)。Lite-Linear 與 Linear 官方無關；「Linear」為其所有者的商標，本專案僅提供資料匯入。
