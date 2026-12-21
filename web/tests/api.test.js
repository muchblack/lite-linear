import test from 'node:test';
import assert from 'node:assert/strict';

test('AC5 an aborted response cannot redirect a new Workspace to login', async () => {
  const controller = new AbortController();
  const api = createAPI({location:{pathname:'/w/b',search:''},navigate:() => assert.fail('stale redirect'),
    fetch:async () => ({status:401,ok:false,headers:new Headers(),json:async () => {
      controller.abort(); return {error:{code:'UNAUTHENTICATED'}};
    }})});
  assert.deepEqual(await api('/api/workspaces/a/issues',{signal:controller.signal}),{ok:false,aborted:true});
});
import {createAPI, safeNext, loginError} from '../assets/app/api.js';

test('AC4 API credentials, parsed errors, redirect and network failure', async () => {
 let redirect, call;
 const api = createAPI({fetch: async (...args) => {call=args; return new Response(JSON.stringify({error:{code:'UNAUTHENTICATED',message:'expired',details:{field:'x'}}}),{status:401});}, location:{pathname:'/w/company/projects/WEB',search:'?q=test'}, navigate:p=>redirect=p});
 const result = await api('/api/workspaces');
 assert.equal(call[1].credentials,'same-origin');
 assert.equal(redirect,'/login?next=%2Fw%2Fcompany%2Fprojects%2FWEB%3Fq%3Dtest');
 assert.deepEqual(result.error,{status:401,code:'UNAUTHENTICATED',message:'expired',details:{field:'x'},retryAfter:null});
 const offline = createAPI({fetch:async()=>{throw new Error('offline');}});
 assert.equal((await offline('/api/workspaces')).error.code,'NETWORK_ERROR');
 let redirected=false;
 await createAPI({fetch:async()=>new Response('{}',{status:401}),navigate:()=>redirected=true})('/auth/login');
 assert.equal(redirected,false);
 for (const p of ['//evil','/\\evil','https://evil','/\n/evil','/\t/evil']) assert.equal(safeNext(p),'/');
 assert.equal(safeNext('/w/company/projects/WEB'),'/w/company/projects/WEB');
});

test('AC5 login errors', () => {
 assert.match(loginError({status:401}), /密碼錯誤/);
 assert.match(loginError({status:429,retryAfter:'120'}), /120/);
 assert.match(loginError({status:500}), /登入失敗/);
});

test('T2 non-JSON HTTP errors retain status and 401 redirects', async () => {
 for (const status of [502,401]) {
  let redirect;
  const api=createAPI({fetch:async()=>new Response('<html>proxy error</html>',{status,headers:{'Content-Type':'text/html','Retry-After':'30'}}),location:{pathname:'/w/company',search:'?q=x'},navigate:p=>redirect=p});
  const result=await api('/api/workspaces');
  assert.equal(result.ok,false);
  assert.equal(result.error.status,status);
  assert.notEqual(result.error.code,'NETWORK_ERROR');
  assert.equal(result.error.retryAfter,'30');
  assert.equal(redirect,status===401?'/login?next=%2Fw%2Fcompany%3Fq%3Dx':undefined);
 }
});
