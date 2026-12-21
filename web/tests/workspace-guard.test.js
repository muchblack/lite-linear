import test from 'node:test';
import assert from 'node:assert/strict';
import { guardWorkspace } from '../assets/app/workspace-guard.js';

test('AC4 switch guard checks each draft source once and treats current selector as no-op', () => {
  const clean = {issue:{title:'old',description:''},draft:null,attempt:{}};
  for (const source of [
    {createDirty:true},
    {detail:{...clean,draft:{title:'new',description:''}}},
    {detail:{...clean,attempt:{status:'done'}}},
    {comment:'  new comment  '}
  ]) {
    for (const answer of [false,true]) {
      let calls = 0;
      const confirm = message => { calls++; assert.equal(message,'放棄未儲存的變更？'); return answer; };
      assert.equal(guardWorkspace({current:'a',target:'b',...source,confirm}),answer);
      assert.equal(calls,1);
      calls = 0;
      assert.equal(guardWorkspace({current:'a',target:'a',...source,confirm}),false);
      assert.equal(calls,0);
    }
  }
  const confirm = () => assert.fail('clean switch must not confirm');
  assert.equal(guardWorkspace({current:'a',target:'b',detail:clean,comment:'  ',confirm}),true);
  assert.equal(guardWorkspace({current:'a',detail:{...clean,draft:{...clean.issue}},confirm}),true);
});
