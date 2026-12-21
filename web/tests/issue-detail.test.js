import test from 'node:test';
import assert from 'node:assert/strict';
import { createDetail } from '../assets/app/issue-detail.js';
import * as detailModule from '../assets/app/issue-detail.js';

test('token：數字與清空經既有 patch 送出，400 保留待送設定', async () => {
  let sent;
  const d = createDetail({ workspace: 'work', ref: 'WEB-1', request: async (path, options) => {
    sent = JSON.parse(options.body);
    return { ok: false, error: { status: 400, code: 'INVALID_ARGUMENT' } };
  } });
  d.accept(issue());
  for (const key of ['tokens_claude', 'tokens_codex', 'tokens_agy']) {
    for (const [input, want] of [['0', 0], ['9007199254740991', Number.MAX_SAFE_INTEGER], ['', null]]) {
      d.attempt[key] = detailModule.issueTimeValue(key, detailModule.issueInputValue({ value: input, validity: { badInput: false } }));
      assert.equal(d.attempt[key], want);
      await d.patch({ [key]: d.attempt[key] });
      assert.deepEqual(sent, { version: 1, [key]: want });
      assert.equal(d.error.code, 'INVALID_ARGUMENT');
      assert.equal(d.attempt[key], want);
    }
    assert.equal(detailModule.issueInputValue({ value: '', validity: { badInput: true } }), undefined);
  }
});

test('工時：無法解析的輸入不改動待送設定，真正清空仍送 null', () => {
  assert.equal(typeof detailModule.issueInputValue, 'function');
  const attempt = { estimate_hours: 2 };
  let renders = 0;
  const input = target => {
    const value = detailModule.issueInputValue(target);
    if (value === undefined) return;
    attempt.estimate_hours = detailModule.issueTimeValue('estimate_hours', value);
    renders++;
  };
  input({ value: '', validity: { badInput: true } });
  assert.deepEqual(attempt, { estimate_hours: 2 });
  assert.equal(renders, 0);
  input({ value: '', validity: { badInput: false } });
  assert.deepEqual(attempt, { estimate_hours: null });
  input({ value: '1.5', validity: { badInput: false } });
  assert.deepEqual(attempt, { estimate_hours: 1.5 });
  assert.equal(renders, 2);
  assert.equal(detailModule.issueInputValue({ value: '2026-12-07' }), '2026-12-07');
});

test('工時：詳情轉換數值與日期，清空送 null，400 保留待送設定', async () => {
  assert.equal(typeof detailModule.issueTimeValue, 'function');
  const convert=detailModule.issueTimeValue;
  assert.equal(convert('estimate_hours','1.5'),1.5);
  assert.equal(convert('actual_hours','0'),0);
  assert.equal(convert('started_on','2026-12-01'),'2026-12-01');
  for(const key of ['estimate_hours','actual_hours','started_on','completed_on']) assert.equal(convert(key,''),null);
  let sent;
  const d=createDetail({workspace:'work',ref:'WEB-1',request:async (path,options)=>{
    sent=JSON.parse(options.body); return {ok:false,error:{status:400,code:'INVALID_ARGUMENT'}};
  }});
  d.accept(issue());
  d.attempt={estimate_hours:convert('estimate_hours',''),completed_on:convert('completed_on','2026-12-01')};
  await d.patch(d.attempt);
  assert.deepEqual(sent,{version:1,estimate_hours:null,completed_on:'2026-12-01'});
  assert.equal(d.error.code,'INVALID_ARGUMENT');
  assert.deepEqual(d.attempt,{estimate_hours:null,completed_on:'2026-12-01'});
  assert.equal(d.sequence,1);
});

const issue = (version = 1) => ({id:'1', project_key:'WEB', title:'old', description:'old text', version,
  status:'todo', priority:0, parent_id:null, archived_at:null, labels:[], comments:[], comments_next_cursor:null});
const ok = data => ({ok:true, data});

test('自動日期：狀態更新只送 version 與 status，採用伺服器回傳日期', async () => {
  let sent;
  const d = createDetail({workspace:'x',ref:'1',request:async (path,options) => {
    sent = JSON.parse(options.body);
    return ok({...issue(2),status:'in_progress',started_on:'2030-06-15',completed_on:null});
  }});
  d.accept({...issue(),started_on:null,completed_on:null});
  await d.patch({status:'in_progress'});
  assert.deepEqual(sent,{version:1,status:'in_progress'});
  assert.equal(d.issue.started_on,'2030-06-15');
  assert.equal(d.issue.completed_on,null);
});

