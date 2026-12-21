import test from 'node:test';
import assert from 'node:assert/strict';
import { createPoller } from '../assets/app/poller.js';

test('AC1 polling waits 5s after settle, pauses hidden, resumes once, stops and survives rejection', async () => {
  let timer, listener, calls = 0, running = 0, max = 0, settle;
  const visibility = { hidden: false,
    addEventListener(type, fn) { assert.equal(type, 'visibilitychange'); listener = fn; },
    removeEventListener(type, fn) { assert.equal(fn, listener); listener = null; }
  };
  const poller = createPoller({ visibility,
    setTimeout(fn, ms) { assert.equal(ms, 5000); timer = fn; return fn; },
    clearTimeout() { timer = null; },
    tick: async () => { calls++; max = Math.max(max, ++running);
      await new Promise((resolve, reject) => { settle = fail => { running--; fail ? reject(Error('offline')) : resolve(); }; }); }
  });
  assert.equal(calls, 0);
  assert.equal(typeof timer, 'function');
  const fire = timer; timer = null; const pending = fire();
  assert.equal(calls, 1); assert.equal(timer, null);
  visibility.hidden = true; listener(); assert.equal(timer, null);
  visibility.hidden = false; listener(); listener(); assert.equal(calls, 1);
  settle(true); await pending;
  assert.equal(typeof timer, 'function');
  visibility.hidden = true; listener(); assert.equal(timer, null);
  visibility.hidden = false; listener(); assert.equal(calls, 2);
  settle(); await new Promise(resolve => setImmediate(resolve));
  assert.equal(typeof timer, 'function'); assert.equal(max, 1);
  poller.stop(); assert.equal(timer, null); assert.equal(listener, null);
  await fire(); assert.equal(calls, 2);
});
