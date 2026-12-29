import { h, render, createContext } from 'preact';
import { useState, useEffect, useMemo, useLayoutEffect, useRef, useContext } from 'preact/hooks';
import htm from 'htm';
import { createAPI, safeNext, loginError, loginPath } from './api.js';
import { parseRoute, workspacePath, issuePath, chooseWorkspace, readOnlyRedirect } from './routes.js';
import { createList, issueQuery, statuses, priorities, boardColumns, activityValue } from './issues.js';
import { createIssueForm } from './create-issue.js';
import { projectLabel, projectBody, projectEditBody, projectEditChanged, replaceProject, projectKeyError } from './projects.js';
import { documentsPath, documentPath, createDocumentList, createDocumentForm, createDocumentDetail, createDocumentHistory } from './documents.js';
import { createDetail, issueTimeValue, issueInputValue } from './issue-detail.js';
import { createLabelForm } from './create-label.js';
import { markdown, safeURL, externalURL } from './markdown.js';
import DOMPurify from 'dompurify';
import { createStatusMenu } from './status-menu.js';
import { shortcut } from './shortcuts.js';
import { createLayers, textDraftDirty } from './layers.js';
import { Dialog, StatusDialog, SearchDialog, restoreFocus } from './dialogs.js';
import { errorText } from './errors.js';
import { createPoller } from './poller.js';
import { createRequestScope } from './request-scope.js';
import { guardWorkspace } from './workspace-guard.js';

const html = htm.bind(h);
const api = createAPI({
  fetch: window.fetch.bind(window),
  location: window.location,
  navigate: path => window.location.assign(path)
});
const RequestContext = createContext(api);
const confirmDiscard = message => window.confirm(message);
const startPolling = tick => createPoller({ tick, visibility: document,
  setTimeout: window.setTimeout.bind(window), clearTimeout: window.clearTimeout.bind(window) });

function navigate(path, replace = false) {
  window.history[replace ? 'replaceState' : 'pushState']({}, '', path);
  window.dispatchEvent(new Event('popstate'));
}

function remembered(key) {
  try {
    if (key !== undefined) localStorage.setItem('workspace', key);
    return localStorage.getItem('workspace');
  } catch {
    return null;
  }
}

const ErrorMessage = ({ error }) => error
  ? html`<p role="alert" class="error">${errorText(error)}</p>`
  : null;

function Options({ items }) {
  return Object.entries(items).map(([value, label]) => html`
    <option key=${value} value=${value}>${label}</option>
  `);
}

