export function errorText(error) {
  const messages = {
    KEY_EXISTS: 'key 已存在',
    INVALID_ARGUMENT: '輸入格式不正確，請檢查欄位',
    IDEMPOTENCY_CONFLICT: '此送出識別碼已使用於不同內容，請重新開啟表單',
    DATABASE_BUSY: '資料庫忙碌，請重試',
    NETWORK_ERROR: '連線失敗，請重試',
    CYCLE_DETECTED: '此設定會造成循環關係，請選擇其他票券',
    NOT_FOUND: '找不到票券或指定的資料',
    VERSION_CONFLICT: '票券已被其他操作更新，請重新載入後再儲存'
  };
  return messages[error?.code] || error?.message || '操作失敗，請重試';
}