test('AC2 edits render only responses, preserve drafts on conflict and reload with the new version', async () => {
  const calls = [];
  let respond;
  const d = createDetail({workspace:'company', ref:'WEB-1', request: async (path, options) => {
    calls.push([path, options]);
    return new Promise(resolve => { respond = resolve; });
  }});
  d.accept(issue());
  d.edit();
  d.draft.title = 'draft';
  let pending = d.saveText();
  assert.equal(d.pending, true);
  assert.equal(d.issue.title, 'old');
  assert.deepEqual(JSON.parse(calls[0][1].body), {version:1, title:'draft'});
  respond({ok:false, error:{status:409, code:'VERSION_CONFLICT', details:{current_version:99}}});
  await pending;
  assert.equal(d.pending,false);
  assert.equal(d.conflict,true);
  assert.equal(d.draft.title,'draft');
  assert.equal(d.issue.version,1);
  assert.equal(calls.length,1);
  pending = d.reload();
  assert.equal(calls[1][0],'/api/workspaces/company/issues/WEB-1');
  assert.equal(calls[1][1]?.method,undefined);
  respond(ok(issue(4)));
  await pending;
  assert.equal(d.draft.title,'draft');
  assert.equal(d.issue.version,4);
  pending = d.saveText();
  assert.deepEqual(JSON.parse(calls[2][1].body),{version:4,title:'draft'});
  respond(ok({...issue(5),title:'server title'}));
  await pending;
  assert.equal(d.issue.title,'server title');
  assert.equal(d.issue.version,5);
  assert.equal(d.draft,null);
});

test('AC2 errors keep attempted fields and text; network rejection resets pending', async () => {
  for (const error of [{status:400,code:'INVALID_ARGUMENT'}, {status:404,code:'NOT_FOUND'},
    {status:409,code:'CYCLE_DETECTED'}, {code:'NETWORK_ERROR'}]) {
    const d = createDetail({workspace:'a/b',ref:'1',request:async () => {
      if (error.code === 'NETWORK_ERROR') throw Error('offline');
      return {ok:false,error};
    }});
    d.accept(issue()); d.edit(); d.draft.description = 'keep me';
    d.attempt = {status:'done'};
    await d.patch({status:'done'});
    assert.equal(d.pending,false);
    assert.equal(d.error.code,error.code);
    assert.equal(d.conflict,false);
    assert.deepEqual(d.attempt,{status:'done'});
    assert.equal(d.draft.description,'keep me');
    assert.equal(d.issue.status,'todo');
  }
});

test('AC3 payloads clear description and parent, replace labels, archive, and omit unchanged text', async () => {
  const calls=[];
  const d = createDetail({workspace:'x',ref:'1',request:async (path, options) => {
    calls.push(JSON.parse(options.body)); return ok(issue(2));
  }});
  d.accept(issue()); d.edit(); await d.saveText(); assert.equal(calls.length,0);
  d.draft.description=''; await d.saveText();
  assert.deepEqual(calls.pop(),{version:1,description:''});
  for (const fields of [{parent_id:null},{parent_id:'2'}, {label_ids:['3','4']}, {archived:true},{archived:false}]) {
    await d.patch(fields);
    assert.deepEqual(calls.pop(),{version:2,...fields});
  }
});

test('AC4 pickers scope queries and relation mutations swap blocked-by direction and refresh detail', async () => {
  const calls=[];
  const d = createDetail({workspace:'a/b',ref:'WEB-1',request:async (path,options) => {
    calls.push([path,options]);
    if (path.includes('?')) return ok([{id:'1'}, {id:'2'}]);
    return ok(issue(7));
  }});
  d.accept(issue()); d.edit(); d.draft.title='keep';
  assert.deepEqual(await d.pick('parent','  '),{ok:true,data:[{id:'2'}]});
  let url=new URL(calls.pop()[0],'https://localhost');
  assert.equal(url.pathname,'/api/workspaces/a%2Fb/issues');
  assert.equal(url.searchParams.get('project_key'),'WEB');
  assert.equal(url.searchParams.has('query'),false);
  await d.pick('parent','hello world');
  url=new URL(calls.pop()[0],'https://localhost');
  assert.equal(url.searchParams.get('query'),'hello world');
  assert.equal(url.searchParams.get('project_key'),'WEB');
  await d.pick('relation','cross project');
  url=new URL(calls.pop()[0],'https://localhost');
  assert.equal(url.searchParams.has('project_key'),false);
  for (const [kind,body] of [
    ['blocks',{issue_id:'1',related_issue_id:'2',type:'blocks'}],
    ['blocked_by',{issue_id:'2',related_issue_id:'1',type:'blocks'}],
    ['relates',{issue_id:'1',related_issue_id:'2',type:'relates'}]
  ]) {
    for (const remove of [false,true]) {
      calls.length=0;
      await d.relation(kind,'2',remove);
      assert.equal(calls[0][0],'/api/workspaces/a%2Fb/relations');
      assert.equal(calls[0][1].method,remove ? 'DELETE' : 'POST');
      assert.deepEqual(JSON.parse(calls[0][1].body),body);
      assert.equal(calls[1][0],'/api/workspaces/a%2Fb/issues/WEB-1');
      assert.equal(d.draft.title,'keep');
    }
  }
});

