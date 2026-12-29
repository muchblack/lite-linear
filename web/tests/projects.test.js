import test from 'node:test';
import assert from 'node:assert/strict';
import * as projectHelpers from '../assets/app/projects.js';
const { projectLabel, projectBody, projectNameZhBody, projectNameZhChanged, replaceProject } = projectHelpers;

test('public checkbox changes only public and restores clean state', () => {
  for (const isPublic of [false, true]) {
    const current = { key: 'WEB', name: 'Web', name_zh: null, public: isPublic };
    const fields = { key: 'WEB', name: 'Web', nameZh: '', public: !isPublic };
    assert.deepEqual(projectHelpers.projectEditBody(fields, current), { public: !isPublic });
    assert.equal(projectHelpers.projectEditChanged(fields, current), true);
    fields.public = isPublic;
    assert.deepEqual(projectHelpers.projectEditBody(fields, current), {});
    assert.equal(projectHelpers.projectEditChanged(fields, current), false);
    fields.name = 'New';
    fields.public = !isPublic;
    assert.deepEqual(projectHelpers.projectEditBody(fields, current), { name: 'New', public: !isPublic });
  }
});

test('project edit body and dirty state use only changed trimmed values', () => {
  assert.equal(typeof projectHelpers.projectEditBody, 'function');
  assert.equal(typeof projectHelpers.projectEditChanged, 'function');
  const current = { key: 'WEB', name: 'Web', name_zh: '中文' };
  for (const [fields, body] of [
    [{ name: ' Web ', nameZh: ' 中文 ' }, {}],
    [{ name: ' New ', nameZh: '中文' }, { name: 'New' }],
    [{ name: 'Web', nameZh: ' 新 ' }, { name_zh: '新' }],
    [{ name: ' New ', nameZh: '　 ' }, { name: 'New', name_zh: null }],
    [{ name: ' ', nameZh: '中文' }, { name: '' }],
    [{ key: ' web ', name: 'Web', nameZh: '中文' }, {}],
    [{ key: ' new ', name: 'Web', nameZh: '中文' }, { key: 'NEW' }],
    [{ key: ' ', name: 'Web', nameZh: '中文' }, { key: '' }],
    [{ key: ' new ', name: ' New ', nameZh: '' }, { key: 'NEW', name: 'New', name_zh: null }],
  ]) {
    const input = { key: 'WEB', ...fields };
    assert.deepEqual(projectHelpers.projectEditBody(input, current), body);
    assert.equal(projectHelpers.projectEditChanged(input, current), Object.keys(body).length > 0);
  }
  for (const name_zh of [null, undefined]) {
    const fields = { key: 'WEB', name: ' Web ', nameZh: ' ' };
    assert.deepEqual(projectHelpers.projectEditBody(fields, { key: 'WEB', name: 'Web', name_zh }), {});
    assert.equal(projectHelpers.projectEditChanged(fields, { key: 'WEB', name: 'Web', name_zh }), false);
  }
});

test('project label prefers Chinese name and falls back for null or absent values', () => {
  const project = { key: 'CASHIER', name: 'cashier-v2' };
  assert.equal(projectLabel({ ...project, name_zh: '收銀台' }), '收銀台（CASHIER）');
  assert.equal(projectLabel({ ...project, name_zh: null }), 'cashier-v2（CASHIER）');
  assert.equal(projectLabel(project), 'cashier-v2（CASHIER）');
  assert.equal(projectLabel({ ...project, name_zh: '中'.repeat(100) }), `${'中'.repeat(100)}（CASHIER）`);
});

test('editing Chinese name trims input and clears blank input', () => {
  assert.equal(typeof projectNameZhBody, 'function');
  assert.deepEqual(projectNameZhBody('  收銀台　'), { name_zh: '收銀台' });
  for (const input of ['', '   ', '\t\n　']) assert.deepEqual(projectNameZhBody(input), { name_zh: null });
});

test('Chinese name dirty state compares the submitted value with the current name', () => {
  assert.equal(typeof projectNameZhChanged, 'function');
  assert.equal(projectNameZhChanged(' 收銀台 ', '收銀台'), false);
  assert.equal(projectNameZhChanged('   ', null), false);
  assert.equal(projectNameZhChanged('', '收銀台'), true);
  assert.equal(projectNameZhChanged('新', '收銀台'), true);
});

test('updated project replaces by id after a key change without mutating the list', () => {
  assert.equal(typeof replaceProject, 'function');
  const projects = [{ id: '1', key: 'AA', name: 'a' }, { id: '2', key: 'BB', name: 'b' }];
  const updated = { id: '2', key: 'CC', name: 'b', name_zh: '中文' };
  const result = replaceProject(projects, updated);
  assert.notEqual(result, projects);
  assert.equal(result[0], projects[0]);
  assert.equal(result[1], updated);
  assert.equal(projects[1].name_zh, undefined);
});

test('only key conflicts belong next to the key input', () => {
  assert.equal(typeof projectHelpers.projectKeyError, 'function');
  assert.equal(projectHelpers.projectKeyError({ status: 409, code: 'KEY_EXISTS' }), true);
  for (const error of [null, undefined, { status: 400, code: 'INVALID_ARGUMENT' },
    { status: 409, code: 'VERSION_CONFLICT' }, { status: 500, code: 'KEY_EXISTS' }, { status: 0 }]) {
    assert.equal(projectHelpers.projectKeyError(error), false);
  }
});

test('project body includes trimmed Chinese name and omits blank input', () => {
  const fields = { key: 'CASHIER', name: 'cashier-v2' };
  for (const nameZh of [undefined, '', '   ', '\t\n　']) {
    assert.deepEqual(projectBody({ ...fields, nameZh }), fields);
  }
  assert.deepEqual(projectBody({ ...fields, nameZh: '  收銀台　' }), { ...fields, name_zh: '收銀台' });
});
