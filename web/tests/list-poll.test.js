import test from 'node:test';
import assert from 'node:assert/strict';
import { createList } from '../assets/app/issues.js';
import { createStatusMenu } from '../assets/app/status-menu.js';
const page = (ids, next_cursor = null) => ({ ok: true, data: ids.map(id => ({id, status:'todo', version:1})), next_cursor });

test('T1 reset releases a canceled user load so later polls can refresh', async () => {
  const list = createList();
  list.accept(page(['old'], 'more'));
  const canceled = list.beginLoad();
  assert.equal(list.pending, true);
  list.reset({status:'done'});
  assert.equal(list.pending, false);
  list.accept(page(['current']));
  let calls = 0;
  await list.poll({workspace:'x',request:async () => { calls++; return page(['fresh']); }});
  assert.equal(calls, 1);
  assert.deepEqual(list.rows.map(row => row.id), ['fresh']);
  const current = list.beginLoad();
  list.finishLoad(canceled);
  assert.equal(list.pending, true);
  list.finishLoad(current);
  assert.equal(list.pending, false);
});

test('T2 a failed first load recovers through page-one polling and reports only applied successes', async () => {
  const list = createList();
  list.reset({project_key:'WEB',status:'todo'});
  const generation = list.beginLoad();
  await list.poll({workspace:'a/b',request:() => assert.fail('initial load still pending')});
  list.finishLoad(generation);
  assert.equal(list.pages, 0);
  let calls = 0;
  const applied = await list.poll({workspace:'a/b',request:async path => {
    calls++;
    const url = new URL(path, 'https://localhost');
    assert.equal(url.pathname, '/api/workspaces/a%2Fb/issues');
    assert.equal(url.searchParams.get('project_key'), 'WEB');
    assert.equal(url.searchParams.get('status'), 'todo');
    assert.equal(url.searchParams.has('cursor'), false);
    return page(['recovered'], 'page2');
  }});
  assert.equal(calls, 1);
  assert.equal(applied, true);
  assert.deepEqual(list.rows.map(row => row.id), ['recovered']);
  assert.equal(list.pages, 1);
  assert.equal(list.cursor, 'page2');
  assert.equal(list.hasMore, true);

  list.reset({status:'done'});
  const before = {rows:list.rows,cursor:list.cursor,pages:list.pages};
  assert.notEqual(await list.poll({workspace:'x',request:async () => ({ok:false})}), true);
  assert.deepEqual({rows:list.rows,cursor:list.cursor,pages:list.pages}, before);
  let respond;
  const stale = list.poll({workspace:'x',request:() => new Promise(resolve => { respond = resolve; })});
  list.reset({status:'todo'});
  respond(page(['stale']));
  assert.notEqual(await stale, true);
  assert.deepEqual(list.rows, []);
  assert.equal(list.pages, 0);
});

test('AC2 list polls loaded pages atomically with current filters, dedup, early stop and silent errors', async () => {
  const list = createList(); list.reset({ project_key:'WEB', status:'todo', label:'a b' });
  list.accept(page(['removed'], 'old')); assert.equal(list.pages, 1);
  list.accept(page(['old2']), true); assert.equal(list.pages, 2);
  const calls = []; let next;
  const pending = list.poll({ workspace:'a/b', request: async url => {
    calls.push(new URL(url, 'https://localhost'));
    if (calls.length === 1) return page(['new','same'], 'p/+');
    return new Promise(resolve => { next = resolve; });
  }});
  await new Promise(resolve => setImmediate(resolve));
  assert.deepEqual(list.rows.map(r => r.id), ['removed','old2']);
  assert.equal(calls[0].pathname, '/api/workspaces/a%2Fb/issues');
  assert.equal(calls[0].searchParams.has('cursor'), false);
  for (const [k,v] of Object.entries(list.filters)) assert.equal(calls[0].searchParams.get(k), v);
  assert.equal(calls[1].searchParams.get('cursor'), 'p/+');
  next(page(['same','last'], 'next')); await pending;
  assert.deepEqual(list.rows.map(r => r.id), ['new','same','last']);
  assert.equal(list.cursor, 'next'); assert.equal(list.hasMore, true);
  let count = 0;
  await list.poll({workspace:'x',request:async () => { count++; return page(['only']); }});
  assert.equal(count, 1); assert.equal(list.pages, 1); assert.equal(list.hasMore, false);
  const before = structuredClone(list.rows);
  for (const request of [async () => ({ok:false}), async () => { throw Error('offline'); }]) {
    await list.poll({workspace:'x',request}); assert.deepEqual(list.rows, before);
  }
  list.beginLoad();
  await list.poll({workspace:'x',request:() => assert.fail('pending user load')});
  list.reset({}); assert.equal(list.pages, 0);
});

test('AC2 reset/load more/status actions invalidate polls without changing user generations', async () => {
  for (const action of ['reset','more','status']) {
    const list = createList(); list.accept(page(['1'], 'p2'));
    let respond;
    const pending = list.poll({workspace:'x',request:() => new Promise(resolve => { respond = resolve; })});
    if (action === 'reset') list.reset({status:'done'});
    if (action === 'more') list.accept(page(['2']), true);
    if (action === 'status') {
      const menu = createStatusMenu({workspace:'x',list,request:async () => ({ok:true,data:{id:'1',status:'done'}})});
      menu.open(list.rows[0]); await menu.choose('done');
    }
    const before = structuredClone(list.rows);
    respond(page(['stale'])); await pending; assert.deepEqual(list.rows, before);
  }
  const list = createList(); list.accept(page(['1'])); const generation = list.generation;
  let statusResult;
  const menu = createStatusMenu({workspace:'x',list,request:() => new Promise(resolve => { statusResult = resolve; })});
  menu.open(list.rows[0]); const status = menu.choose('done');
  await list.poll({workspace:'x',request:async () => page(['1'])});
  assert.equal(list.generation, generation);
  statusResult({ok:true,data:{id:'1',status:'done'}}); await status;
  assert.equal(list.rows[0].status, 'done');
  list.accept(page(['more']), true, generation); assert.equal(list.rows.at(-1).id, 'more');
});