test('AC7 opens without activity, appends and deduplicates pages, and refreshes after comments', async () => {
  const calls=[];
  const d=createDetail({workspace:'x',ref:'1',request:async (path, options) => {
    calls.push([path,options]);
    if (options?.method === 'POST') return ok({id:'9'});
    if (path.includes('/comments')) return {ok:true,data:[{id:'2'},{id:'3'}],next_cursor:null};
    if (path.includes('/activity')) return {ok:true,data:[{id:'4'}],next_cursor:calls.filter(c => c[0].includes('/activity')).length === 1 ? 'a/b+=' : null};
    return ok({...issue(8),comments:[{id:'1'},{id:'2'}],comments_next_cursor:'opaque/+='});
  }});
  await d.reload();
  assert.equal(calls.length,1);
  assert.equal(d.activityLoaded,false);
  assert.equal(d.comments.cursor,'opaque/+=');
  await d.more('comments');
  assert.match(calls[1][0],/comments\?cursor=opaque%2F%2B%3D/);
  assert.deepEqual(d.comments.rows.map(i => i.id),['1','2','3']);
  assert.equal(d.comments.hasMore,false);
  await d.more('activity');
  assert.equal(d.activityLoaded,true);
  assert.equal(d.activity.hasMore,true);
  await d.more('activity');
  assert.match(calls[3][0],/activity\?cursor=a%2Fb%2B%3D/);
  assert.deepEqual(d.activity.rows.map(i => i.id),['4']);
  assert.equal(d.activity.hasMore,false);
  d.edit(); d.draft.title='keep';
  await d.comment('hello');
  assert.deepEqual(JSON.parse(calls[4][1].body),{body:'hello'});
  assert.equal(calls[4][1].method,'POST');
  assert.equal(calls[5][0],'/api/workspaces/x/issues/1');
  assert.equal(d.draft.title,'keep');
});

test('AC7 refreshed detail rejects an older in-flight comments page', async () => {
  let respond;
  const d=createDetail({workspace:'x',ref:'1',request:() => new Promise(resolve=>{respond=resolve;})});
  d.accept({...issue(),comments:[{id:'1'}],comments_next_cursor:'old'});
  const pending=d.more('comments');
  d.accept({...issue(2),comments:[{id:'new'}]});
  respond({ok:true,data:[{id:'stale'}],next_cursor:'stale'});
  await pending;
  assert.deepEqual(d.comments.rows,[{id:'new'}]);
  assert.equal(d.comments.hasMore,false);
});

test('T1 text and archive saves preserve settings drafts; settings saves clear only saved keys', async () => {
  const calls = [];
  let result = ok(issue(2));
  const d = createDetail({workspace:'x',ref:'1',request:async (path,options) => {
    calls.push(JSON.parse(options.body));
    return result;
  }});
  d.accept(issue());
  d.attempt = {status:'done'};
  d.edit(); d.draft.title = 'new title';
  await d.saveText();
  assert.deepEqual(d.attempt,{status:'done'});
  await d.patch({archived:true});
  assert.deepEqual(d.attempt,{status:'done'});
  await d.patch({archived:false});
  assert.deepEqual(d.attempt,{status:'done'});
  d.attempt.priority = 2;
  await d.patch({status:d.attempt.status});
  assert.deepEqual(d.attempt,{priority:2});
  await d.patch(d.attempt);
  assert.deepEqual(d.attempt,{});

  for (const code of ['VERSION_CONFLICT','INVALID_ARGUMENT','CYCLE_DETECTED','NETWORK_ERROR']) {
    result = {ok:false,error:{code}};
    d.attempt = {status:'done',priority:2};
    d.edit(); d.draft.description = 'keep draft';
    const before = calls.length;
    await d.saveText();
    assert.deepEqual(d.attempt,{status:'done',priority:2});
    assert.equal(d.draft.description,'keep draft');
    await d.patch({archived:true});
    assert.deepEqual(d.attempt,{status:'done',priority:2});
    await d.patch(d.attempt);
    assert.deepEqual(d.attempt,{status:'done',priority:2});
    assert.equal(calls.length,before+3);
  }
});

