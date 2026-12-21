import test from 'node:test';
import assert from 'node:assert/strict';
import { createDetail } from '../assets/app/issue-detail.js';
const issue = version => ({ id:'1', title:'title'+version, description:'text', version, comments:[{id:'first'}], comments_next_cursor:'p2' });
const ok = data => ({ok:true,data});
function detail(request) { const d = createDetail({workspace:'a/b',ref:'WEB-1',request}); d.accept(issue(1)); return d; }

test('AC3 detail poll refreshes without losing pages/activity and silently handles activity failure', async () => {
  let fail = false;
  const d = detail(async path => path.endsWith('/activity')
    ? fail ? {ok:false,error:{code:'VERSION_CONFLICT'}} : {ok:true,data:[{id:'new'}],next_cursor:null}
    : ok(issue(2)));
  d.comments.accept({data:[{id:'extra'}],next_cursor:'p3'},true);
  d.activityLoaded = true; d.activity.accept({data:[{id:'old'}],next_cursor:'a2'});
  await d.poll(); assert.equal(d.issue.version, 2);
  assert.deepEqual(d.comments.rows.map(r => r.id), ['first','extra']); assert.equal(d.comments.cursor, 'p3');
  assert.equal(d.activityLoaded, true); assert.deepEqual(d.activity.rows, [{id:'new'}]);
  fail = true; d.error = {code:'USER_ERROR'};
  await d.poll(); assert.deepEqual(d.error,{code:'USER_ERROR'}); assert.equal(d.conflict,false);
  assert.deepEqual(d.activity.rows,[{id:'new'}]);
});

test('AC3 editing polls keep issue/draft/attempt, mark only newer versions, reload clears notice', async () => {
  for (const editing of ['text','settings']) {
    let version = 1;
    const d = detail(async () => ok(issue(version)));
    if (editing === 'text') { d.edit(); d.draft.title = 'draft'; } else d.attempt = {status:'done'};
    const before = structuredClone([d.issue,d.draft,d.attempt]);
    await d.poll(); assert.equal(d.remoteUpdated,false);
    version = 2; await d.poll(); assert.equal(d.remoteUpdated,true);
    assert.deepEqual([d.issue,d.draft,d.attempt],before);
    await d.reload(); assert.equal(d.remoteUpdated,false);
    assert.deepEqual([d.draft,d.attempt],before.slice(1));
  }
});

test('AC3 pending actions skip polls; actions started during a poll discard its result; failures are silent', async () => {
  for (const field of ['pending','pagePending']) {
    const d = detail(() => assert.fail('pending')); d[field] = true; await d.poll();
  }
  for (const action of ['patch','mutate','reload','more']) {
    let respond, calls = 0;
    const d = detail(async path => {
      calls++; if (calls === 1) return new Promise(resolve => { respond = resolve; });
      return path.includes('/comments') ? {ok:true,data:[],next_cursor:null} : ok(issue(3));
    });
    const poll = d.poll();
    if (action === 'patch') await d.patch({status:'done'});
    if (action === 'mutate') await d.mutate('/comment','POST',{});
    if (action === 'reload') await d.reload();
    if (action === 'more') await d.more('comments');
    const before = structuredClone(d.issue);
    respond(ok(issue(2))); await poll; assert.deepEqual(d.issue,before);
  }
  const d = detail(async () => { throw Error('offline'); });
  await d.poll(); assert.equal(d.issue.version,1); assert.equal(d.error,null);
});