DOMPurify.addHook('uponSanitizeAttribute', (node, data) => {
  if (/^on/i.test(data.attrName) ||
      (['href', 'src', 'xlink:href'].includes(data.attrName) && !safeURL(data.attrValue))) {
    data.keepAttr = false;
  }
});
DOMPurify.addHook('afterSanitizeAttributes', node => {
  if (node.tagName === 'A' && externalURL(node.getAttribute('href') || '')) {
    node.setAttribute('target', '_blank');
    node.setAttribute('rel', 'noopener noreferrer');
  }
});
function Markdown({ source }) {
  const clean = DOMPurify.sanitize(markdown(source || ''), {
    ALLOWED_TAGS: ['p','br','hr','h1','h2','h3','h4','h5','h6','a','em','strong','del',
      'ul','ol','li','blockquote','pre','code','table','thead','tbody','tr','th','td'],
    ALLOWED_ATTR: ['href','title','class','start','align','target','rel'],
    FORBID_TAGS: ['img','iframe','object','embed','form','style','script'],
    ALLOWED_URI_REGEXP: /^(?:(?:https?|mailto):|[/?#]|[^:/?#]*(?:[/?#]|$))/i
  });
  return html`<div class="markdown" dangerouslySetInnerHTML=${{ __html: clean }} />`;
}

function LabelForm({ workspace, onCreated }) {
  const request = useContext(RequestContext);
  const [open, setOpen] = useState(false), [, redraw] = useState(0);
  const form = useMemo(() => createLabelForm({ request: body => request(
    `/api/workspaces/${encodeURIComponent(workspace)}/labels`,
    { method: 'POST', body: JSON.stringify(body) }
  ) }), [workspace]);
  const update = () => redraw(v => v + 1);
  if (!open) return html`<button onClick=${() => setOpen(true)}>新增標籤</button>`;
  return html`<section class="panel resource-form" aria-label="新增標籤">
    <h2>新增標籤</h2>
    <form onSubmit=${async e => {
      e.preventDefault(); const promise = form.submit(); update();
      const result = await promise; update();
      if (result?.ok) { onCreated(result.data); setOpen(false); form.name = ''; form.color = ''; }
    }}>
      <fieldset disabled=${form.pending} class="formgrid">
        <label>標籤名稱<input required value=${form.name} onInput=${e => { form.name = e.target.value; update(); }} /></label>
        <label>顏色（選填，#RRGGBB）<input value=${form.color} onInput=${e => { form.color = e.target.value; update(); }} /></label>
      </fieldset>
      <${ErrorMessage} error=${form.error} />
      <div class="actions">
        <button disabled=${form.pending}>建立標籤</button>
        <button type="button" disabled=${form.pending} onClick=${() => setOpen(false)}>取消</button>
      </div>
    </form>
  </section>`;
}

function IssueLink({ workspace, issue }) {
  const path = issuePath(workspace, issue.identifier || issue.id);
  return html`<a href=${path} onClick=${e => {
    if (e.button || e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) return;
    e.preventDefault(); navigate(path);
  }}><span class="identifier">${issue.identifier}</span> ${issue.title && html`<span class="card-title">${issue.title}</span>`}</a>`;
}

function Picker({ detail, kind, disabled, onSelect }) {
  const [text, setText] = useState(''), [rows, setRows] = useState([]),
    [pending, setPending] = useState(false), [error, setError] = useState(null);
  const search = async () => {
    if (pending) return;
    setPending(true); setError(null);
    const result = await detail.pick(kind, text);
    if (result.ok) setRows(result.data); else setError(result.error);
    setPending(false);
  };
  useEffect(() => { search(); }, [detail, kind]);
  const title = kind === 'parent' ? '父票券' : '關聯目標';
  return html`<div class="picker">
    <label>${title}搜尋<input aria-label=${title + '搜尋'} value=${text} disabled=${disabled || pending}
      onInput=${e => setText(e.target.value)} /></label>
    <button type="button" disabled=${disabled || pending} onClick=${search}>搜尋${title}</button>
    <${ErrorMessage} error=${error} />
    <label>${title}候選<select aria-label=${title + '候選'} value="" disabled=${disabled || pending}
      onChange=${e => { if (e.target.value) onSelect(rows.find(i => i.id === e.target.value)); }}>
      <option value="">選擇票券</option>
      ${rows.map(i => html`<option value=${i.id}>${i.identifier} ${i.title}</option>`)}
    </select></label>
    ${!pending && rows.length === 0 && html`<small>沒有符合條件的票券</small>`}
  </div>`;
}

const issueTime = value => new Date(value).toLocaleString();

function IssueSummary({ workspace, issue }) {
  return html`<${IssueLink} workspace=${workspace} issue=${issue} />
    <span class=${`badge status status-${issue.status}`}>${statuses[issue.status]}</span>
    ${issue.archived_at && html`<span class="tag">已封存</span>`}`;
}

function IssueText({ workspace, detail: d, run, update, layers }) {
  const request = useContext(RequestContext);
  const [parent, setParent] = useState(null), [parentError, setParentError] = useState(null);
  const draftForm = useRef(null);
  useLayoutEffect(() => {
    if (!d.draft) return;
    const previous = document.activeElement;
    const layer = { dirty: () => textDraftDirty(d), blocked: () => d.pending,
      close: () => { d.cancel(); update(); } };
    layers.push(layer);
    draftForm.current?.querySelector('input')?.focus();
    return () => { layers.remove(layer); restoreFocus(previous); };
  }, [!!d.draft]);
  const i = d.issue;
  useEffect(() => {
    let active = true;
    setParent(null);
    setParentError(null);
    if (i.parent_id) {
      const path = `/api/workspaces/${encodeURIComponent(workspace)}/issues/` +
        encodeURIComponent(i.parent_id);
      request(path).then(result => {
        if (!active) return;
        if (result.ok) setParent(result.data); else setParentError(result.error);
      });
    }
    return () => { active = false; };
  }, [d, i.parent_id, i.version]);
  const unchanged = d.draft?.title === i.title && d.draft?.description === i.description;
  return html`<section class="panel">
    <p class="muted"><span class="identifier">${i.identifier}</span> · 版本 ${i.version}
      ${i.archived_at && html`<span class="tag">已封存</span>`}</p>
    <h1>${i.title}</h1>
    <p>狀態：<span class=${`badge status status-${i.status}`}>${statuses[i.status]}</span> · 優先級：<span class=${`badge priority-${i.priority}`}>${priorities[i.priority]}</span></p>
    <p>標籤：${i.labels.length
      ? i.labels.map(l => html`<span class="tag">${l.name}</span>`) : '無'}</p>
    <p>父票券：${parent
      ? html`<${IssueLink} workspace=${workspace} issue=${parent} />`
      : i.parent_id ? '載入中…' : '無'}</p>
    <${ErrorMessage} error=${parentError} />
    <p class="muted">
      建立：<time dateTime=${i.created_at}>${issueTime(i.created_at)}</time> ·
      更新：<time dateTime=${i.updated_at}>${issueTime(i.updated_at)}</time>
    </p>
    ${d.readOnly && html`<p>開始日期：${i.started_on || '無'} · 完成日期：${i.completed_on || '無'}</p>`}
    <${Markdown} source=${i.description} />
    <${ErrorMessage} error=${d.error} />
    ${d.remoteUpdated && (d.draft || Object.keys(d.attempt).length) && html`<p role="status" class="panel">
      遠端內容已更新 <button disabled=${d.pending} onClick=${() => run(() => d.reload())}>載入最新內容</button>
    </p>`}
    ${d.conflict && html`<div role="alert" class="error">版本衝突，草稿已保留。
      <button disabled=${d.pending}
        onClick=${() => run(() => d.reload())}>重新載入</button></div>`}
    ${d.draft ? html`<form ref=${draftForm} onSubmit=${e => {
      e.preventDefault(); run(() => d.saveText());
    }}>
      <fieldset disabled=${d.pending} class="formgrid">
        <label class="wide">標題草稿<input required value=${d.draft.title}
          onInput=${e => { d.draft.title = e.target.value; update(); }} /></label>
        <label class="wide">描述草稿<textarea value=${d.draft.description}
          onInput=${e => { d.draft.description = e.target.value; update(); }} /></label>
      </fieldset>
      <div class="actions">
        <button disabled=${d.pending || unchanged}>儲存文字</button>
        <button type="button" disabled=${d.pending}
          onClick=${() => layers.escape()}>取消編輯</button>
      </div>
    </form>` : !d.readOnly && html`<button disabled=${d.pending}
      onClick=${() => { d.edit(); update(); }}>編輯標題與描述</button>`}
  </section>`;
}

function IssueSettings({ detail: d, labels, run, update }) {
  const i = d.issue;
  const attempt = (field, value) => {
    d.attempt = { ...d.attempt, [field]: value };
    update();
  };
  const parent = Object.hasOwn(d.attempt, 'parent_id') ? d.attempt.parent_id : i.parent_id;
  return html`<section class="panel">
    <h2>票券設定</h2>
    <form onSubmit=${e => { e.preventDefault(); run(() => d.patch(d.attempt)); }}>
      <fieldset disabled=${d.pending} class="formgrid">
        <label>狀態<select aria-label="詳情狀態" value=${d.attempt.status ?? i.status}
          onChange=${e => attempt('status', e.target.value)}>
          <${Options} items=${statuses} /></select></label>
        <label>優先級<select aria-label="詳情優先級" value=${d.attempt.priority ?? i.priority}
          onChange=${e => attempt('priority', Number(e.target.value))}>
          <${Options} items=${priorities} /></select></label>
        <h3 class="wide">工時與用量</h3>
        ${[
          { key: 'estimate_hours', label: '預估工時', type: 'number', step: '0.25', min: '0', max: '10000' },
          { key: 'actual_hours', label: '實際工時', type: 'number', step: '0.25', min: '0', max: '10000' },
          { key: 'started_on', label: '開始日期', type: 'date' },
          { key: 'completed_on', label: '完成日期', type: 'date' },
          { key: 'tokens_claude', label: 'Claude tokens', type: 'number', step: '1', min: '0', max: '9007199254740991' },
          { key: 'tokens_codex', label: 'Codex tokens', type: 'number', step: '1', min: '0', max: '9007199254740991' },
          { key: 'tokens_agy', label: 'agy tokens', type: 'number', step: '1', min: '0', max: '9007199254740991' }
        ].map(({ key, label, type, step, min, max }) => {
          const value = Object.hasOwn(d.attempt, key) ? d.attempt[key] : i[key];
          return html`<label>${label}<input aria-label=${label}
            type=${type} step=${step} min=${min} max=${max}
            value=${value ?? ''} onInput=${e => {
              const input = issueInputValue(e.target);
              if (input !== undefined) attempt(key, issueTimeValue(key, input));
            }} /></label>`;
        })}
        <label class="wide">標籤（可複選）<select multiple aria-label="詳情標籤"
          value=${d.attempt.label_ids ?? i.labels.map(l => l.id)}
          onChange=${e => attempt('label_ids', Array.from(e.target.selectedOptions, o => o.value))}>
          ${labels.map(l => html`<option value=${l.id}>${l.name}</option>`)}</select></label>
        <div class="wide">
          <${Picker} detail=${d} kind="parent" disabled=${d.pending}
            onSelect=${row => attempt('parent_id', row.id)} />
          <p>待儲存父票券 ID：${parent || '無'}</p>
          <button type="button" onClick=${() => attempt('parent_id', null)}>清除父票券</button>
        </div>
      </fieldset>
      <div class="actions">
        <button disabled=${d.pending || !Object.keys(d.attempt).length}>儲存設定</button>
        <button type="button" disabled=${d.pending}
          onClick=${() => { d.attempt = {}; update(); }}>取消設定</button>
        <button type="button" disabled=${d.pending}
          onClick=${() => run(() => d.patch({ archived: !i.archived_at }))}>
          ${i.archived_at ? '取消封存' : '封存票券'}</button>
      </div>
    </form>
  </section>`;
}

function IssueRelations({ workspace, detail: d, run }) {
  const [relationType, setRelationType] = useState('blocks'), [target, setTarget] = useState(null);
  return html`<section class="panel"><h2>關聯</h2>
    ${[['blocks','阻擋'],['blocked_by','被阻擋'],['relates','相關']].map(([kind,name]) => html`
      <h3>${name}</h3>
      <ul>${d.issue[kind].map(row => html`<li key=${row.id}>
        <${IssueSummary} workspace=${workspace} issue=${row} />
        ${!d.readOnly && html`<button disabled=${d.pending} onClick=${() => run(() => d.relation(kind, row.id, true))}>
          移除${name} ${row.identifier}</button>`}
      </li>`)}</ul>
      ${!d.issue[kind].length && html`<p class="muted">無</p>`}`)}
    ${!d.readOnly && html`<form onSubmit=${async e => {
      e.preventDefault();
      const result = await run(() => d.relation(relationType, target.id));
      if (result?.ok) setTarget(null);
    }}>
      <fieldset disabled=${d.pending} class="formgrid">
        <label>關聯類型<select aria-label="關聯類型" value=${relationType}
          onChange=${e => setRelationType(e.target.value)}>
          <option value="blocks">阻擋</option><option value="blocked_by">被阻擋</option>
          <option value="relates">相關</option>
        </select></label>
        <${Picker} detail=${d} kind="relation" disabled=${d.pending} onSelect=${setTarget} />
      </fieldset>
      <p>關聯目標：${target ? `${target.identifier} ${target.title}` : '尚未選擇'}</p>
      <button disabled=${d.pending || !target}>新增關聯</button>
    </form>`}
  </section>`;
}

function IssueComments({ detail: d, run }) {
  const [comment, setComment] = useState('');
  return html`<section class="panel" aria-label="留言"><h2>留言</h2>
    ${d.readOnly && !d.comments.rows.length && html`<p class="muted">沒有留言</p>`}
    ${d.comments.rows.map(c => html`<section class="comment" key=${c.id}>
      <p class="muted">${c.author} · ${issueTime(c.created_at)}</p>
      <${Markdown} source=${c.body} />
    </section>`)}
    ${d.comments.hasMore && html`<button disabled=${d.pending || d.pagePending}
      onClick=${() => run(() => d.more('comments'))}>載入更多留言</button>`}
    ${!d.readOnly && html`<form onSubmit=${async e => {
      e.preventDefault();
      const result = await run(() => d.comment(comment));
      if (result?.ok) { d.commentDraft = ''; setComment(''); }
    }}>
      <label>新增留言<textarea required disabled=${d.pending} value=${comment}
        onInput=${e => { d.commentDraft = e.target.value; setComment(e.target.value); }} /></label>
      <button disabled=${d.pending || !comment.trim()}>送出留言</button>
    </form>`}
  </section>`;
}

function IssueActivity({ detail: d, run }) {
  return html`<section class="panel" aria-label="歷程"><h2>歷程</h2>
    ${!d.activityLoaded ? html`<button disabled=${d.pending || d.pagePending}
      onClick=${() => run(() => d.more('activity'))}>顯示歷程</button>` : html`
      <ul>${d.activity.rows.map(a => html`<li key=${a.id}>
        ${issueTime(a.created_at)} · ${a.actor} · ${a.field}
        <pre>${activityValue(a.field, a.old_value)} → ${activityValue(a.field, a.new_value)}</pre>
      </li>`)}</ul>
      ${d.activity.hasMore && html`<button disabled=${d.pending || d.pagePending}
        onClick=${() => run(() => d.more('activity'))}>載入更多歷程</button>`}
    `}
  </section>`;
}

function IssueDetail({ workspace, reference, labels, onLabelCreated, layers, actions, readOnly }) {
  const request = useContext(RequestContext);
  const [, redraw] = useState(0);
  const [statusOpen, setStatusOpen] = useState(false);
  const [statusError, setStatusError] = useState(null);
  const d = useMemo(() => createDetail({ workspace, ref: reference, request, readOnly }),
    [workspace, reference, readOnly]);
  const update = () => redraw(v => v + 1);
  const run = async action => {
    const promise = action();
    update();
    const result = await promise;
    update();
    return result;
  };
  useEffect(() => { run(() => d.reload()); }, [d]);
  useEffect(() => {
    const poller = startPolling(async () => { await d.poll(); update(); });
    return () => { poller.stop(); d.sequence++; };
  }, [d]);
  const openStatus = () => { setStatusError(null); setStatusOpen(true); };
  useLayoutEffect(() => {
    actions.detail = d;
    actions.status = () => { if (!d.readOnly && d.issue && !d.pending) openStatus(); };
    return () => { actions.status = null; actions.detail = null; };
  }, [d]);
  const i = d.issue;
  const back = workspacePath(workspace, i?.project_key || '');
  if (!i) return html`<section class="panel">
    <a href=${back}>返回清單</a>
    ${d.error?.status === 404 ? html`<h2>找不到票券</h2>` : html`
      <${ErrorMessage} error=${d.error} />
      ${d.error ? html`<button onClick=${() => run(() => d.reload())}>重試</button>`
        : html`<p role="status">載入中…</p>`}
    `}
  </section>`;
  return html`<article aria-label="票券詳情" aria-busy=${d.pending}>
    <div class="detail-navigation">
    <a href=${back} onClick=${e => { e.preventDefault(); navigate(back); }}>返回清單</a>
    ${!readOnly && html`<button disabled=${d.pending} onClick=${openStatus}>變更狀態</button>`}
    </div>
    <div class=${readOnly ? '' : 'detail-grid'}><div class="detail-content">
    <${IssueText} workspace=${workspace} detail=${d} run=${run} update=${update} layers=${layers} />
    <section class="panel"><h2>直屬子票券</h2>
      <ul>${i.children.map(row => html`<li key=${row.id}>
        <${IssueSummary} workspace=${workspace} issue=${row} />
      </li>`)}</ul>
      ${!i.children.length && html`<p class="muted">沒有子票券</p>`}
    </section>
    <${IssueRelations} workspace=${workspace} detail=${d} run=${run} />
    <${IssueComments} detail=${d} run=${run} />
    ${!readOnly && html`<${IssueActivity} detail=${d} run=${run} />`}
    </div>${!readOnly && html`<aside class="properties">
      <${IssueSettings} detail=${d} labels=${labels} run=${run} update=${update} />
      <${LabelForm} workspace=${workspace} onCreated=${onLabelCreated} />
    </aside>`}</div>
    ${!readOnly && statusOpen && html`<${StatusDialog} issue=${i} layers=${layers} pending=${d.pending}
      error=${statusError} conflict=${statusError?.code === 'VERSION_CONFLICT'} close=${() => setStatusOpen(false)}
      reload=${async () => {
        const result = await run(() => d.reload());
        if (result?.ok) setStatusOpen(false); else if (result) setStatusError(result.error);
      }}
      choose=${async status => {
        if (d.pending) return;
        if (status === d.issue.status) { setStatusOpen(false); return; }
        const result = await run(() => d.patch({ status }));
        if (result?.ok) setStatusOpen(false);
        else if (result) setStatusError(result.error);
      }} />`}
  </article>`;
}

function Login() {
  const [password, setPassword] = useState(''),
    [pending, setPending] = useState(false),
    [error, setError] = useState('');

  async function submit(e) {
    e.preventDefault();
    if (pending) return;
    setPending(true);
    setError('');
    const result = await api('/auth/login', {
      method: 'POST',
      body: JSON.stringify({ password })
    });
    setPending(false);
    if (result.ok) {
      window.location.assign(safeNext(new URLSearchParams(location.search).get('next')));
    } else setError(loginError(result.error));
  }

  return html`
    <main class="panel narrow">
      <div class="brand">LITE LINEAR</div>
      <h1>歡迎回來</h1>
      <p class="muted">登入你的工作空間，接著把事情完成。</p>
      <form onSubmit=${submit}>
        <label>
          密碼
          <input
            type="password" autoComplete="current-password" required
            value=${password} onInput=${e => setPassword(e.target.value)}
          />
        </label>
        ${error && html`<p role="alert" class="error">${error}</p>`}
        <button class="primary" disabled=${pending}>
          ${pending ? '登入中…' : '登入'}
        </button>
      </form>
    </main>
  `;
}

const workspaceResource = {
  path: '/api/workspaces',
  body: ({ key, name }) => ({ key, name }),
  keyHint: '例如 personal，使用小寫英文字母',
  showNameZh: false
};

// With layers the form opens as a dialog; without them it is part of the page.
function ResourceForm({ kind, resource, onCreated, onClose, layers }) {
  const request = useContext(RequestContext);
  const [key, setKey] = useState(''),
    [name, setName] = useState(''),
    [nameZh, setNameZh] = useState(''),
    [pending, setPending] = useState(false),
    [error, setError] = useState(null);

  async function submit(e) {
    e.preventDefault();
    if (pending) return;
    setPending(true);
    setError(null);
    const result = await request(resource.path, {
      method: 'POST',
      body: JSON.stringify(resource.body({ key, name, nameZh }))
    });
    if (result.aborted) return;
    setPending(false);
    if (result.ok) onCreated(result.data);
    else setError(result.error);
  }

  const form = html`
      <form onSubmit=${submit}>
        <fieldset disabled=${pending} class="formgrid">
          <label>
            Key
            <input
              required value=${key} onInput=${e => setKey(e.target.value)}
              autoCapitalize="none" spellcheck="false"
            />
            <small>${resource.keyHint}</small>
          </label>
          <label>
            名稱
            <input required value=${name} onInput=${e => setName(e.target.value)} />
          </label>
          ${resource.showNameZh && html`<label>
            中文名稱（選填）
            <input value=${nameZh} onInput=${e => setNameZh(e.target.value)} />
            <small>去除頭尾空白後為 1–100 字</small>
          </label>`}
        </fieldset>
        <${ErrorMessage} error=${error} />
        <div class="actions">
          <button class="primary" disabled=${pending}>${pending ? '建立中…' : '建立'}</button>
          ${layers && html`
            <button type="button" disabled=${pending} onClick=${() => layers.escape()}>取消</button>
          `}
        </div>
      </form>
  `;
  if (!layers) return html`<section class="panel resource-form"><h2>建立 ${kind}</h2>${form}</section>`;
  return html`<${Dialog} title=${`建立 ${kind}`} layers=${layers} close=${onClose} initialFocus="input"
    dirty=${() => !!(key || name || nameZh)} blocked=${() => pending}>${form}<//>`;
}

function IssueForm({ workspace, project, projects, labels, onClose, onCreated, layers }) {
  const request = useContext(RequestContext);
  const [, redraw] = useState(0);
  const update = () => redraw(v => v + 1);
  const form = useMemo(() => {
    const controller = createIssueForm({
      uuid: () => crypto.randomUUID(),
      request: body => request(`/api/workspaces/${encodeURIComponent(workspace)}/issues`, {
        method: 'POST',
        body: JSON.stringify(body)
      })
    });
    controller.open(project);
    return controller;
  }, []);
  const field = (key) => e => {
    const value = issueInputValue(e.target);
    if (value === undefined) return;
    form.fields[key] = value;
    update();
  };

  async function submit(e) {
    e.preventDefault();
    const promise = form.submit();
    update();
    const result = await promise;
    update();
    if (result?.ok) onCreated();
  }

  return html`
    <${Dialog} title="建立票券" layers=${layers} close=${onClose} initialFocus="select"
      dirty=${() => form.dirty} blocked=${() => form.pending}>
      <form onSubmit=${submit}>
        <fieldset disabled=${form.pending} class="formgrid">
          <label>
            專案
            <select
              aria-label="專案" required
              value=${form.fields.project_key} onChange=${field('project_key')}
            >
              <option value="">選擇專案</option>
              ${projects.map(p => html`<option value=${p.key}>${projectLabel(p)}</option>`)}
            </select>
          </label>
          <label>
            標題
            <input required value=${form.fields.title} onInput=${field('title')} />
          </label>
          <label class="wide">
            描述
            <textarea value=${form.fields.description} onInput=${field('description')} />
          </label>
          <label>
            狀態
            <select aria-label="狀態" value=${form.fields.status} onChange=${field('status')}>
              <${Options} items=${statuses} />
            </select>
          </label>
          <label>
            優先級
            <select aria-label="優先級" value=${form.fields.priority} onChange=${field('priority')}>
              <${Options} items=${priorities} />
            </select>
          </label>
          <label class="wide">
            標籤（可複選）
            <select
              aria-label="標籤（可複選）" multiple value=${form.fields.label_ids}
              onChange=${e => {
                form.fields.label_ids = Array.from(e.target.selectedOptions, o => o.value);
                update();
              }}
            >
              ${labels.map(l => html`<option value=${l.id}>${l.name}</option>`)}
            </select>
          </label>
          <label>
            預估工時
            <input type="number" step="0.25" min="0" max="10000"
              value=${form.fields.estimate_hours} onInput=${field('estimate_hours')} />
          </label>
        </fieldset>
        <${ErrorMessage} error=${form.error} />
        <div class="actions">
          <span class="muted"><kbd>Esc</kbd> 關閉</span>
          <button class="primary" disabled=${form.pending}>
            ${form.pending ? '送出中…' : '建立票券'}
          </button>
          <button
            type="button" disabled=${form.pending}
            onClick=${() => layers.escape()}
          >取消</button>
        </div>
      </form>
    <//>
  `;
}

function DocumentReading({ workspace, id, layers }) {
  const request = useContext(RequestContext);
  const [, redraw] = useState(0);
  const update = () => redraw(v => v + 1);
  const draftForm = useRef(null);
  const d = useMemo(() => createDocumentDetail({ workspace, id, request }), [workspace, id, request]);
  const history = useMemo(() => createDocumentHistory({ workspace, id, request }), [workspace, id, request]);
  const run = async (action, writes = false) => {
    const pending = action(); update();
    const result = await pending;
    if (!result?.aborted) update();
    if (writes && result?.ok && history.loaded) await run(() => history.refresh());
  };
  useEffect(() => {
    let active = true;
    const controller = new AbortController();
    d.load({ signal: controller.signal }).then(result => { if (active && !result?.aborted) update(); });
    return () => { active = false; controller.abort(); };
  }, [d]);
  useEffect(() => {
    const poller = startPolling(async () => { await d.poll(history); update(); });
    return () => { poller.stop(); d.sequence += 1; history.reset(); };
  }, [d, history]);
  useLayoutEffect(() => {
    if (!d.draft) return;
    const previous = document.activeElement;
    const layer = { dirty: () => d.dirty, blocked: () => d.pending,
      close: () => { d.cancel(); update(); } };
    layers.push(layer);
    draftForm.current?.querySelector('input')?.focus();
    return () => { layers.remove(layer); restoreFocus(previous); };
  }, [d, !!d.draft]);
  const { doc, error } = d;
  if (error?.code === 'NOT_FOUND') return html`<section>
    <p role="alert">找不到文件</p><a href=${workspacePath(workspace)}
      onClick=${e => { e.preventDefault(); navigate(workspacePath(workspace)); }}>返回專案列表</a>
  </section>`;
  if (error && !doc) return html`<${ErrorMessage} error=${error} /><button disabled=${d.pending} onClick=${() => run(() => d.reload())}>重試</button>`;
  if (!doc) return html`<p role="status">載入文件中…</p>`;
  const back = documentsPath(workspace, doc.project_key);
  return html`<article class="document-reading">
    <nav class="detail-navigation"><a href=${back} onClick=${e => { e.preventDefault(); navigate(back); }}>返回 ${doc.project_key} 文件</a></nav>
    <section class="panel">
      <h1>${doc.title}</h1>
      <p class="muted">${doc.project_key} · <time dateTime=${doc.updated_at}>${issueTime(doc.updated_at)}</time></p>
      ${doc.archived_at && html`<span class="tag">已封存</span>`}
      <${ErrorMessage} error=${d.conflict ? null : error} />
      ${d.conflict && html`<div role="alert" class="error">版本衝突，草稿已保留。
        <button disabled=${d.pending} onClick=${() => run(() => d.reload())}>重新載入</button>
      </div>`}
      ${d.draft && d.remoteUpdated && html`<p role="status" class="panel">已有新版本
        <button disabled=${d.pending} onClick=${() => run(() => d.reload())}>重新載入</button>
      </p>`}
      ${d.draft ? html`<form ref=${draftForm} onSubmit=${e => { e.preventDefault(); run(() => d.save(), true); }}>
        <fieldset class="formgrid" disabled=${d.pending}>
          <label class="wide">標題<input required value=${d.draft.title}
            onInput=${e => { d.setDraft('title', e.target.value); update(); }} /></label>
          <label class="wide">內文（Markdown）<textarea value=${d.draft.body}
            onInput=${e => { d.setDraft('body', e.target.value); update(); }} /></label>
        </fieldset>
        <div class="actions">
          <button class="primary" disabled=${d.pending || !d.dirty}>${d.pending ? '儲存中…' : '儲存'}</button>
          <button type="button" disabled=${d.pending} onClick=${() => layers.escape()}>取消</button>
        </div>
      </form>` : html`<${Markdown} source=${doc.body} />
        <button disabled=${d.pending} onClick=${() => { d.edit(); update(); }}>編輯</button>`}
      <button disabled=${d.pending} onClick=${() => run(() => d.setArchived(!doc.archived_at), true)}>
        ${doc.archived_at ? '取消封存' : '封存'}</button>
    </section>
    <section class="panel" aria-label="歷程">
      <h2>歷程</h2>
      <p class="muted">每筆為被取代前的版本內容；時間與操作者為取代它的那次修改。</p>
      ${!history.loaded ? html`<button onClick=${() => run(() => history.open())}>顯示歷程</button>` : html`
        <${ErrorMessage} error=${history.error} />
        ${history.error && html`<button disabled=${history.pending} onClick=${() => run(() => history.refresh())}>重試</button>`}
        ${history.pending && html`<p role="status">載入歷程中…</p>`}
        ${!history.pending && !history.error && !history.list.rows.length && html`<p>尚無歷程</p>`}
        <ul class="document-history">${history.list.rows.map(row => html`<li key=${row.version}>
          <button aria-pressed=${history.selected?.version === row.version} onClick=${() => run(() => history.show(row.version))}>v${row.version} · <time dateTime=${row.created_at}>${issueTime(row.created_at)}</time> · ${row.actor}</button>
        </li>`)}</ul>
        ${history.list.hasMore && html`<button disabled=${history.pending} onClick=${() => run(() => history.more())}>載入更多歷程</button>`}
      `}
      <${ErrorMessage} error=${history.selectedError} />
      ${history.selectedPending && html`<p role="status">載入版本中…</p>`}
      ${(history.selected || history.selectedPending) && html`<div>
        <button onClick=${() => { history.close(); update(); }}>關閉</button>
        ${history.selected && html`<h3>第 ${history.selected.version} 版</h3>
          <h4>${history.selected.title}</h4>
          <${Markdown} source=${history.selected.body} />`}
      </div>`}
    </section>
  </article>`;
}

function DocumentForm({ workspace, project, layers, onClose }) {
  const request = useContext(RequestContext);
  const [, redraw] = useState(0);
  const update = () => redraw(v => v + 1);
  const form = useMemo(() => {
    const form = createDocumentForm({ uuid: () => crypto.randomUUID(), request: body => request(
      `/api/workspaces/${encodeURIComponent(workspace)}/documents`, { method: 'POST', body: JSON.stringify(body) }
    ) });
    form.open(project);
    return form;
  }, []);
  const field = key => e => { form.fields[key] = e.target.value; update(); };
  return html`<${Dialog} title="建立文件" layers=${layers} close=${onClose}
    dirty=${() => form.dirty} blocked=${() => form.pending}>
    <form onSubmit=${async e => {
      e.preventDefault();
      const pending = form.submit(); update();
      const result = await pending;
      if (result?.aborted) return;
      update();
      if (result?.ok) { onClose(); navigate(documentPath(workspace, result.data.id)); }
    }}>
      <fieldset disabled=${form.pending} class="formgrid">
        <label class="wide">標題<input required value=${form.fields.title} onInput=${field('title')} /></label>
        <label class="wide">內文（Markdown）<textarea value=${form.fields.body} onInput=${field('body')} /></label>
      </fieldset>
      <${ErrorMessage} error=${form.error} />
      <div class="actions">
        <button class="primary" disabled=${form.pending}>${form.pending ? '送出中…' : '建立文件'}</button>
        <button type="button" disabled=${form.pending} onClick=${() => layers.escape()}>取消</button>
      </div>
    </form>
  <//>`;
}

function DocumentList({ workspace, project, layers }) {
  const request = useContext(RequestContext);
  const [, redraw] = useState(0), [creating, setCreating] = useState(false);
  const list = useMemo(() => createDocumentList({ workspace, project, request }), [workspace, project, request]);
  const update = () => redraw(v => v + 1);
  const load = async (append = false) => {
    const pending = list.load(append); update();
    await pending; update();
  };
  useEffect(() => {
    load();
    const poller = startPolling(async () => { await list.poll(); update(); });
    return () => { poller.stop(); list.reset({ project_key: project }); };
  }, [list]);
  return html`<section aria-label="專案文件">
    <div class="listhead"><h2>文件</h2><button class="primary" onClick=${() => setCreating(true)}>建立文件</button></div>
    <label class="check"><input type="checkbox" checked=${!!list.filters.include_archived} onChange=${async e => {
      const pending = list.setIncludeArchived(e.target.checked); update();
      await pending; update();
    }} />顯示已封存</label>
    <${ErrorMessage} error=${list.error} />
    ${list.error && html`<button disabled=${list.pending} onClick=${() => load(list.rows.length > 0)}>重試</button>`}
    ${list.pending && html`<p role="status">載入文件中…</p>`}
    ${!list.pending && !list.error && !list.rows.length && html`<p>這個專案還沒有文件，建立第一份文件吧。</p>`}
    <ul class="document-list">${list.rows.map(doc => {
      const path = documentPath(workspace, doc.id);
      return html`<li key=${doc.id}><a href=${path} onClick=${e => {
        if (e.button || e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) return;
        e.preventDefault(); navigate(path);
      }}>${doc.title}</a>${doc.archived_at && html`<span class="tag">已封存</span>`}<time dateTime=${doc.updated_at}>${issueTime(doc.updated_at)}</time></li>`;
    })}</ul>
    ${list.hasMore && html`<button disabled=${list.pending} onClick=${() => load(true)}>載入更多</button>`}
    ${creating && html`<${DocumentForm} workspace=${workspace} project=${project} layers=${layers} onClose=${() => setCreating(false)} />`}
  </section>`;
}

function IssueList({ workspace, project, labels, revision, layers, actions, readOnly }) {
  const request = useContext(RequestContext);
  const [filters, setFilters] = useState({
    status: '', priority: '', label: '', include_archived: false
  });
  const list = useMemo(() => createList(), []);
  const [view, setView] = useState('List'), [reload, setReload] = useState(0);
  const menu = useMemo(() => createStatusMenu({ workspace, list, request, readOnly }), [workspace, list, readOnly]);
  const [, redraw] = useState(0),
    [loading, setLoading] = useState(false),
    [error, setError] = useState(null);
  const path = `/api/workspaces/${encodeURIComponent(workspace)}/issues`;
  const update = () => redraw(v => v + 1);
  const openStatus = issue => { menu.open(issue); update(); };
  const [dropKey, setDropKey] = useState(null), dragged = useRef(null), board = useRef(null);
  const drop = async status => {
    const issue = list.rows.find(i => i.id === dragged.current);
    dragged.current = null; setDropKey(null);
    if (!issue) return;
    const promise = menu.move(issue, status); update(); await promise; update();
  };
  // Pin the board to the viewport so its horizontal scrollbar is always on screen.
  useLayoutEffect(() => {
    const el = board.current;
    if (!el) return;
    const fit = () => el.style.setProperty('--board-top', `${el.getBoundingClientRect().top + scrollY}px`);
    fit(); addEventListener('resize', fit);
    return () => removeEventListener('resize', fit);
  });
  useLayoutEffect(() => {
    actions.status = () => {
      const id = document.activeElement?.closest('[data-issue-id]')?.dataset.issueId;
      const issue = list.rows.find(i => i.id === id);
      if (issue) openStatus(issue);
    };
    return () => { actions.status = null; list.reset({}); };
  }, [list, menu]);

  useEffect(() => {
    list.reset({ ...filters, project_key: project });
    const generation = list.beginLoad();
    setError(null);
    setLoading(true);
    redraw(v => v + 1);
    request(path + '?' + issueQuery(list.filters)).then(result => {
      if (generation !== list.generation) return;
      if (result.ok) list.accept(result, false, generation);
      else setError(result.error);
      setLoading(false);
      list.finishLoad(generation);
      redraw(v => v + 1);
    });
    return () => {
      list.reset({});
    };
  }, [workspace, project, filters, revision, reload]);
  useEffect(() => {
    const poller = startPolling(async () => {
      if (await list.poll({workspace,request})) setError(null);
      update();
    });
    return () => poller.stop();
  }, [list, workspace, request]);

  async function more() {
    if (loading) return;
    setLoading(true);
    const generation = list.beginLoad();
    setError(null);
    const result = await request(path + '?' + issueQuery(list.filters, list.cursor));
    if (generation !== list.generation) return;
    if (result.ok) list.accept(result, true, generation);
    else setError(result.error);
    setLoading(false);
    list.finishLoad(generation);
    redraw(v => v + 1);
  }

  const filter = key => e => setFilters({
    ...filters,
    [key]: e.target.type === 'checkbox' ? e.target.checked : e.target.value
  });

  return html`
    <section aria-label="票券清單">
      <div class="view-toolbar">
      <div class="filters">
        <label>
          狀態
          <select aria-label="狀態" value=${filters.status} onChange=${filter('status')}>
            <option value="">全部狀態</option>
            <${Options} items=${statuses} />
          </select>
        </label>
        <label>
          優先級
          <select aria-label="優先級" value=${filters.priority} onChange=${filter('priority')}>
            <option value="">全部優先級</option>
            <${Options} items=${priorities} />
          </select>
        </label>
        <label>
          標籤
          <select aria-label="標籤" value=${filters.label} onChange=${filter('label')}>
            <option value="">全部標籤</option>
            ${labels.map(l => html`<option value=${l.name}>${l.name}</option>`)}
          </select>
        </label>
        ${!readOnly && html`<label class="check">
          <input
            type="checkbox" checked=${filters.include_archived}
            onChange=${filter('include_archived')}
          />
          顯示已封存
        </label>`}
      </div>
      <div class="segmented" aria-label="票券檢視">
        ${['List', 'Board'].map(name => html`<button aria-pressed=${view === name}
          onClick=${() => setView(name)}>${name}</button>`)}
      </div>
      </div>
      <${ErrorMessage} error=${error} />
      ${view === 'Board' ? html`<div class="board" ref=${board} aria-label="票券看板" aria-busy=${loading}>
        ${boardColumns(list).columns.map(column => html`<section class=${`board-column ${dropKey === column.key ? 'drop-target' : ''}`} key=${column.key}
          aria-label=${column.label}
          onDragOver=${e => { if (!dragged.current) return; e.preventDefault(); if (dropKey !== column.key) setDropKey(column.key); }}
          onDragLeave=${e => { if (!e.currentTarget.contains(e.relatedTarget)) setDropKey(k => k === column.key ? null : k); }}
          onDrop=${e => { e.preventDefault(); drop(column.key); }}>
          <h3><span class=${`badge status status-${column.key}`}>${column.label}</span><code>${column.rows.length}</code></h3>
          ${column.rows.map(issue => html`<div class=${`panel board-card ${issue.status === 'canceled' ? 'canceled' : ''}`} data-issue-id=${issue.id} key=${issue.id}
            draggable=${!readOnly && !menu.pending}
            onDragStart=${e => { dragged.current = issue.id; e.dataTransfer.effectAllowed = 'move'; e.dataTransfer.setData('text/plain', issue.identifier); }}
            onDragEnd=${() => { dragged.current = null; setDropKey(null); }}>
            <${IssueLink} workspace=${workspace} issue=${issue} />
            <div class="card-footer"><span class=${`badge priority-${issue.priority}`}>${priorities[issue.priority]}</span>
            ${issue.labels.map(label => html`<span class="tag" key=${label.id}>${label.name}</span>`)}
            ${issue.archived_at && html`<span class="tag">已封存</span>`}
            </div>
            ${!readOnly && html`<button onClick=${() => openStatus(issue)}>變更狀態</button>`}
          </div>`)}
          ${!column.rows.length && html`<p>沒有票券</p>`}
        </section>`)}
      </div>` : html`<div class="tablewrap" aria-busy=${loading}>
        <table>
          <thead>
            <tr><th>票號</th><th>標題</th><th>狀態</th><th>優先級</th><th>標籤</th>${!readOnly && html`<th>操作</th>`}</tr>
          </thead>
          <tbody>
            ${list.rows.map(issue => html`
              <tr key=${issue.id} data-issue-id=${issue.id} class=${`issue-row ${issue.status === 'canceled' ? 'canceled' : ''}`} onClick=${e => {
                if (e.target.closest('a,button') || e.button || e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) return;
                navigate(issuePath(workspace,issue.identifier));
              }}>
                <td><${IssueLink} workspace=${workspace} issue=${{...issue,title:''}} /></td>
                <td>${issue.title} ${issue.archived_at && html`<span class="tag">已封存</span>`}</td>
                <td><span class=${`badge status status-${issue.status}`}>${statuses[issue.status]}</span></td>
                <td><span class=${`badge priority-${issue.priority}`}>${priorities[issue.priority]}</span></td>
                <td>
                  ${issue.labels.map(label => html`
                    <span class="tag" key=${label.id}>${label.name}</span>
                  `)}
                </td>
                ${!readOnly && html`<td><button onClick=${() => openStatus(issue)}>變更狀態</button></td>`}
              </tr>
            `)}
          </tbody>
        </table>
        ${list.rows.length === 0 && html`
          <p class="empty">${loading ? '載入中…' : '沒有符合條件的票券'}</p>
        `}
      </div>`}
      <div class="paging" aria-live="polite">
        ${list.hasMore && html`
          <p class="muted">尚有資料（尚有更多票券）</p>
          <button disabled=${loading} onClick=${more}>${loading ? '載入中…' : '載入更多'}</button>
        `}
      </div>
      ${menu.issue && !menu.dragging && html`<${StatusDialog} issue=${menu.issue} layers=${layers} pending=${menu.pending} focusIssue=${true}
        error=${menu.error} conflict=${menu.conflict} close=${() => { menu.close(); update(); }}
        reload=${() => { menu.close(); update(); setReload(v => v + 1); }}
        choose=${async status => { const promise = menu.choose(status); update(); await promise; update(); }} />`}
    </section>
  `;
}

function ProjectEditDialog({ workspace, project, layers, onClose, onUpdated }) {
  const request = useContext(RequestContext);
  const initial = project.name_zh ?? '';
  const [nameZh, setNameZh] = useState(initial), [pending, setPending] = useState(false),
    [error, setError] = useState(null);
  const [name, setName] = useState(project.name);
  const [key, setKey] = useState(project.key);
  const [isPublic, setPublic] = useState(project.public);
  const fields = { key, name, nameZh, public: isPublic };
  const changed = projectEditChanged(fields, project);
  return html`<${Dialog} title="編輯專案" layers=${layers} close=${onClose}
    dirty=${() => changed} blocked=${() => pending}>
    <form onSubmit=${async e => {
      e.preventDefault();
      if (pending || !changed) return;
      setPending(true); setError(null);
      const result = await request(`/api/workspaces/${encodeURIComponent(workspace)}/projects/${encodeURIComponent(project.key)}`,
        { method: 'PATCH', body: JSON.stringify(projectEditBody(fields, project)) });
      setPending(false);
      if (result.aborted) return;
      if (result.ok) { onUpdated(result.data); onClose(); }
      else setError(result.error);
    }}>
      <fieldset disabled=${pending} class="formgrid">
        <div>
          <label>Key<input value=${key} aria-describedby=${projectKeyError(error) ? 'project-key-hint project-key-error' : 'project-key-hint'}
            aria-invalid=${projectKeyError(error) || undefined} onInput=${e => setKey(e.target.value)} /></label>
          <small id="project-key-hint">改 key 後舊編號仍可查詢，新編號會使用新 key</small>
          ${projectKeyError(error) && html`<p id="project-key-error" role="alert">${errorText(error)}</p>`}
        </div>
        <label>英文名稱<input value=${name} onInput=${e => setName(e.target.value)} /></label>
        <div>
          <label>中文名稱<input value=${nameZh} aria-describedby="project-name-hint"
            onInput=${e => setNameZh(e.target.value)} /></label>
          <small id="project-name-hint">去除頭尾空白後為 1–100 字，留空則清除</small>
        </div>
        <div class="wide">
          <label class="check"><input type="checkbox" checked=${isPublic} aria-describedby="project-public-hint"
            onChange=${e => setPublic(e.target.checked)} />公開瀏覽</label>
          <small id="project-public-hint">任何人不用登入就能看到這個專案的票券、描述與留言</small>
        </div>
        <${ErrorMessage} error=${projectKeyError(error) ? null : error} />
        <div class="actions">
          <button type="submit" disabled=${pending || !changed}>${pending ? '儲存中…' : '儲存'}</button>
          <button type="button" onClick=${() => layers.escape()}>取消</button>
        </div>
      </fieldset>
    </form>
  <//>`;
}

function Workspace({ workspace, workspaces, project = '', reference, tab, document: documentID, onWorkspaceCreated, readOnly, currentPath }) {
  const scope = useMemo(() => createRequestScope({request:api}), []);
  const request = scope.request;
  useLayoutEffect(() => () => scope.abort(), [scope]);
  const [projects, setProjects] = useState(null),
    [labels, setLabels] = useState([]),
    [error, setError] = useState(null);
  const [newWorkspace, setNewWorkspace] = useState(false),
    [newProject, setNewProject] = useState(false),
    [newIssue, setNewIssue] = useState(false),
    [revision, setRevision] = useState(0);
  const [loggingOut, setLoggingOut] = useState(false);
  const [searchOpen, setSearchOpen] = useState(false);
  const [editingProject, setEditingProject] = useState(null);
  const layers = useMemo(() => createLayers({ confirm: confirmDiscard }), []);
  const actions = useMemo(() => ({}), []);
  const canLeave = target => guardWorkspace({current:workspace.key,target,
    createDirty:layers.dirty(),detail:actions.detail,comment:actions.detail?.commentDraft,
    confirm:confirmDiscard});
  actions.create = () => { if (!readOnly && projects) setNewIssue(true); };
  useLayoutEffect(() => {
    const keydown = event => {
      const action = shortcut(event, readOnly);
      if (!action) return;
      if (action === 'escape') { event.preventDefault(); layers.escape(); }
      else if (action === 'search') {
        event.preventDefault();
        const input = document.querySelector('[data-search-input]');
        if (input) input.focus(); else setSearchOpen(true);
      } else if (!layers.top()?.dialog) {
        if (action === 'create') { event.preventDefault(); actions.create(); }
        if (action === 'status') { event.preventDefault(); actions.status?.(); }
      }
    };
    window.addEventListener('keydown', keydown);
    return () => window.removeEventListener('keydown', keydown);
  }, [layers, actions, readOnly]);

  async function load() {
    const [p, l] = await Promise.all([
      request(`/api/workspaces/${encodeURIComponent(workspace.key)}/projects`),
      request(`/api/workspaces/${encodeURIComponent(workspace.key)}/labels`)
    ]);
    if (p.aborted || l.aborted) return;
    if (p.ok && l.ok) {
      setProjects(p.data);
      setLabels(l.data);
      setError(null);
    } else setError(p.error || l.error);
  }

  useEffect(() => {
    remembered(workspace.key);
    load();
  }, []);

  async function logout() {
    setLoggingOut(true);
    const result = await api('/auth/logout', { method: 'POST' });
    if (result.ok) { scope.abort(); window.location.assign('/login'); }
    else {
      setError(result.error);
      setLoggingOut(false);
    }
  }

  const currentProject = project && projects?.find(p => p.key === project);
  const unknown = projects && project && !projects.some(p => p.key === project);
  useEffect(() => {
    if (readOnlyRedirect(readOnly, { workspace: workspace.key, project }, workspaces, projects)) window.location.assign(loginPath(location));
  }, [readOnly, project, projects, currentPath]);
  return html`
    <${RequestContext.Provider} value=${request}>
    <header>
      <div class="identity">
      <div class="brand">LITE LINEAR</div>
      <h1>${workspace.name} <code>${workspace.key}</code></h1>
      </div>
      <nav class="toolbar" aria-label="工作空間與專案">
        <label>
          Workspace
          <select
            aria-label="Workspace" value=${workspace.key}
            onChange=${e => {
              const target = e.target.value;
              if (canLeave(target)) navigate(workspacePath(target));
              else e.target.value = workspace.key;
            }}
          >
            ${workspaces.map(w => html`<option value=${w.key}>${w.name} (${w.key})</option>`)}
          </select>
        </label>
        ${!readOnly && html`<button onClick=${() => { if (canLeave()) setNewWorkspace(true); }}>建立 Workspace</button>`}
        <label>
          專案
          <select
            aria-label="專案" value=${project}
            onChange=${e => navigate(workspacePath(workspace.key, e.target.value))}
          >
            <option value="">全部專案</option>
            ${(projects || []).map(p => html`<option value=${p.key}>${projectLabel(p)}</option>`)}
          </select>
        </label>
        ${!readOnly && html`<button onClick=${() => setNewProject(true)}>建立專案</button>`}
        <button class="search-trigger" onClick=${() => setSearchOpen(true)}>搜尋 <kbd>⌘ / Ctrl K</kbd></button>
        ${!readOnly && html`<button class="primary" disabled=${newIssue || !projects}
          onClick=${() => setNewIssue(true)}>建立票券</button>
        <button class="logout" disabled=${loggingOut} onClick=${logout}>登出</button>`}
        ${readOnly && html`<span class="badge">唯讀瀏覽</span><a href=${loginPath(location)}>登入</a>`}
      </nav>
    </header>
    <main>
      <${ErrorMessage} error=${error} />
      ${error && !projects && html`<button onClick=${load}>重試</button>`}
      ${reference ? html`<${IssueDetail} key=${reference} workspace=${workspace.key} reference=${reference}
        labels=${labels} onLabelCreated=${label => setLabels([...labels,label])}
        layers=${layers} actions=${actions} readOnly=${readOnly} />`
        : documentID ? html`<${DocumentReading} key=${documentID} workspace=${workspace.key} id=${documentID} layers=${layers} />`
        : projects === null
        ? !error && html`<p role="status">載入中…</p>`
        : unknown
          ? !readOnly && html`
            <p role="alert">找不到專案 ${project}</p>
            <a
              href=${workspacePath(workspace.key)}
              onClick=${e => {
                e.preventDefault();
                navigate(workspacePath(workspace.key));
              }}
            >返回全部專案</a>
          `
          : html`
            <div class="listhead">
              <div>
                <h2>${project ? projectLabel(currentProject) : '全部票券'}
                  ${project && currentProject.public && html`<span class="badge">公開</span>`}</h2>
                ${!readOnly && project && html`<button onClick=${() => setEditingProject(currentProject)}>編輯專案</button>`}
                ${!project && html`<span class="muted">跨專案檢視</span>`}
              </div>
              ${!readOnly && tab !== 'documents' && html`<${LabelForm} workspace=${workspace.key} onCreated=${label => setLabels([...labels,label])} />`}
            </div>
            ${project && html`<nav class="project-tabs" aria-label="專案內容">
              <a href=${workspacePath(workspace.key, project)} aria-current=${tab !== 'documents' ? 'page' : undefined}
                onClick=${e => { e.preventDefault(); navigate(workspacePath(workspace.key, project)); }}>票券</a>
              ${!readOnly && html`<a href=${documentsPath(workspace.key, project)} aria-current=${tab === 'documents' ? 'page' : undefined}
                onClick=${e => { e.preventDefault(); navigate(documentsPath(workspace.key, project)); }}>文件</a>`}
            </nav>`}
            ${tab === 'documents' ? html`<${DocumentList} key=${project} workspace=${workspace.key} project=${project} layers=${layers} />`
            : html`<${IssueList}
              workspace=${workspace.key} project=${project}
              labels=${labels} revision=${revision} layers=${layers} actions=${actions} readOnly=${readOnly}
            />`}
          `}
    </main>
    <footer class="app-footer"><span>LITE LINEAR</span><span><kbd>⌘ / Ctrl K</kbd> 搜尋 ${!readOnly && html`<kbd>c</kbd> 建立票券 <kbd>s</kbd> 變更狀態 `}<kbd>Esc</kbd> 關閉</span></footer>
    ${newWorkspace && html`<${ResourceForm} kind="Workspace" resource=${workspaceResource}
      layers=${layers} onClose=${() => setNewWorkspace(false)}
      onCreated=${w => { setNewWorkspace(false); onWorkspaceCreated(w); }} />`}
    ${newProject && html`<${ResourceForm}
      kind="專案"
      resource=${{
        path: `/api/workspaces/${encodeURIComponent(workspace.key)}/projects`,
        body: projectBody,
        keyHint: '例如 WEB，使用大寫英文字母',
        showNameZh: true
      }}
      layers=${layers} onClose=${() => setNewProject(false)}
      onCreated=${p => {
        setProjects([...(projects || []), p]);
        setNewProject(false);
        navigate(workspacePath(workspace.key, p.key));
      }} />`}
    ${newIssue && html`<${IssueForm}
      workspace=${workspace.key} project=${project} projects=${projects || []} labels=${labels}
      layers=${layers} onClose=${() => setNewIssue(false)}
      onCreated=${() => { setNewIssue(false); setRevision(v => v + 1); }} />`}
    ${searchOpen && html`<${SearchDialog} workspace=${workspace} layers=${layers}
      request=${request} navigate=${navigate} close=${() => setSearchOpen(false)} />`}
    ${editingProject && html`<${ProjectEditDialog} workspace=${workspace.key} project=${editingProject}
      layers=${layers} onClose=${() => setEditingProject(null)}
      onUpdated=${updated => {
        setProjects(current => replaceProject(current, updated));
        if (updated.key !== editingProject.key) {
          navigate(tab === 'documents' ? documentsPath(workspace.key, updated.key) : workspacePath(workspace.key, updated.key));
        }
      }} />`}
    <//>
  `;
}

function App() {
  const [path, setPath] = useState(location.pathname + location.search),
    [workspaces, setWorkspaces] = useState(null),
    [readOnly, setReadOnly] = useState(false),
    [error, setError] = useState(null);
  const route = parseRoute(path.split('?')[0]);

  useEffect(() => {
    const pop = () => setPath(location.pathname + location.search);
    window.addEventListener('popstate', pop);
    return () => window.removeEventListener('popstate', pop);
  }, []);

  async function load() {
    const result = await api('/api/workspaces');
    if (result.ok) {
      setReadOnly(result.read_only === true);
      setWorkspaces(result.data);
      setError(null);
    } else setError(result.error);
  }

  useEffect(() => {
    if (route.type !== 'login' && route.type !== 'not-found') load();
  }, [route.type === 'login']);

  useEffect(() => {
    if (route.type === 'home' && workspaces?.length) {
      const chosen = chooseWorkspace(workspaces, remembered());
      navigate(workspacePath(chosen.key), true);
    }
  }, [path, workspaces]);

  useEffect(() => {
    if (workspaces && readOnlyRedirect(readOnly, route, workspaces)) window.location.assign(loginPath(location));
  }, [path, workspaces, readOnly]);

  if (route.type === 'login') return html`<${Login} />`;
  if (route.type === 'not-found') {
    return html`
      <main>
        <h1>找不到頁面</h1>
        <a href="/">回首頁</a>
      </main>
    `;
  }
  if (!workspaces) {
    return html`
      <main>
        ${error
          ? html`
            <${ErrorMessage} error=${error} />
            <button onClick=${load}>重試</button>
          `
          : html`<p role="status">載入中…</p>`}
      </main>
    `;
  }
  const workspaceCreated = w => {
    setWorkspaces([...workspaces, w]);
    navigate(workspacePath(w.key));
  };
  if (!workspaces.length) {
    return html`
      <main>
        <h1>開始你的第一個 Workspace</h1>
        <${ResourceForm} kind="Workspace" resource=${workspaceResource} onCreated=${workspaceCreated} />
      </main>
    `;
  }
  const workspace = workspaces.find(w => w.key === route.workspace);
  if (route.type === 'home') return html`<main>載入中…</main>`;
  if (!workspace) {
    if (readOnly) return html`<main>載入中…</main>`;
    return html`
      <main>
        <h1>找不到 Workspace</h1>
        <nav class="workspace-links">
          ${workspaces.map(w => html`
            <a
              href=${workspacePath(w.key)}
              onClick=${e => {
                e.preventDefault();
                navigate(workspacePath(w.key));
              }}
            >${w.name} (${w.key})</a>
          `)}
        </nav>
      </main>
    `;
  }
  return html`
    <${Workspace}
      key=${workspace.key} workspace=${workspace} workspaces=${workspaces} readOnly=${readOnly} currentPath=${path}
      project=${route.project} reference=${route.ref} tab=${route.tab} document=${route.document} onWorkspaceCreated=${workspaceCreated}
    />
  `;
}

render(html`<${App} />`, document.getElementById('app'));
