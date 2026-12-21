import test from 'node:test';
import assert from 'node:assert/strict';
import * as documents from '../assets/app/documents.js';
import { createRequestScope } from '../assets/app/request-scope.js';
import { errorText } from '../assets/app/errors.js';
import { readFileSync } from 'node:fs';

test('Document polling AC1 preserves filters, two pages and clears list errors', async () => {
  const calls=[], replies=[];
  const list=documents.createDocumentList({workspace:'a/b',project:'P/Q',request:async path=>{
    calls.push(path); return replies.shift();
  }});
  replies.push({ok:true,data:[{id:'1'}],next_cursor:'next ?'});
  await list.setIncludeArchived(true);
  replies.push({ok:true,data:[{id:'2'}],next_cursor:null}); await list.load(true);
  list.error={code:'NETWORK_ERROR'};
  replies.push({ok:true,data:[{id:'3'}],next_cursor:'fresh ?'}, {ok:true,data:[{id:'4'}],next_cursor:null});
  assert.equal(await list.poll(),true);
  assert.deepEqual(list.rows,[{id:'3'},{id:'4'}]);
  assert.equal(list.pages,2); assert.equal(list.error,null);
  for (const path of calls.slice(2)) {
    const url=new URL(path,'https://local');
    assert.equal(url.pathname,'/api/workspaces/a%2Fb/documents');
    assert.equal(url.searchParams.get('project_key'),'P/Q');
    assert.equal(url.searchParams.get('include_archived'),'true');
  }
  assert.equal(new URL(calls[2],'https://local').searchParams.get('cursor'),null);
  assert.equal(new URL(calls[3],'https://local').searchParams.get('cursor'),'fresh ?');
});

test('Document polling AC2 discards stale lists and silently ignores failures', async () => {
  for (const action of ['load', 'toggle', 'reset']) {
    const finish=[];
    const list=documents.createDocumentList({workspace:'w',project:'P',request:()=>new Promise(resolve=>finish.push(resolve))});
    list.accept({data:[{id:'original'}],next_cursor:null});
    const poll=list.poll();
    const loading=action==='load' ? list.load() : action==='toggle' ? list.setIncludeArchived(true) : list.reset({});
    const before=structuredClone(list.rows);
    finish[0]({ok:true,data:[{id:'stale'}],next_cursor:null}); await poll;
    assert.deepEqual(list.rows,before,action);
    if (action!=='reset') { finish[1]({ok:true,data:[{id:'user'}],next_cursor:null}); await loading; }
  }
  for (const reply of [{ok:false,error:{code:'DATABASE_BUSY'}},{ok:false,aborted:true},'throw']) {
    const list=documents.createDocumentList({workspace:'w',project:'P',request:async()=>{
      if (reply==='throw') throw Error('offline');
      return reply;
    }});
    list.accept({data:[{id:'original'}],next_cursor:null});
    assert.equal(await list.poll(),undefined);
    assert.deepEqual(list.rows,[{id:'original'}]); assert.equal(list.error,null);
  }
});

test('Document polling AC3 refreshes newer details and leaves same versions and failures untouched', async () => {
  const calls=[], replies=[];
  const d=documents.createDocumentDetail({workspace:'a/b',id:'1/2',request:async path=>{
    calls.push(path);
    const reply=replies.shift(); if (reply==='throw') throw Error('offline'); return reply;
  }});
  d.doc={version:1,title:'old',body:'old',archived_at:null,updated_at:'before'};
  d.error={code:'USER_ERROR'}; d.conflict=true;
  const fresh={version:2,title:'new',body:'new',archived_at:'now',updated_at:'now'};
  replies.push({ok:true,data:fresh}); assert.equal(await d.poll(),true);
  assert.equal(calls[0],'/api/workspaces/a%2Fb/documents/1%2F2');
  assert.equal(d.doc,fresh);
  for (const reply of [{ok:true,data:{...fresh,title:'same version'}},{ok:false,error:{code:'NOT_FOUND'}},{ok:false,aborted:true},'throw']) {
    replies.push(reply); assert.equal(await d.poll(),undefined);
    assert.equal(d.doc,fresh); assert.deepEqual(d.error,{code:'USER_ERROR'}); assert.equal(d.conflict,true);
  }
});

