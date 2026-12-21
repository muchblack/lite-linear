import test from 'node:test';
import assert from 'node:assert/strict';
import { createRequestScope } from '../assets/app/request-scope.js';

test('AC5 scope aborts all requests, ignores late responses, and never fetches after disposal', async () => {
  const signals = [], finish = [];
  const scope = createRequestScope({request:(url,options) => {
    signals.push(options?.signal); return new Promise(resolve => finish.push(resolve));
  }});
  const a = scope.request('/a'), b = scope.request('/b');
  assert.ok(signals.every(s => s instanceof AbortSignal));
  scope.abort(); assert.ok(signals.every(s => s.aborted));
  finish[0]({ok:true,data:'stale'}); finish[1]({ok:false,error:{code:'NETWORK_ERROR'}});
  assert.deepEqual(await a,{ok:false,aborted:true}); assert.deepEqual(await b,{ok:false,aborted:true});
  assert.deepEqual(await scope.request('/c'),{ok:false,aborted:true}); assert.equal(signals.length,2);
});

test('AC5 caller abort remains independent, including already aborted callers and rejected fetch', async () => {
  const signals = [];
  const scope = createRequestScope({request:async (url,options) => {
    signals.push(options.signal);
    if (url === '/reject') throw Error('offline');
    await new Promise(resolve => setImmediate(resolve)); return {ok:true};
  }});
  const caller = new AbortController();
  const a = scope.request('/a',{signal:caller.signal}), b = scope.request('/b');
  caller.abort(); assert.equal(signals[0].aborted,true); assert.equal(signals[1].aborted,false);
  assert.deepEqual(await a,{ok:false,aborted:true}); assert.deepEqual(await b,{ok:true});
  assert.deepEqual(await scope.request('/never',{signal:caller.signal}),{ok:false,aborted:true});
  assert.equal(signals.length,2);
  await assert.rejects(scope.request('/reject'),/offline/);
  scope.abort();
});
