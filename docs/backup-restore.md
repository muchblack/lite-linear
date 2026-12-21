# 資料庫備份與還原

SQLite 備份包含全部 Workspace，包括個人與公司資料；存取權限須按兩者合併後的敏感程度管理。JSON 匯出不能作為整庫災難還原來源。**禁止直接 `cp` 運行中的資料庫作為備份**，WAL 可能尚未合併，單獨複製 db 無法保證一致性。

以下以服務帳號 `lite-linear`、設定 `/etc/lite-linear/config.json`、資料庫 `/var/lib/lite-linear/data.db`、備份目錄 `/var/backups/lite-linear` 為例。操作前依實際 `database_path`、`backup_dir` 與部署的服務名稱調整路徑；目錄須事先建立且可由服務帳號寫入。

## 平日備份

```sh
sudo -u lite-linear lite-linear backup --config /etc/lite-linear/config.json
```

成功時 stdout 是「完成檔完整路徑、Tab、bytes」，結束碼為 0；失敗輸出原因至 stderr，結束碼為 1。`backup` 不需 Web 密碼或 Token。備份與服務排程共用檔案鎖；遇到 `backup already running` 表示本次未成功，待既有工作結束後再執行。

服務每天 UTC 02:00 備份，啟動時若當日尚無完成檔會補做；備份使用獨立的 30 分鐘期限。先 `VACUUM INTO` 暫存檔，再做完整性／外鍵／schema 驗證，設為 0600，最後以不覆寫方式安裝為 `data-YYYY-MM-DD.db`。當日重做使用 `data-YYYY-MM-DD-HHMMSS.db`，時間皆為 UTC；同一秒重複名稱會失敗，保留既有檔案。

只有成功安裝後才清理檔名日期早於 UTC 當日減 30 天的正常檔案；剛好 30 天者保留。完成檔一旦安裝成功，備份即回報成功；後續移除暫存連結或清理舊備份失敗時，另記含錯誤原因的 warning，不改變成功結果或 CLI 結束碼，管理者須處理殘留暫存檔或未清除的舊備份。安裝前失敗則記錄錯誤且服務繼續運行。日誌含結果、耗時、成功檔大小及檔名、最近完成檔的 mtime；mtime 不是快照涵蓋到的資料時間。每日排程的目標 RPO 為 24 小時，錯過備份時不保證此目標。

## 還原步驟

1. **停止服務、暫停自動重啟及外部寫入。** 依部署管理方式停止服務，例如 `sudo systemctl stop lite-linear`。確認沒有另一個服務、CLI 或其他程序開啟目標 db（可用 `sudo lsof /var/lib/lite-linear/data.db` 檢查）。記錄開始時間、使用的程式版本與所選備份。還原期間不可執行正式資料庫 migration。

2. **保留回退資料。** 建立專用回退目錄，將現有 db、同名 `-wal`、`-shm` 一起移出 `database_path`，另存設定與目前使用的 binary。以下路徑須是本次操作專用且不存在的目錄；任一移動失敗便停止操作，勿繼續啟動。

   ```sh
   sudo mkdir -m 0700 /var/lib/lite-linear/rollback-20261130
   sudo cp -p /etc/lite-linear/config.json /var/lib/lite-linear/rollback-20261130/config.json
   sudo cp -p /usr/local/bin/lite-linear /var/lib/lite-linear/rollback-20261130/lite-linear
   sudo mv /var/lib/lite-linear/data.db /var/lib/lite-linear/rollback-20261130/
   for suffix in -wal -shm; do
     if sudo test -e "/var/lib/lite-linear/data.db$suffix"; then
       sudo mv "/var/lib/lite-linear/data.db$suffix" /var/lib/lite-linear/rollback-20261130/ || exit 1
     fi
   done
   ```

   不得把新快照與舊 WAL／SHM 混用。不要刪除回退目錄。

