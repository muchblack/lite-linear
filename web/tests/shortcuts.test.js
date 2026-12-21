import test from 'node:test';
import assert from 'node:assert/strict';
import * as shortcuts from '../assets/app/shortcuts.js';

test('AC4 shortcuts respect editable targets, modifiers and IME', () => {
  assert.equal(typeof shortcuts.shortcut, 'function');
  const resolve = (key, extra = {}) => shortcuts.shortcut({ key, target: { tagName: 'BODY' }, ...extra });
  for (const key of ['c', 'C']) assert.equal(resolve(key), 'create');
  for (const key of ['s', 'S']) assert.equal(resolve(key, { shiftKey: true }), 'status');
  for (const target of [
    ...['INPUT', 'TEXTAREA', 'SELECT'].map(tagName => ({ tagName })),
    { isContentEditable: true }, { closest: () => ({}) }
  ]) {
    for (const key of ['c', 's']) assert.equal(resolve(key, { target }), null);
    for (const modifier of ['metaKey', 'ctrlKey']) assert.equal(resolve('k', { target, [modifier]: true }), 'search');
    assert.equal(resolve('Escape', { target }), 'escape');
  }
  for (const extra of [{ isComposing: true }, { keyCode: 229 }]) {
    for (const key of ['c', 's', 'Escape']) assert.equal(resolve(key, extra), null);
    assert.equal(resolve('k', { ctrlKey: true, ...extra }), null);
  }
  for (const [key, modifier] of [['c', 'ctrlKey'], ['s', 'metaKey'], ['c', 'altKey']])
    assert.equal(resolve(key, { [modifier]: true }), null);
});