test('Document polling AC4 only flags new versions while preserving title and body drafts', async () => {
  let version=1;
  const d=documents.createDocumentDetail({workspace:'w',id:'1',request:async()=>({ok:true,data:{version,title:'remote',body:'remote'}})});
  d.doc={version:1,title:'original',body:'original'};
  d.edit(); d.setDraft('title','my title'); d.setDraft('body','my body');
  const before=structuredClone([d.doc,d.draft]);
  await d.poll(); assert.equal(d.remoteUpdated,false);
  version=2; assert.equal(await d.poll(),undefined);
  assert.equal(d.remoteUpdated,true); assert.deepEqual([d.doc,d.draft],before);
});

test('Document polling AC5 reload preserves drafts, saves the new version and clears notices', async () => {
  const calls=[], replies=[];
  const d=documents.createDocumentDetail({workspace:'w',id:'1',request:async (...args)=>{calls.push(args); return replies.shift();}});
  d.doc={version:1,title:'original',body:'original'};
  d.edit(); d.setDraft('title','my title'); d.setDraft('body','my body');
  const draft=structuredClone(d.draft);
  replies.push({ok:true,data:{version:2,title:'remote',body:'remote'}}); await d.poll();
  replies.push({ok:false,error:{code:'DATABASE_BUSY'}}); await d.reload();
  assert.equal(d.remoteUpdated,true);
  replies.push({ok:true,data:{version:2,title:'remote',body:'remote'}}); await d.reload();
  assert.equal(d.remoteUpdated,false); assert.equal(d.doc.version,2); assert.deepEqual(d.draft,draft);
  d.remoteUpdated=true;
  replies.push({ok:false,error:{code:'VERSION_CONFLICT'}}); await d.save();
  assert.equal(d.remoteUpdated,true); assert.deepEqual(d.draft,draft);
  replies.push({ok:true,data:{version:3,...draft}}); await d.save();
  assert.deepEqual(JSON.parse(calls.at(-1)[1].body),{version:2,...draft});
  assert.equal(d.remoteUpdated,false); assert.equal(d.draft,null);
  d.edit(); d.remoteUpdated=true; d.cancel();
  assert.equal(d.remoteUpdated,false); assert.equal(d.draft,null);
});

test('Document polling AC6 skips unloaded and pending details and discards responses after every action', async () => {
  const unloaded=documents.createDocumentDetail({workspace:'w',id:'1',request:()=>assert.fail('unloaded request')});
  await unloaded.poll();
  unloaded.doc={version:1}; unloaded.pending=true; await unloaded.poll();
  for (const action of ['edit','title','body','cancel','save','archive','reload','unmount']) {
    let finish, calls=0;
    const d=documents.createDocumentDetail({workspace:'w',id:'1',request:async()=>{
      if (++calls===1) return new Promise(resolve=>{finish=resolve;});
      return {ok:true,data:{version:3,title:'action',body:'action'}};
    }});
    d.doc={version:1,title:'original',body:'original'};
    if (action!=='edit') d.edit();
    const poll=d.poll();
    if (action==='edit') d.edit();
    if (action==='title' || action==='body') d.setDraft(action,'typed');
    if (action==='cancel') d.cancel();
    if (action==='save') await d.save();
    if (action==='archive') await d.setArchived(true);
    if (action==='reload') await d.reload();
    if (action==='unmount') d.sequence++;
    const before=structuredClone([d.doc,d.draft,d.remoteUpdated]);
    finish({ok:true,data:{version:2,title:'stale',body:'stale'}}); await poll;
    assert.deepEqual([d.doc,d.draft,d.remoteUpdated],before,action);
  }
  let finish;
  const scope=createRequestScope({request:()=>new Promise(resolve=>{finish=resolve;})});
  const d=documents.createDocumentDetail({workspace:'old',id:'1',request:scope.request});
  d.doc={version:1}; d.edit();
  const poll=d.poll(); scope.abort();
  finish({ok:true,data:{version:2}}); await poll;
  assert.equal(d.doc.version,1); assert.equal(d.remoteUpdated,false);
});