3. **在隔離目錄驗證備份。** 從本機完成檔或異機副本取回選定檔案，只複製已停止寫入的完成備份。下例所選日期須換成實際檔名。

   ```sh
   sudo install -d -m 0700 -o lite-linear -g lite-linear /var/lib/lite-linear/restore-check
   sudo install -m 0600 -o lite-linear -g lite-linear /var/backups/lite-linear/data-2026-11-30.db /var/lib/lite-linear/restore-check/data.db
   sudo -u lite-linear lite-linear backup verify --file /var/lib/lite-linear/restore-check/data.db
   ```

   `backup verify` 不讀設定、不開啟正式 DB、不 migration，也不修改快照或建立 sidecar；僅用於靜止的備份，不能用來驗證正在寫入的 WAL 資料庫。成功印出 `ok`、Tab、schema 版本，結束碼為 0；必須通過 integrity_check 恰一列 `ok`、foreign_key_check 零列，以及 schema 版本等於 binary。

   缺檔、空檔、目錄、損毀檔、非本系統資料庫均拒絕。`schema newer than binary` 代表需使用較新的相容 binary；`schema older than binary, needs migration` 代表須先在隔離副本上以相容版本或受控升級流程處理，再重新驗證。不要直接對唯一備份或正式位置試 migration。驗證失敗就停止還原，改選其他備份或走回退。

4. **安裝已驗證的快照。** 確認正式位置沒有殘留舊 db、WAL 或 SHM，將隔離副本複製到設定的 `database_path`，修正擁有者與 0600 權限。保留原始完成備份。

   ```sh
   sudo install -m 0600 -o lite-linear -g lite-linear /var/lib/lite-linear/restore-check/data.db /var/lib/lite-linear/data.db
   sudo -u lite-linear lite-linear backup verify --file /var/lib/lite-linear/data.db
   ```

5. **啟動與功能檢查。** 使用與 schema 相容的 binary 啟動，例如 `sudo systemctl start lite-linear`；檢查日誌中 migration、備份與服務狀態。執行 `curl --fail http://127.0.0.1:8080/healthz`（依實際 listen 調整）。登入 UI 後逐一切換兩個 Workspace，確認各自專案、標籤、票券與留言存在；檢查父子票及 blocks／relates 關聯。搜尋一個已知英文完整字詞（FTS）與一段中文（LIKE fallback），應找到對應票券。於既有專案建立一張測試票，確認票號接續備份時的 next_seq、沒有重號，並保留演練紀錄。

6. **記錄結果或回退。** 記錄結束時間、耗時、快照名稱、schema／binary 版本、兩個 Workspace 的檢查結果及新票號。功能檢查未通過時先停止服務、確認無程序開檔，把此次還原後的 db／wal／shm 一起移到另一個失敗調查目錄，再將第 2 步保留的舊 db／wal／shm 整組移回原位置；還原原 binary 與設定、修正服務帳號權限後才啟動。不得只還原 db 而留下另一組 WAL／SHM。回退後再次檢查 healthz 與資料。

## 本機自動演練與異機副本

`cmd/lite-linear` 的 `TestRestoreRehearsal` 會經 Service 建立兩個 Workspace 的專案、標籤、父子票、blocks、留言及中英文內容，透過 CLI 備份，複製到隔離暫存目錄並呼叫 `backup verify`，再用 `store.Open`／`store.Migrate` 與 Service 驗證資料、FTS／LIKE 搜尋及下一個票號。開發環境可執行：

```sh
go test ./cmd/lite-linear/ -run TestRestoreRehearsal
```

這是本機演練，不能替代異機取回測試。異機同步方式見[維運手冊](operations.md)；只同步嚴格完成檔名 `data-YYYY-MM-DD.db` 或 `data-YYYY-MM-DD-HHMMSS.db`，不可同步 `.backup-*` 暫存檔或 `.backup.lock`。服務收到 SIGTERM／SIGINT 時會取消備份排程與進行中的備份，等待工作結束才關閉資料庫。本功能尚未提供 migration 前自動備份；升級前須主動執行手動備份。
