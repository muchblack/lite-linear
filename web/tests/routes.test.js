import test from 'node:test';
import assert from 'node:assert/strict';
import * as routes from '../assets/app/routes.js';
const {parseRoute,workspacePath,chooseWorkspace} = routes;
test('Documents AC8 routes preserve existing shapes and encoded keys', async () => {
 assert.deepEqual(parseRoute('/w/company/projects/WEB/documents'), {type:'workspace',workspace:'company',project:'WEB',tab:'documents'});
 assert.deepEqual(parseRoute('/w/company/documents/123'), {type:'workspace',workspace:'company',project:'',document:'123'});
 const { documentsPath, documentPath } = await import('../assets/app/documents.js');
 assert.deepEqual(parseRoute(documentsPath('a/b ?', 'P/Q')), {type:'workspace',workspace:'a/b ?',project:'P/Q',tab:'documents'});
 assert.deepEqual(parseRoute(documentPath('a/b ?', '123 ?')), {type:'workspace',workspace:'a/b ?',project:'',document:'123 ?'});
 for (const path of ['/w/%ZZ/documents/1','/w/ws/documents/%ZZ','/w/ws/projects/%ZZ/documents','/w/ws/documents/','/w/ws/documents/1/extra']) assert.equal(parseRoute(path).type,'not-found');
});
test('AC1 issue routes accept identifiers and IDs and round-trip encoded paths', () => {
 for (const ref of ['WEB-1', '123', 'a/b ?']) {
   const path = '/w/company/issues/' + encodeURIComponent(ref);
   assert.deepEqual(parseRoute(path), {type:'issue',workspace:'company',ref});
 }
 assert.equal(routes.issuePath('a/b', 'WEB-1 ?'), '/w/a%2Fb/issues/WEB-1%20%3F');
 assert.deepEqual(parseRoute(routes.issuePath('a/b','WEB-1 ?')), {type:'issue',workspace:'a/b',ref:'WEB-1 ?'});
 for (const path of ['/w/company/issues/%ZZ','/w/%ZZ/issues/1','/w/x/issues/1/extra','/w/x/issues/']) {
   assert.equal(parseRoute(path).type,'not-found');
 }
});
test('AC6 routing and workspace fallback', () => {
 assert.deepEqual(parseRoute('/'),{type:'home'});
 assert.deepEqual(parseRoute('/login'),{type:'login'});
 assert.deepEqual(parseRoute('/w/company'),{type:'workspace',workspace:'company',project:''});
 assert.deepEqual(parseRoute('/w/company/projects/WEB'),{type:'workspace',workspace:'company',project:'WEB'});
 assert.equal(workspacePath('company','WEB'),'/w/company/projects/WEB');
 assert.equal(workspacePath('company'),'/w/company');
 for (const p of ['/bad','/w/x/extra','/w/x/projects','/w/%ZZ','/w/x/projects/a/b']) assert.equal(parseRoute(p).type,'not-found');
 const list=[{key:'first'},{key:'last'}];
 assert.equal(chooseWorkspace(list,'last').key,'last');
 assert.equal(chooseWorkspace(list,'missing').key,'first');
 assert.equal(chooseWorkspace([],'last'),null);
});
