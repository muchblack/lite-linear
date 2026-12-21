import test from 'node:test';
import assert from 'node:assert/strict';
import * as errors from '../assets/app/errors.js';

test('T3 shared error messages preserve known codes and unknown fallbacks', () => {
  assert.equal(typeof errors.errorText, 'function');
  for (const [code, message] of Object.entries({
    KEY_EXISTS: 'key 已存在',
    INVALID_ARGUMENT: '輸入格式不正確，請檢查欄位',
    IDEMPOTENCY_CONFLICT: '此送出識別碼已使用於不同內容，請重新開啟表單',
    DATABASE_BUSY: '資料庫忙碌，請重試',
    NETWORK_ERROR: '連線失敗，請重試',
    CYCLE_DETECTED: '此設定會造成循環關係，請選擇其他票券',
    NOT_FOUND: '找不到票券或指定的資料',
    VERSION_CONFLICT: '票券已被其他操作更新，請重新載入後再儲存'
  })) assert.equal(errors.errorText({ code, message: 'server message' }), message);
  assert.equal(errors.errorText({ code: 'UNKNOWN', message: '伺服器訊息' }), '伺服器訊息');
  for (const error of [undefined, null, {}, { code: 'UNKNOWN' }, { message: '' }])
    assert.equal(errors.errorText(error), '操作失敗，請重試');
});
