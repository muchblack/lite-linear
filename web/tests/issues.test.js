import test from 'node:test';
import assert from 'node:assert/strict';
import {createList,issueQuery,statuses,priorities} from '../assets/app/issues.js';
import * as issues from '../assets/app/issues.js';

test('activity values translate known statuses and preserve JSON for other values', () => {
 assert.equal(typeof issues.activityValue,'function');
 for (const [value,label] of Object.entries(statuses)) assert.equal(issues.activityValue('status',value),label);
 for (const value of ['future','toString','__proto__',null,undefined,3,{status:'paused'},['paused']]) {
  assert.equal(issues.activityValue('status',value),JSON.stringify(value));
 }
 for (const value of ['paused',null,undefined,3,{status:'paused'}]) {
  assert.equal(issues.activityValue('title',value),JSON.stringify(value));
 }
});
test('AC7 paging, filters and labels', () => {
 const list=createList();
 list.accept({data:[{id:'1'},{id:'2'}],next_cursor:'page2'});
 assert.equal(list.hasMore,true);
 list.accept({data:[{id:'2'},{id:'3'}],next_cursor:null},true);
 assert.deepEqual(list.rows.map(x=>x.id),['1','2','3']);
 assert.equal(list.hasMore,false);
 const filters={project_key:'WEB',status:'todo',priority:'0',label:'待處理',include_archived:true};
 const query=new URLSearchParams(issueQuery(filters,'page2'));
 assert.deepEqual(Object.fromEntries(query),{project_key:'WEB',status:'todo',priority:'0',label:'待處理',include_archived:'true',cursor:'page2'});
 assert.equal(issueQuery({priority:'',include_archived:false}), '');
 assert.equal(new URLSearchParams(issueQuery(filters)).has('cursor'),false);
 list.reset({...filters,status:'done'});
 assert.deepEqual(list.rows,[]);
 assert.equal(list.cursor,null);
 assert.equal(list.hasMore,false);
 assert.equal(list.filters.status,'done');
 assert.deepEqual(Object.values(priorities),['未指定','緊急','高','中','低']);
 assert.deepEqual(Object.keys(statuses),['backlog','todo','in_progress','paused','done','canceled']);
 assert.equal(statuses.paused,'暫停');
});

test('T1 stale pages cannot replace or append to a reset list', () => {
 const list=createList();
 const oldGeneration=list.reset({status:'todo',project_key:'WEB'});
 list.accept({data:[{id:'old-first'}],next_cursor:'old-more'},false,oldGeneration);
 const newGeneration=list.reset({status:'done',project_key:'APP'});
 list.accept({data:[{id:'new-first'}],next_cursor:'new-more'},false,newGeneration);
 const expected=structuredClone({rows:list.rows,cursor:list.cursor,hasMore:list.hasMore});
 for (const append of [true,false]) {
  list.accept({data:[{id:'stale'}],next_cursor:null},append,oldGeneration);
  assert.deepEqual({rows:list.rows,cursor:list.cursor,hasMore:list.hasMore},expected);
 }
 list.accept({data:[{id:'new-last'}],next_cursor:null},true,newGeneration);
 assert.deepEqual(list.rows.map(row=>row.id),['new-first','new-last']);
 assert.equal(list.hasMore,false);
});