test('Document polling AC7 refreshes loaded history only on applied versions and preserves selection', async () => {
  let version=2;
  const calls=[];
  const request=async path=>{
    calls.push(path);
    return path.endsWith('/revisions')
      ? {ok:true,data:[{version:version-1}],next_cursor:null}
      : {ok:true,data:{version,title:'remote',body:'remote'}};
  };
  const d=documents.createDocumentDetail({workspace:'w',id:'1',request});
  const history=documents.createDocumentHistory({workspace:'w',id:'1',request});
  d.doc={version:1,title:'original',body:'original'};
  await d.poll(history); assert.equal(calls.length,1); assert.equal(history.loaded,false);
  await history.open();
  history.list.accept({data:[{version:0,id:'0'}],next_cursor:'older'},true);
  const selected={version:1,title:'opened',body:'opened'}; history.selected=selected;
  version=3; assert.equal(await d.poll(history),true);
  assert.deepEqual(history.list.rows.map(row=>row.version),[2]);
  assert.equal(history.list.pages,1); assert.equal(history.selected,selected);
  assert.equal(calls.at(-1),'/api/workspaces/w/documents/1/revisions');
  const count=calls.length;
  await d.poll(history); assert.equal(calls.length,count+1);
  d.edit(); version=4;
  await d.poll(history); assert.equal(calls.length,count+2); assert.equal(d.remoteUpdated,true);
  let finish;
  const h=documents.createDocumentHistory({workspace:'w',id:'1',request:()=>new Promise(resolve=>{finish=resolve;})});
  const refresh=h.open(); h.list.reset({});
  finish({ok:true,data:[{version:99}],next_cursor:null}); await refresh;
  assert.deepEqual(h.list.rows,[]);
});

test('Document history reset clears rows and selection and invalidates pending responses', async () => {
  const finish=[];
  const history=documents.createDocumentHistory({workspace:'w',id:'1',request:()=>new Promise(resolve=>finish.push(resolve))});
  const loading=history.open(), selecting=history.show(1);
  history.list.rows=[{id:'1',version:1}]; history.selected={version:1};
  history.selectedError={code:'NETWORK_ERROR'};
  history.reset();
  assert.deepEqual(history.list.rows,[]); assert.equal(history.pending,false);
  assert.equal(history.selected,null); assert.equal(history.selectedPending,false);
  assert.equal(history.selectedError,null);
  finish[0]({ok:true,data:[{version:2}],next_cursor:null});
  finish[1]({ok:true,data:{version:2}});
  await Promise.all([loading,selecting]);
  assert.deepEqual(history.list.rows,[]); assert.equal(history.selected,null);
});

test('Document history loads encoded pages, opens read-only versions and preserves drafts', async () => {
  assert.equal(typeof documents.createDocumentHistory, 'function');
  const calls=[], replies=[];
  const request=async path=>{ calls.push(path); return replies.shift(); };
  const history=documents.createDocumentHistory({workspace:'a/b',id:'1/2',request});
  const detail=documents.createDocumentDetail({workspace:'a/b',id:'1/2',request});
  detail.doc={title:'current',body:'now',version:4}; detail.edit(); detail.setDraft('body','draft');
  const before=JSON.stringify({doc:detail.doc,draft:detail.draft});
  assert.equal(history.loaded,false);
  replies.push({ok:true,data:[{version:3},{version:2}],next_cursor:'next ?'});
  await history.open();
  assert.equal(calls[0],'/api/workspaces/a%2Fb/documents/1%2F2/revisions');
  assert.equal(history.loaded,true);
  assert.deepEqual(history.list.rows.map(r=>r.version),[3,2]);
  replies.push({ok:true,data:[{version:1}],next_cursor:null});
  await history.more();
  assert.equal(new URL(calls[1],'https://local').searchParams.get('cursor'),'next ?');
  assert.deepEqual(history.list.rows.map(r=>r.version),[3,2,1]);
  const revision={version:2,title:'old',body:'# old'};
  replies.push({ok:true,data:revision}); await history.show(2);
  assert.equal(calls[2],'/api/workspaces/a%2Fb/documents/1%2F2/revisions/2');
  assert.equal(history.selected,revision);
  replies.push({ok:true,data:[{version:4}],next_cursor:null}); await history.refresh();
  assert.equal(calls[3],calls[0]);
  assert.equal(history.selected,revision);
  assert.deepEqual(history.list.rows.map(r=>r.version),[4]);
  history.close(); assert.equal(history.selected,null);
  assert.equal(JSON.stringify({doc:detail.doc,draft:detail.draft}),before);
});

