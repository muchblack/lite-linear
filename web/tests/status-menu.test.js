import test from 'node:test';
import assert from 'node:assert/strict';
import * as status from '../assets/app/status-menu.js';
import { createList } from '../assets/app/issues.js';

test('move supports paused and removes rows moved out of the paused filter', async () => {
  const list = createList();
  const row = { id: '1', status: 'in_progress', version: 3 };
  list.accept({ data: [row], next_cursor: null });
  const calls = [];
  const menu = status.createStatusMenu({ workspace: 'a', list, request: async (path, options) => {
    calls.push({ path, ...options });
    const body = JSON.parse(options.body);
    return { ok: true, data: { ...row, status: body.status, version: body.version + 1 } };
  } });
  await menu.move(row, 'paused');
  assert.equal(calls[0].path, '/api/workspaces/a/issues/1');
  assert.equal(calls[0].method, 'PATCH');
  assert.deepEqual(JSON.parse(calls[0].body), { version: 3, status: 'paused' });
  const paused = { ...row, status: 'paused', version: 4 };
  assert.deepEqual(list.rows, [paused]);
  list.filters = { status: 'paused' };
  await menu.move(list.rows[0], 'todo');
  assert.equal(calls[1].method, 'PATCH');
  assert.deepEqual(JSON.parse(calls[1].body), { version: 4, status: 'todo' });
  assert.deepEqual(list.rows, []);
});

test('AC2 status PATCH waits, replaces in position, filters, and never retries conflicts', async () => {
  assert.equal(typeof status.createStatusMenu, 'function');
  const list = createList();
  const row = { id: 'id /1', status: 'todo', version: 3 };
  list.accept({ data: [{ id: 'before' }, row, { id: 'after' }], next_cursor: null });
  const calls = []; let resolve;
  const menu = status.createStatusMenu({ workspace: 'ws /', list,
    request: (...args) => { calls.push(args); return new Promise(r => { resolve = r; }); } });
  menu.open(row);
  await menu.choose('todo');
  assert.equal(calls.length, 0);
  assert.equal(menu.issue, null);
  menu.open(row);
  const pending = menu.choose('done');
  assert.equal(menu.pending, true);
  assert.equal(list.rows[1], row);
  await menu.choose('canceled');
  assert.equal(calls.length, 1);
  assert.equal(calls[0][0], '/api/workspaces/ws%20%2F/issues/id%20%2F1');
  assert.equal(calls[0][1].method, 'PATCH');
  assert.deepEqual(JSON.parse(calls[0][1].body), { version: 3, status: 'done' });
  const changed = { ...row, status: 'done', version: 4 };
  resolve({ ok: true, data: changed }); await pending;
  assert.equal(menu.pending, false);
  assert.deepEqual(list.rows, [{ id: 'before' }, changed, { id: 'after' }]);
  for (const code of ['VERSION_CONFLICT', 'DATABASE_BUSY']) {
    menu.open(changed);
    const attempt = menu.choose('backlog');
    const count = calls.length;
    resolve({ ok: false, error: { code } }); await attempt;
    assert.equal(menu.conflict, code === 'VERSION_CONFLICT');
    assert.equal(menu.error.code, code);
    assert.equal(list.rows[1], changed);
    assert.equal(calls.length, count);
  }
  list.filters = { status: 'done' };
  menu.open(changed);
  const remove = menu.choose('todo');
  resolve({ ok: true, data: { ...changed, status: 'todo' } }); await remove;
  assert.deepEqual(list.rows.map(i => i.id), ['before', 'after']);
});

test('status responses cannot resurrect reset rows; closing does not cancel a submitted change', async () => {
  assert.equal(typeof status.createStatusMenu, 'function');
  const list = createList(); const row = { id: '1', status: 'todo', version: 1 };
  list.accept({ data: [row], next_cursor: null });
  let resolve;
  const menu = status.createStatusMenu({ workspace: 'a', list, request: () => new Promise(r => { resolve = r; }) });
  menu.open(row); const done = menu.choose('done'); menu.close();
  resolve({ ok: true, data: { ...row, status: 'done' } }); await done;
  assert.equal(list.rows[0].status, 'done');
  menu.open(list.rows[0]); const old = menu.choose('todo'); list.reset({});
  resolve({ ok: true, data: row }); await old;
  assert.deepEqual(list.rows, []);
});

test('move: drag-drop PATCHes silently, keeps the dialog hidden unless it fails', async () => {
  const list = createList(); const row = { id: '1', status: 'todo', version: 1 };
  list.accept({ data: [row], next_cursor: null });
  let resolve; const calls = [];
  const menu = status.createStatusMenu({ workspace: 'a', list,
    request: (...args) => { calls.push(args); return new Promise(r => { resolve = r; }); } });
  await menu.move(row, 'todo');
  assert.equal(calls.length, 0);
  assert.equal(menu.issue, null);
  const ok = menu.move(row, 'done');
  assert.equal(menu.dragging, true);
  assert.deepEqual(JSON.parse(calls[0][1].body), { version: 1, status: 'done' });
  resolve({ ok: true, data: { ...row, status: 'done', version: 2 } }); await ok;
  assert.equal(menu.dragging, false);
  assert.equal(menu.issue, null);
  assert.equal(list.rows[0].status, 'done');
  const bad = menu.move(list.rows[0], 'backlog');
  resolve({ ok: false, error: { code: 'VERSION_CONFLICT' } }); await bad;
  assert.equal(menu.dragging, false);
  assert.equal(menu.conflict, true);
  assert.equal(menu.issue, list.rows[0]);
});
