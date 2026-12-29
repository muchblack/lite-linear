import test from 'node:test';
import assert from 'node:assert/strict';
import * as apiModule from '../assets/app/api.js';
import * as routes from '../assets/app/routes.js';
import { shortcut } from '../assets/app/shortcuts.js';
import { createStatusMenu } from '../assets/app/status-menu.js';

test('唯讀登入連結跟隨目前 SPA 路徑與查詢', () => {
  assert.equal(typeof apiModule.loginPath, 'function');
  const location={pathname:'/w/work/projects/ABC',search:'?view=board'};
  assert.equal(apiModule.loginPath(location), '/login?next=%2Fw%2Fwork%2Fprojects%2FABC%3Fview%3Dboard');
  location.pathname='/w/next'; location.search='';
  assert.equal(apiModule.loginPath(location), '/login?next=%2Fw%2Fnext');
});

test('唯讀未知 Workspace 或專案導向登入；登入與正常頁面不迴圈', () => {
  assert.equal(typeof routes.readOnlyRedirect, 'function');
  for (const readOnly of [false,true]) {
    assert.equal(routes.readOnlyRedirect(readOnly, routes.parseRoute('/login'), []), false);
    assert.equal(routes.readOnlyRedirect(readOnly, routes.parseRoute('/'), []), false);
    assert.equal(routes.readOnlyRedirect(readOnly, routes.parseRoute('/w/work'), [{key:'work'}]), false);
    assert.equal(routes.readOnlyRedirect(readOnly, routes.parseRoute('/w/work/projects/ABC'), [{key:'work'}]), false);
    assert.equal(routes.readOnlyRedirect(readOnly, routes.parseRoute('/w/work/projects/ABC'), [{key:'work'}], [{key:'ABC'}]), false);
    assert.equal(routes.readOnlyRedirect(readOnly, routes.parseRoute('/w/hidden'), [{key:'work'}]), readOnly);
    assert.equal(routes.readOnlyRedirect(readOnly, routes.parseRoute('/w/work/projects/HIDDEN'), [{key:'work'}], [{key:'ABC'}]), readOnly);
  }
});

test('唯讀停用 c 與 s，保留搜尋與 Escape', () => {
  for (const key of ['c','C','s','S']) assert.equal(shortcut({key}, true), null);
  for (const modifier of ['ctrlKey','metaKey']) assert.equal(shortcut({key:'k',[modifier]:true}, true),'search');
  assert.equal(shortcut({key:'Escape'}, true),'escape');
  assert.equal(shortcut({key:'c'},false),'create');
});

test('唯讀 status menu 不開啟、不拖動也不送出 PATCH', async () => {
  const row={id:'1',status:'todo'};
  let calls=0;
  const menu=createStatusMenu({readOnly:true,list:{},request:async()=>{calls++; return {ok:true,data:row};}});
  menu.open(row); assert.equal(menu.issue,null);
  await menu.move(row,'done'); assert.equal(menu.issue,null);
  menu.issue=row; await menu.choose('done'); assert.equal(menu.pending,false);
  assert.equal(calls,0);
});

test('API 初始判斷唯讀，完整模式失去 session 不套用訪客資料', async () => {
  for (const visitor of [false,true]) {
    const replies=[new Response(JSON.stringify({data:[],read_only:visitor}),{headers:visitor?{'X-Read-Only':'true'}:{}}),
      new Response(JSON.stringify({data:[{id:'visitor'}]}),{headers:{'X-Read-Only':'true'}})];
    const redirects=[];
    const api=apiModule.createAPI({fetch:async()=>replies.shift(),location:{pathname:'/w/work',search:'?view=board'},navigate:path=>redirects.push(path)});
    assert.equal((await api('/api/workspaces')).ok,true);
    const result=await api('/api/workspaces/work/issues');
    assert.equal(result.ok,visitor);
    assert.equal(redirects.length,visitor?0:1);
    if (!visitor) { assert.equal(result.data,undefined); assert.equal(result.error.status,401); assert.equal(redirects[0],'/login?next=%2Fw%2Fwork%3Fview%3Dboard'); }
  }
});

test('已取消的訪客標頭回應不能改變模式或導向新頁面', async () => {
  let count=0;
  const controller=new AbortController();
  const api=apiModule.createAPI({fetch:async()=>new Response(JSON.stringify({data:[],read_only:count++===0?false:true}),{headers:count===1?{}:{'X-Read-Only':'true'}}),
    location:{pathname:'/w/work',search:''},navigate:()=>assert.fail('過期回應不應導向')});
  await api('/api/workspaces'); controller.abort();
  assert.deepEqual(await api('/api/workspaces',{signal:controller.signal}),{ok:false,aborted:true});
});