test('Document history ignores stale and aborted lists and selections and reports errors', async () => {
  assert.equal(typeof documents.createDocumentHistory,'function');
  const finish=[];
  const h=documents.createDocumentHistory({workspace:'w',id:'1',request:()=>new Promise(resolve=>finish.push(resolve))});
  const old=h.open(), fresh=h.refresh();
  finish[0]({ok:true,data:[{version:1}],next_cursor:null}); await old;
  assert.deepEqual(h.list.rows,[]); assert.equal(h.pending,true);
  finish[1]({ok:true,data:[{version:2}],next_cursor:null}); await fresh;
  let a=h.show(1), b=h.show(2);
  finish[3]({ok:true,data:{version:2}}); await b;
  finish[2]({ok:true,data:{version:1}}); await a;
  assert.equal(h.selected.version,2); assert.equal(h.selectedPending,false);
  a=h.show(1); h.close(); finish[4]({ok:true,data:{version:1}}); await a;
  assert.equal(h.selected,null);
  a=h.show(1); finish[5]({ok:false,aborted:true}); await a;
  assert.equal(h.selected,null); assert.equal(h.selectedError,null);
  a=h.open(); finish[6]({ok:false,aborted:true}); await a;
  assert.equal(h.error,null); assert.equal(h.loaded,true);
  a=h.open(); b=h.open();
  finish[7]({ok:false,error:{code:'NOT_FOUND'}}); await a;
  assert.equal(h.error,null); assert.equal(h.pending,true);
  finish[8]({ok:false,error:{code:'DATABASE_BUSY'}}); await b;
  assert.equal(h.error.code,'DATABASE_BUSY'); assert.equal(h.pending,false);
  a=h.show(1); finish[9]({ok:false,error:{code:'NOT_FOUND'}}); await a;
  assert.equal(h.selectedError.code,'NOT_FOUND');
});

