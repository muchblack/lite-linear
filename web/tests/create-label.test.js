import test from 'node:test';
import assert from 'node:assert/strict';
import { createLabelForm } from '../assets/app/create-label.js';

test('AC5 label form omits empty color, returns server label and retains rejected inputs', async () => {
  const calls=[];
  let result={ok:true,data:{id:'3',name:'new',color:'#123456'}};
  const form=createLabelForm({request:async body => { calls.push(body); return result; }});
  form.name='new'; form.color='';
  assert.deepEqual(await form.submit(),result);
  assert.deepEqual(calls.pop(),{name:'new'});
  form.name='red'; form.color='#ff0000';
  await form.submit();
  assert.deepEqual(calls.pop(),{name:'red',color:'#ff0000'});
  for (const code of ['KEY_EXISTS','INVALID_ARGUMENT']) {
    result={ok:false,error:{code}};
    form.name='keep'; form.color='bad';
    await form.submit();
    assert.equal(form.error.code,code);
    assert.equal(form.name,'keep'); assert.equal(form.color,'bad');
    assert.equal(form.pending,false);
  }
});
