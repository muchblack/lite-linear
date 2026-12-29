# Lite-Linear MCP 使用說明

給要串接 lite-linear 的 AI 用戶端（Agent、桌面 AI 應用）。伺服器端的 Token 產生與撤銷見 [operations.md 的「API Token 與 Agent MCP」](operations.md#api-token-與-agent-mcp)。

## 連線

| 項目 | 值 |
| --- | --- |
| Endpoint | `https://lite-linear.example.com/mcp`（換成實際網域） |
| 傳輸 | Streamable HTTP（無狀態，不需要 session） |
| 認證 | `Authorization: Bearer <Token>` |

認證方式有兩種：

- **固定 API Token（建議）**：管理者依 operations.md 產生一組 Token，雜湊寫進伺服器設定並重啟，原始 Token 交給用戶端。每個用戶端使用一組獨立的 Token，方便個別撤銷。
- **OAuth 授權碼流程**：目前只接受 `https://chatgpt.com/...` 的 client_id（ChatGPT 連接器）。其他用戶端走 OAuth 會收到 400，請改用固定 Token。

用戶端設定範例（支援 `url`／`headers` 格式的用戶端）：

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

Token 可以存取所有 Workspace，請只交給可信任的用戶端。Token 不要提交進版本庫，也不要貼進聊天紀錄。

用 curl 測試連線（應列出 11 個工具）：

```sh
curl -s https://lite-linear.example.com/mcp \
  -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -H 'Accept: application/json, text/event-stream' \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}'
```

## 基本規則

- **每次呼叫都要帶 `workspace_key`**，例如 `personal`、`company`。它只決定這次操作哪個 Workspace，不是權限隔離。
- **回應格式**：成功時回 `{"data": …}`，列表另外附 `next_cursor`。失敗時 `isError: true`，內容為 `{"error":{"code":"…","message":"…"}}`。
- **ID 一律是字串**，例如 `"18"`。票券可以用編號（`LITE-47`）或數字 id。
- **分頁**：`limit` 範圍 1–100，預設 50。`next_cursor` 不為 null 時，帶著它再呼叫一次，直到回 null。
- **時間**：`created_at`／`updated_at` 為 RFC 3339 UTC；`started_on`／`completed_on` 為 `YYYY-MM-DD`。

## 工具一覽

| 工具 | 類型 | 用途 |
| --- | --- | --- |
| `list_projects` | 唯讀 | 列出專案（`id`、`key`、`name`、`name_zh`、`public`） |
| `save_project` | 寫入 | 不帶 `id` 時建立專案；帶 `id` 時修改專案 |
| `list_labels` | 唯讀 | 列出標籤（`id`、`name`） |
| `list_issues` | 唯讀 | 列出票券，可依專案、狀態、優先度、標籤篩選，也可用關鍵字搜尋 |
| `get_issue` | 唯讀 | 票券詳情，包含留言與關聯 |
| `save_issue` | 寫入 | 不帶 `id` 時建立票券；帶 `id`＋`version` 時更新票券 |
| `save_comment` | 寫入 | 新增留言（**不冪等**） |
| `manage_relation` | 寫入 | 新增／移除 blocks、relates 關聯 |
| `list_documents` | 唯讀 | 列出專案文件（不含內文），支援中文搜尋 |
| `get_document` | 唯讀 | 讀取單篇文件，包含全文與版本 |
| `save_document` | 寫入 | 不帶 `id` 時建立文件；帶 `id`＋`version` 時更新文件 |

建立 Label、建立 Workspace 不能透過 MCP，要用網頁、REST API 或 CLI。

### 固定值

- 狀態 `status`：`backlog`、`todo`、`in_progress`、`paused`（暫停）、`done`、`canceled`。沒有「In Review」狀態，等待審查的工作用 `in_progress`。
  `paused` 表示已開始但刻意暫停，與尚待處理的 `todo`／`backlog`、放棄工作的 `canceled` 不同；暫停保留起日且不自動填訖日，恢復 `in_progress` 時保留既有起日。
- 優先度 `priority`：`0` 未設定、`1` 緊急、`2` 高、`3` 中、`4` 低。排序時 `0` 排最前面。

## 專案

`list_projects` 與 `save_project` 回應包含布林值 `public`，新專案預設為 `false`。公開設定無法透過 MCP 修改：`save_project` 在建立與修改時都不接受 `public` 參數，傳入即失敗且不修改任何欄位。請使用「編輯專案」的「公開瀏覽」或 REST PATCH 設定；未登入訪客可透過網頁與六個 REST GET API 唯讀瀏覽公開專案的未封存票券列表、單張票券與留言，以及相關 Workspace、專案與標籤，MCP 仍須 Bearer 認證。匯出 JSON 不包含此欄位，`import linear` 不讀取或改動公開設定。

```json
// 列出
{"workspace_key": "personal"}

// 建立：key 會去頭尾空白、轉大寫，格式為 [A-Z][A-Z0-9]{1,9}
{"workspace_key": "personal", "key": "MUSE", "name": "Muse", "name_zh": "繆思"}

// 修改：id 是 list_projects 回傳的數字 id；至少帶一個欄位，沒帶的欄位維持原值
{"workspace_key": "personal", "id": "18", "name_zh": null}
{"workspace_key": "personal", "id": "18", "key": "MU"}
```

- 改 key 後，舊 key 會保留為別名：舊的票券編號（`MUSE-3`）照樣查得到，回應中的編號會變成新的（`MU-3`）。
- key 已被其他專案用作現行 key 或別名時，回 `KEY_EXISTS`。
- `id` 不接受 key；不存在或屬於其他 Workspace 的 id，回 `NOT_FOUND`。
- 不確定建立是否成功時（例如逾時），先呼叫 `list_projects` 確認，不要直接重送。

## 票券

```json
// 列出：一次只能篩一個狀態
{"workspace_key": "personal", "project_key": "MUSE", "status": "todo", "limit": 50}

// 讀取：回傳 comments、blocks、blocked_by、relates、children
{"workspace_key": "personal", "id": "MUSE-3"}

// 建立：project_key 與 title 必填；建議帶 request_id
{"workspace_key": "personal", "project_key": "MUSE", "title": "串接 lite-linear",
 "description": "Markdown 內文", "priority": 3, "label_ids": ["11"],
 "request_id": "muse-create-20261218-001"}

// 更新：先用 get_issue 取得 version，只帶要改的欄位
{"workspace_key": "personal", "id": "MUSE-3", "version": 2, "status": "in_progress"}
```

- **建立時的冪等性**：逾時或不確定是否成功時，用**同一個** `request_id` 重送，不會重複建立。同一個 `request_id` 配上不同內容，會回 `IDEMPOTENCY_CONFLICT`。
- **更新時的樂觀鎖**：`version` 必填。回 `VERSION_CONFLICT` 時，重新 `get_issue` 取得最新 version 再送一次。
- 封存用 `archived: true`；列表預設不含已封存的票券，要包含時帶 `include_archived: true`。
- 子票設定 `parent_id`（父票的數字 id）；更新時傳 `null` 可以解除。
- 可清空的欄位（傳 `null`）：`estimate_hours`、`actual_hours`、`started_on`、`completed_on`、`tokens_claude`、`tokens_codex`、`tokens_agy`。
- `label_ids` 的 id 要從 `list_labels` 取得。各 Workspace 的 id 都不同，不要寫死。

## 留言與關聯

```json
// 留言：不冪等，不確定是否成功時先 get_issue 檢查 comments，再決定要不要重送
{"workspace_key": "personal", "issue_id": "MUSE-3", "body": "已完成第一階段"}

// 關聯：issue_id 擋住 related_issue_id；type 為 blocks 或 relates
{"workspace_key": "personal", "action": "add", "type": "blocks",
 "issue_id": "MUSE-3", "related_issue_id": "MUSE-4"}
```

重複新增或移除同一條關聯會回 `{"changed": false}`，不會出錯。會形成循環的 blocks 關聯回 `CYCLE_DETECTED`。

## 文件

```json
// 列出（不含內文），query 支援中文，多個字詞用空白分隔且必須全部符合
{"workspace_key": "personal", "project_key": "MUSE", "query": "串接 規格"}

// 讀取全文
{"workspace_key": "personal", "id": "5"}

// 建立
{"workspace_key": "personal", "project_key": "MUSE", "title": "串接規格",
 "body": "# 內文", "request_id": "muse-doc-001"}

// 更新：用 get_document 取得 version
{"workspace_key": "personal", "id": "5", "version": 1, "body": "# 新內文"}
```

冪等性與樂觀鎖的規則和票券相同。每次更新都會保留舊版本的歷程。

## 錯誤碼

| code | 意義 | 處理方式 |
| --- | --- | --- |
| `INVALID_ARGUMENT` | 參數缺漏、格式錯誤、未知欄位 | 修正參數；不要原樣重送 |
| `NOT_FOUND` | Workspace、專案、票券或文件不存在 | 檢查 `workspace_key` 與 id |
| `VERSION_CONFLICT` | version 不是最新的（`details.current_version` 會附上最新值） | 重新讀取後再送 |
| `IDEMPOTENCY_CONFLICT` | 同一個 `request_id` 配上了不同內容 | 新的建立請求換一個 `request_id` |
| `KEY_EXISTS` | 專案 key 已被使用（含別名） | 換一個 key |
| `CYCLE_DETECTED` | blocks 關聯會形成循環 | 調整關聯方向 |
| `INVALID_CURSOR` | cursor 過期或不屬於這次查詢 | 從第一頁重新查詢 |

Schema 不允許未知欄位（`additionalProperties: false`），多帶任何欄位都會回 `INVALID_ARGUMENT`。

## 建議的串接流程

1. `list_projects` 找到目標專案的 `key`。專案不存在的話，用 `save_project` 建立。
2. `list_labels` 取得要用的標籤 id。
3. 讀取資料用 `list_issues`（照著 `next_cursor` 翻頁）和 `get_issue`。
4. 建票時帶 `request_id`；改票前先 `get_issue` 取得 `version`。
5. 留言前想清楚要不要送；不確定是否成功時，先讀取再決定是否重送。