test('Document history UI wires lazy pages, read-only Markdown and refresh on writes', () => {
  const source=readFileSync(new URL('../assets/app/main.js',import.meta.url),'utf8');
  const reading=source.slice(source.indexOf('function DocumentReading('),source.indexOf('function DocumentForm('));
  assert.match(reading,/createDocumentHistory\(\{ workspace, id, request \}\)/);
  assert.match(reading,/<section class="panel" aria-label="歷程">/);
  for (const text of ['顯示歷程','載入更多歷程','尚無歷程','第 ','關閉','每筆為被取代前的版本內容；時間與操作者為取代它的那次修改。']) assert.ok(reading.includes(text),text);
  assert.match(reading,/history.open\(\)/);
  assert.match(reading,/history.more\(\)/);
  assert.match(reading,/history.show\(row.version\)/);
  assert.match(reading,/history.close\(\)/);
  assert.match(reading,/<time dateTime=\$\{row.created_at\}>\$\{issueTime\(row.created_at\)\}/);
  assert.match(reading,/<\$\{Markdown\} source=\$\{history.selected.body\}/);
  assert.match(reading,/result\?\.ok && history.loaded/);
  assert.match(reading,/history.refresh\(\)/);
  assert.match(reading,/save\(\).*true/);
  assert.match(reading,/setArchived\(.*true/);
  assert.doesNotMatch(reading,/innerHTML|dangerouslySetInnerHTML/);
});

test('Document setDraft changes each field and advances sequence', () => {
  const d=documents.createDocumentDetail({workspace:'w',id:'1',request:async()=>({ok:true})});
  d.doc={title:'old',body:'body',version:1};
  d.edit();
  const sequence=d.sequence;
  d.setDraft('title','new');
  assert.equal(d.draft.title,'new');
  assert.equal(d.draft.body,'body');
  assert.equal(d.sequence,sequence+1);
  d.setDraft('body','new body');
  assert.deepEqual(d.draft,{title:'new',body:'new body'});
  assert.equal(d.sequence,sequence+2);
  assert.equal(d.doc.title,'old');
});

test('Document load forwards its abort signal and preserves content on abort', async () => {
  let forwarded;
  const scope=createRequestScope({request:async(path,options)=>{
    assert.equal(path,'/api/workspaces/w/documents/1');
    await new Promise(resolve=>options.signal.addEventListener('abort',resolve,{once:true}));
    return {ok:true,data:{title:'late',body:'late',version:2}};
  }});
  const d=documents.createDocumentDetail({workspace:'w',id:'1',request:(path,options)=>{
    forwarded=options.signal;
    return scope.request(path,options);
  }});
  d.doc={title:'old',body:'body',version:1};
  d.edit(); d.setDraft('title','draft');
  d.error={code:'VERSION_CONFLICT'}; d.conflict=true;
  const before={doc:d.doc,draft:d.draft,error:d.error,conflict:d.conflict};
  const controller=new AbortController();
  const pending=d.load({signal:controller.signal});
  assert.equal(d.pending,true);
  assert.equal(forwarded,controller.signal);
  controller.abort();
  const result=await pending;
  assert.deepEqual(result,{ok:false,aborted:true});
  assert.equal(d.pending,false);
  for (const key of Object.keys(before)) assert.equal(d[key],before[key]);
  scope.abort();
});

test('Document editor preserves conflicts and drafts, reloads, saves and archives with a version', async () => {
  const calls = [], replies = [];
  const d = documents.createDocumentDetail({workspace:'a/b', id:'1/2', request:async (...args) => {
    calls.push(args); return replies.shift();
  }});
  const original = {title:'old', body:'body', version:1};
  replies.push({ok:true,data:original});
  await d.load();
  assert.equal(calls[0][0], '/api/workspaces/a%2Fb/documents/1%2F2');
  let sequence = d.sequence;
  d.edit(); assert.equal(d.sequence, ++sequence);
  assert.equal(d.dirty, false);
  d.draft.title = 'draft'; assert.equal(d.dirty, true);
  replies.push({ok:false,error:{code:'VERSION_CONFLICT'}});
  await d.save(); assert.equal(d.sequence, ++sequence);
  assert.equal(d.conflict,true); assert.equal(d.draft.title,'draft');
  assert.deepEqual(JSON.parse(calls.at(-1)[1].body), {version:1,title:'draft',body:'body'});
  assert.equal(calls.at(-1)[1].method,'PATCH');
  replies.push({ok:true,data:{...original,version:2}});
  await d.reload(); assert.equal(d.sequence, ++sequence);
  assert.equal(d.doc.version,2); assert.equal(d.draft.title,'draft'); assert.equal(d.conflict,false);
  d.error = {code:'DATABASE_BUSY'};
  const before = {doc:d.doc, draft:d.draft, error:d.error, conflict:d.conflict};
  replies.push({ok:false,aborted:true}); await d.save(); sequence++;
  for (const key of Object.keys(before)) assert.equal(d[key],before[key]);
  replies.push({ok:false,error:{code:'INVALID_ARGUMENT'}}); await d.save(); sequence++;
  assert.equal(d.error.code,'INVALID_ARGUMENT'); assert.equal(d.draft.title,'draft');
  replies.push({ok:true,data:{...original,title:'draft',version:3}});
  await d.save(); assert.equal(d.sequence, ++sequence);
  assert.equal(d.draft,null); assert.equal(d.doc.version,3);
  replies.push({ok:true,data:{...d.doc,version:4,archived_at:'now'}});
  await d.setArchived(true); assert.equal(d.sequence, ++sequence);
  assert.deepEqual(JSON.parse(calls.at(-1)[1].body),{version:3,archived:true});
  d.edit(); sequence++; d.cancel(); assert.equal(d.sequence, ++sequence); assert.equal(d.draft,null);
});

test('Document archived toggle resets the list and ignores the previous response', async () => {
  const calls=[], finish=[];
  const list=documents.createDocumentList({workspace:'w',project:'P',request:path=>{
    calls.push(path); return new Promise(resolve=>finish.push(resolve));
  }});
  const old=list.load();
  const current=list.setIncludeArchived(true);
  assert.equal(new URL(calls[1],'https://local').searchParams.get('include_archived'),'true');
  finish[0]({ok:true,data:[{id:'old'}],next_cursor:null}); await old;
  assert.deepEqual(list.rows,[]); assert.equal(list.pending,true);
  finish[1]({ok:true,data:[{id:'archived',archived_at:'now'}],next_cursor:null}); await current;
  assert.equal(list.rows[0].id,'archived');
});

test('Document editing UI wires layers, conflict recovery, archive and archived list toggle', () => {
  const source=readFileSync(new URL('../assets/app/main.js',import.meta.url),'utf8');
  const reading=source.slice(source.indexOf('function DocumentReading('),source.indexOf('function DocumentForm('));
  assert.match(reading,/createDocumentDetail/);
  assert.match(reading,/d.setDraft\('title', e.target.value\)/);
  assert.match(reading,/d.setDraft\('body', e.target.value\)/);
  assert.doesNotMatch(reading,/d.sequence\+\+|d.draft\.(title|body)\s*=/);
  assert.match(reading,/const controller = new AbortController\(\)/);
  assert.match(reading,/d.load\(\{ signal: controller.signal \}\)/);
  assert.match(reading,/controller.abort\(\)/);
  assert.match(reading,/layers.push\(layer\)/);
  assert.match(reading,/dirty: \(\) => d.dirty/);
  assert.match(reading,/blocked: \(\) => d.pending/);
  assert.match(reading,/close:.*d.cancel\(\)/);
  assert.match(reading,/role="alert".*版本衝突，草稿已保留。/);
  assert.match(reading,/d.reload\(\)/);
  assert.match(reading,/重新載入/);
  assert.match(reading,/d.save\(\)/);
  assert.match(reading,/d.setArchived\(/);
  assert.match(reading,/取消封存/);
  assert.match(reading,/已封存/);
  const list=source.slice(source.indexOf('function DocumentList('),source.indexOf('function IssueList('));
  assert.match(list,/顯示已封存/);
  assert.match(list,/list.setIncludeArchived\(/);
  assert.match(list,/doc.archived_at.*class="tag">已封存/);
  assert.match(source,/<\$\{DocumentReading\}[^\n]*layers=\$\{layers\}/);
});

test('Documents AC9 list appends server order and ignores stale or aborted responses', async () => {
  assert.equal(typeof documents.createDocumentList, 'function');
  const requests = [], finish = [];
  const list = documents.createDocumentList({ workspace:'a/b', project:'P/Q', request:path => {
    requests.push(path); return new Promise(resolve => finish.push(resolve));
  }});
  let loading = list.load();
  assert.equal(list.pending, true);
  assert.equal(new URL(requests[0], 'https://local').pathname, '/api/workspaces/a%2Fb/documents');
  assert.equal(new URL(requests[0], 'https://local').searchParams.get('project_key'), 'P/Q');
  finish.shift()({ok:true,data:[{id:'9'},{id:'8'}],next_cursor:'next ?'});
  await loading;
  assert.deepEqual(list.rows.map(d=>d.id), ['9','8']);
  assert.equal(list.pending,false);
  assert.equal(list.hasMore,true);
  loading = list.load(true);
  assert.equal(new URL(requests[1], 'https://local').searchParams.get('cursor'), 'next ?');
  finish.shift()({ok:true,data:[{id:'7'}],next_cursor:null});
  await loading;
  assert.deepEqual(list.rows.map(d=>d.id), ['9','8','7']);
  assert.equal(list.hasMore,false);
  const stale = list.load();
  list.reset({project_key:'P/Q'});
  loading = list.load();
  finish.shift()({ok:true,data:[{id:'old'}],next_cursor:null});
  await stale;
  assert.equal(list.pending,true);
  assert.deepEqual(list.rows,[]);
  finish.shift()({ok:false,aborted:true});
  await loading;
  assert.deepEqual(list.rows,[]);
  assert.equal(list.error,null);
  loading=list.load();
  finish.shift()({ok:false,error:{code:'DATABASE_BUSY'}});
  await loading;
  assert.equal(errorText(list.error),'資料庫忙碌，請重試');
});

test('Documents AC9 form keeps one request ID through retry, dirty state and API errors', async () => {
  assert.equal(typeof documents.createDocumentForm, 'function');
  let ids=0;
  const payloads=[];
  const form=documents.createDocumentForm({uuid:()=>String(++ids),request:async payload=>{
    payloads.push(payload);
    return payloads.length===1 ? {ok:false,error:{code:'INVALID_ARGUMENT'}} : {ok:true,data:{id:'1'}};
  }});
  form.open('WEB');
  assert.equal(form.dirty,false);
  form.fields.title='標題';
  assert.equal(form.dirty,true);
  form.fields.title=''; form.fields.body='內文';
  assert.equal(form.dirty,true);
  form.fields.title='標題';
  await form.submit();
  assert.equal(form.isOpen,true);
  assert.equal(errorText(form.error),'輸入格式不正確，請檢查欄位');
  await form.submit();
  assert.equal(form.isOpen,false);
  assert.equal(ids,1);
  assert.deepEqual(payloads,[{project_key:'WEB',title:'標題',body:'內文',request_id:'1'},{project_key:'WEB',title:'標題',body:'內文',request_id:'1'}]);
  form.open('APP');
  assert.equal(ids,2);
  assert.equal(form.dirty,false);
  assert.equal(form.error,null);
});

test('Documents AC9/10 workspace disposal aborts list, reading and form and suppresses late results', async () => {
  assert.equal(typeof documents.createDocumentList,'function');
  const finish=[], signals=[];
  const scope=createRequestScope({request:(path,options)=>{
    signals.push(options.signal); return new Promise(resolve=>finish.push(resolve));
  }});
  const list=documents.createDocumentList({workspace:'old',project:'WEB',request:scope.request});
  const form=documents.createDocumentForm({uuid:()=> 'id',request:payload=>scope.request('/api/workspaces/old/documents',{method:'POST',body:JSON.stringify(payload)})});
  form.open('WEB'); form.fields.title='draft';
  const pending=[list.load(),scope.request('/api/workspaces/old/documents/1'),form.submit()];
  scope.abort();
  assert.ok(signals.every(signal=>signal.aborted));
  finish.forEach(resolve=>resolve({ok:true,data:[{id:'old'}],next_cursor:null}));
  const results=await Promise.all(pending);
  assert.deepEqual(list.rows,[]);
  assert.equal(list.error,null);
  assert.equal(form.error,null);
  assert.equal(form.isOpen,true);
  assert.deepEqual(results[1],{ok:false,aborted:true});
});

test('Documents M1 reading and list format update times while preserving ISO dateTime', () => {
  const source=readFileSync(new URL('../assets/app/main.js',import.meta.url),'utf8');
  const views=source.slice(source.indexOf('function DocumentReading('),source.indexOf('function IssueList('));
  assert.equal((views.match(/dateTime=\$\{doc.updated_at\}>\$\{issueTime\(doc.updated_at\)\}/g)||[]).length,2,
    'reading and list must both format timestamps with issueTime and retain ISO dateTime');
});

test('Documents AC10 views use scoped requests, shared Markdown and Dialog, and wire deep routes', () => {
  const source=readFileSync(new URL('../assets/app/main.js',import.meta.url),'utf8');
  assert.match(source,/function DocumentReading\(/);
  const reading=source.slice(source.indexOf('function DocumentReading('),source.indexOf('function DocumentForm('));
  assert.match(reading,/useContext\(RequestContext\)/);
  assert.match(reading,/<\$\{Markdown\} source=\$\{doc.body\}/);
  assert.match(reading,/找不到文件/);
  const views=source.slice(source.indexOf('function DocumentReading('),source.indexOf('function IssueList('));
  assert.doesNotMatch(views,/\bapi\(/);
  assert.match(views,/<\$\{Dialog\}/);
  assert.match(views,/dirty=\$\{\(\) => form.dirty\}/);
  assert.equal((source.match(/dangerouslySetInnerHTML|\.innerHTML\b/g)||[]).length,1);
  assert.match(source,/tab=\$\{route.tab\} document=\$\{route.document\}/);
  assert.ok(source.indexOf(': documentID ?') < source.indexOf(': projects === null'));
  assert.match(source,/文件<\/a>/);
});
