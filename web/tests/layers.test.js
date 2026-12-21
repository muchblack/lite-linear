import test from 'node:test';
import assert from 'node:assert/strict';
import * as layers from '../assets/app/layers.js';
import { createIssueForm } from '../assets/app/create-issue.js';

test('AC5 layer stack closes only the top layer and confirms dirty changes', () => {
  assert.equal(typeof layers.createLayers, 'function');
  const closed = []; let answer = false, confirms = 0;
  const stack = layers.createLayers({ confirm: message => {
    assert.equal(message, '放棄未儲存的變更？'); ++confirms; return answer;
  } });
  assert.equal(stack.escape(), false);
  const clean = { close: () => closed.push('clean') };
  const dirty = { dirty: () => true, close: () => closed.push('dirty') };
  stack.push(clean); stack.push(dirty);
  assert.equal(stack.escape(), false); assert.equal(stack.top(), dirty);
  assert.deepEqual(closed, []); assert.equal(confirms, 1);
  answer = true; assert.equal(stack.escape(), true);
  assert.equal(stack.top(), clean); assert.deepEqual(closed, ['dirty']);
  stack.escape(); assert.deepEqual(closed, ['dirty', 'clean']); assert.equal(confirms, 2);
  assert.equal(stack.escape(), false);
});

test('AC5 create and detail drafts are dirty only when different from defaults', () => {
  const form = createIssueForm({ uuid: () => 'id', request: () => {} });
  form.open('WEB'); assert.equal(form.dirty, false);
  form.fields.priority = '0'; assert.equal(form.dirty, false);
  for (const [key, value] of Object.entries({ project_key: 'OTHER', title: 'x', description: 'x', status: 'done', priority: '2', label_ids: ['1'] })) {
    const original = form.fields[key]; form.fields[key] = value; assert.equal(form.dirty, true);
    form.fields[key] = original; assert.equal(form.dirty, false);
  }
  assert.equal(typeof layers.textDraftDirty, 'function');
  const detail = { issue: { title: 'a', description: 'b' }, draft: null };
  assert.equal(layers.textDraftDirty(detail), false);
  detail.draft = { ...detail.issue }; assert.equal(layers.textDraftDirty(detail), false);
  for (const key of ['title', 'description']) {
    detail.draft[key] += 'x'; assert.equal(layers.textDraftDirty(detail), true);
    detail.draft[key] = detail.issue[key]; assert.equal(layers.textDraftDirty(detail), false);
  }
});
