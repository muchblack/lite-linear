import test from 'node:test';
import assert from 'node:assert/strict';
import * as search from '../assets/app/search.js';

test('AC3 debounced scoped search aborts and ignores stale responses, handles errors and navigation', async () => {
  assert.equal(typeof search.createSearch, 'function');
  let now = 0, id = 0; const timers = new Map(), calls = [];
  const tick = async ms => {
    now += ms;
    for (const [id, timer] of timers) if (timer.at <= now) { timers.delete(id); timer.fn(); }
    await Promise.resolve(); await Promise.resolve();
  };
  const s = search.createSearch({ workspace: 'ws /',
    request: (url, options) => new Promise(resolve => calls.push({ url, options, resolve })),
    setTimeout: (fn, ms) => { timers.set(++id, { fn, at: now + ms }); return id; },
    clearTimeout: id => timers.delete(id) });
  s.input('first'); await tick(249); assert.equal(calls.length, 0);
  s.input('中文 /'); await tick(249); assert.equal(calls.length, 0);
  await tick(1); assert.equal(calls.length, 1); assert.equal(s.loading, true);
  assert.equal(calls[0].url, '/api/workspaces/ws%20%2F/issues?query=%E4%B8%AD%E6%96%87+%2F&limit=20');
  s.input('new'); assert.equal(calls[0].options.signal.aborted, true);
  await tick(250);
  const rows = [{ identifier: 'P /1', title: 'one' }, { identifier: 'P-2', title: 'two' }];
  calls[1].resolve({ ok: true, data: rows }); await tick(0);
  assert.deepEqual(s.rows, rows); assert.equal(s.active, 0); assert.equal(s.loading, false);
  calls[0].resolve({ ok: true, data: [{ identifier: 'OLD' }] }); await tick(0);
  assert.deepEqual(s.rows, rows);
  s.move(1); assert.equal(s.active, 1); s.move(1); assert.equal(s.active, 0);
  s.move(-1); assert.equal(s.active, 1);
  assert.equal(s.path(), '/w/ws%20%2F/issues/P-2'); s.move(1);
  assert.equal(s.path(), '/w/ws%20%2F/issues/P%20%2F1');
  s.input('old error'); await tick(250); s.input('current'); await tick(250);
  calls[2].resolve({ ok: false, error: { code: 'NETWORK_ERROR' } }); await tick(0);
  assert.equal(s.error, null);
  calls[3].resolve({ ok: false, error: { code: 'INVALID_ARGUMENT', message: 'too long' } }); await tick(0);
  assert.equal(s.error.message, 'too long');
  s.input('   '); await tick(500);
  assert.equal(calls.length, 4); assert.deepEqual(s.rows, []); assert.equal(s.error, null);
  assert.equal(s.path(), null); s.move(1); assert.equal(s.active, -1);
  s.input('reset'); await tick(250); calls[4].resolve({ ok: true, data: rows }); await tick(0);
  assert.equal(s.active, 0);
  s.dispose(); assert.equal(calls[4].options.signal.aborted, true);
});