test('T2 mutations preserve loaded comment pages and the furthest cursor, discarding stale pages', async () => {
  let stale;
  const d = createDetail({workspace:'x',ref:'1',request:async (path,options) => {
    if (path.includes('/comments')) return new Promise(resolve => { stale = resolve; });
    return ok({...issue(2),comments:[{id:'1',body:'fresh first page'}],comments_next_cursor:'page2'});
  }});
  d.accept({...issue(),comments:[{id:'1'}],comments_next_cursor:'page2'});
  d.comments.accept({data:[{id:'2'}],next_cursor:'page3'},true);
  const pending = d.more('comments');
  await d.patch({priority:2});
  assert.deepEqual(d.comments.rows,[{id:'1',body:'fresh first page'},{id:'2'}]);
  assert.equal(d.comments.cursor,'page3');
  stale({ok:true,data:[{id:'stale'}],next_cursor:'old'});
  await pending;
  assert.deepEqual(d.comments.rows.map(c => c.id),['1','2']);
  assert.equal(d.comments.cursor,'page3');
  await d.relation('blocks','2');
  assert.deepEqual(d.comments.rows.map(c => c.id),['1','2']);
  assert.equal(d.comments.cursor,'page3');
  d.comments.accept({data:[{id:'3'}],next_cursor:null},true);
  await d.patch({priority:3});
  assert.deepEqual(d.comments.rows.map(c => c.id),['1','2','3']);
  assert.equal(d.comments.hasMore,false);
});

test('T2 posting a comment beyond page one immediately shows the returned comment once', async () => {
  const created = {id:'52',body:'new comment'};
  const firstPage = Array.from({length:50},(_,n) => ({id:String(n+1)}));
  let refreshOK = true;
  const d = createDetail({workspace:'x',ref:'1',request:async (path,options) => {
    if (options?.method === 'POST') return ok(created);
    return refreshOK
      ? ok({...issue(2),comments:firstPage,comments_next_cursor:'page2'})
      : {ok:false,error:{code:'NETWORK_ERROR'}};
  }});
  d.accept({...issue(),comments:firstPage,comments_next_cursor:'page2'});
  await d.comment('new comment');
  assert.deepEqual(d.comments.rows.at(-1),created);
  assert.equal(d.comments.cursor,'page2');
  d.comments.accept({data:[{id:'51'},created],next_cursor:null},true);
  await d.patch({priority:2});
  assert.equal(d.comments.rows.filter(c => c.id === '52').length,1);
  assert.equal(d.comments.hasMore,false);
  refreshOK = false;
  await d.comment('new comment');
  assert.equal(d.error.code,'NETWORK_ERROR');
  assert.deepEqual(d.comments.rows.find(c => c.id === '52'),created);
});

test('T2 mutations refresh an open activity panel without collapsing it or accepting stale pages', async () => {
  const calls = [];
  let stale, activityError = false;
  const d = createDetail({workspace:'x',ref:'1',request:async (path,options) => {
    calls.push(path);
    if (path.includes('/activity?cursor=')) return new Promise(resolve => { stale = resolve; });
    if (path.endsWith('/activity?')) return {ok:true,data:[{id:'old'}],next_cursor:'page2'};
    if (path.endsWith('/activity')) return activityError
      ? {ok:false,error:{code:'NETWORK_ERROR'}}
      : {ok:true,data:[{id:'fresh',field:'priority'}],next_cursor:'fresh-page2'};
    if (options?.method === 'POST' && path.endsWith('/comments')) return ok({id:'9'});
    return ok(issue(2));
  }});
  d.accept(issue());
  await d.more('activity');
  const pending = d.more('activity');
  await d.patch({priority:2});
  assert.equal(d.activityLoaded,true);
  assert.deepEqual(d.activity.rows,[{id:'fresh',field:'priority'}]);
  assert.equal(d.activity.cursor,'fresh-page2');
  stale({ok:true,data:[{id:'stale'}],next_cursor:'stale'});
  await pending;
  assert.deepEqual(d.activity.rows,[{id:'fresh',field:'priority'}]);
  await d.relation('relates','2');
  await d.comment('x');
  assert.equal(d.activityLoaded,true);
  assert.equal(calls.filter(path => path.endsWith('/activity')).length,3);
  activityError = true;
  await d.patch({priority:3});
  assert.equal(d.activityLoaded,true);
  assert.deepEqual(d.activity.rows,[{id:'fresh',field:'priority'}]);
  assert.equal(d.error.code,'NETWORK_ERROR');
  assert.equal(d.pending,false);
});
