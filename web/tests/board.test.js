import test from 'node:test';
import assert from 'node:assert/strict';
import * as issues from '../assets/app/issues.js';

test('AC1 board uses six fixed columns and loaded page order', () => {
  assert.equal(typeof issues.boardColumns, 'function');
  const list = issues.createList();
  list.accept({ data: [
    { id: '1', status: 'todo' }, { id: '2', status: 'backlog' },
    { id: '3', status: 'todo' }, { id: 'unknown', status: 'future' },
    { id: 'paused', status: 'paused' }
  ], next_cursor: 'next' });
  let board = issues.boardColumns(list);
  assert.deepEqual(board.columns.map(c => [c.key, c.label]), Object.entries(issues.statuses));
  assert.deepEqual(board.columns.map(c => c.rows.map(i => i.id)), [['2'], ['1', '3'], [], ['paused'], [], []]);
  assert.equal(board.columns[3].label, '暫停');
  assert.equal(board.hasMore, true);
  list.accept({ data: [{ id: '3', status: 'todo' }, { id: '4', status: 'done' }], next_cursor: null }, true);
  board = issues.boardColumns(list);
  assert.equal(board.hasMore, false);
  assert.deepEqual(list.rows.map(i => i.id), ['1', '2', '3', 'unknown', 'paused', '4']);
});
