import { h } from 'preact';
import { useLayoutEffect, useMemo, useRef, useState } from 'preact/hooks';
import htm from 'htm';
import { statuses } from './issues.js';
import { createSearch } from './search.js';
import { issuePath } from './routes.js';
import { errorText } from './errors.js';

const html = htm.bind(h);

export function restoreFocus(previous, fallback) {
  const target = previous?.isConnected ? previous : fallback || document.querySelector('main h1, header h1');
  if (target) { if (!target.matches('a,button,input,select,textarea,[tabindex]')) target.tabIndex = -1; target.focus(); }
}

export function Dialog({ title, layers, close, dirty, blocked, initialFocus, focusFallback, children }) {
  const root = useRef(null), latest = useRef(null), layer = useRef(null);
  latest.current = { close, dirty, blocked, focusFallback };
  useLayoutEffect(() => {
    const previous = document.activeElement;
    layer.current = {
      dialog: true,
      close: () => latest.current.close(),
      dirty: () => latest.current.dirty?.(),
      blocked: () => latest.current.blocked?.()
    };
    layers.push(layer.current);
    (root.current.querySelector(initialFocus || 'input,select,textarea,button') || root.current).focus();
    return () => {
      layers.remove(layer.current);
      // Wait until moved cards and removed rows have finished updating the DOM.
      queueMicrotask(() => restoreFocus(previous, latest.current.focusFallback?.()));
    };
  }, []);
  return html`<div class="dialog-backdrop">
    <section ref=${root} class="panel dialog" role="dialog" aria-modal="true" aria-label=${title}
      tabIndex="-1" onKeyDown=${e => {
        if (e.key !== 'Tab' || layers.top() !== layer.current) return;
        const fields = [...root.current.querySelectorAll('a[href],button,input,select,textarea,[tabindex]')]
          .filter(el => !el.disabled && !el.closest('fieldset[disabled]') && el.tabIndex >= 0);
        const first = fields[0], last = fields.at(-1);
        if (!first) { e.preventDefault(); root.current.focus(); }
        else if (e.shiftKey && (document.activeElement === first || !fields.includes(document.activeElement))) {
          e.preventDefault(); last.focus();
        } else if (!e.shiftKey && (document.activeElement === last || !fields.includes(document.activeElement))) {
          e.preventDefault(); first.focus();
        }
      }}>
      <div class="dialog-header"><h2>${title}</h2><div class="dialog-close"><kbd>ESC</kbd>
        <button type="button" aria-label="關閉對話框" disabled=${blocked?.()} onClick=${() => layers.escape()}>×</button>
      </div></div><div class="dialog-body">${children}</div>
    </section>
  </div>`;
}

export function StatusDialog({ issue, layers, pending, error, conflict, reload, choose, close, focusIssue }) {
  return html`<${Dialog} title="變更狀態" layers=${layers} close=${close}
    focusFallback=${focusIssue ? () => document.querySelector(`[data-issue-id="${CSS.escape(issue.id)}"] button`) : undefined}
    initialFocus="[aria-current=true]">
    <p>${issue.identifier} ${issue.title}</p>
    <div class="status-options">${Object.entries(statuses).map(([key, label]) => html`
      <button type="button" aria-current=${key === issue.status ? 'true' : undefined}
        disabled=${pending} onClick=${() => choose(key)}>
        ${label}${key === issue.status ? '（目前狀態）' : ''}
      </button>`)}</div>
    ${pending && html`<p role="status">更新中…</p>`}
    ${error && html`<p role="alert" class="error">${errorText(error)}</p>`}
    ${conflict && html`<button disabled=${pending} onClick=${reload}>重新載入</button>`}
    <button type="button" onClick=${() => layers.escape()}>關閉</button>
  <//>`;
}

export function SearchDialog({ workspace, layers, request, navigate, close }) {
  const [, redraw] = useState(0);
  const search = useMemo(() => createSearch({ workspace: workspace.key, request,
    setTimeout: window.setTimeout.bind(window), clearTimeout: window.clearTimeout.bind(window),
    changed: () => redraw(v => v + 1) }), [workspace.key]);
  useLayoutEffect(() => () => search.dispose(), [search]);
  const open = path => { close(); navigate(path); };
  return html`<${Dialog} title="搜尋票券" layers=${layers} close=${close} initialFocus="input">
    <p>搜尋範圍：${workspace.name} (${workspace.key})</p>
    <label>搜尋文字<input data-search-input role="combobox" aria-autocomplete="list"
      aria-controls="search-results" aria-expanded="true"
      aria-activedescendant=${search.active >= 0 ? `search-result-${search.active}` : undefined}
      value=${search.text} onInput=${e => search.input(e.target.value)}
      onKeyDown=${e => {
        if (e.isComposing || e.keyCode === 229) return;
        if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
          e.preventDefault(); search.move(e.key === 'ArrowDown' ? 1 : -1);
        } else if (e.key === 'Enter' && search.path()) { e.preventDefault(); open(search.path()); }
      }} /></label>
    <div aria-live="polite">
      ${!search.text.trim() && html`<p>輸入文字以搜尋目前 Workspace 的票券</p>`}
      ${search.loading && html`<p role="status">搜尋中…</p>`}
      ${search.error && html`<p role="alert" class="error">${errorText(search.error)}</p>`}
      ${search.text.trim() && !search.loading && !search.error && !search.rows.length && html`<p>沒有符合條件的票券</p>`}
    </div>
    <ul id="search-results" role="listbox" aria-label="搜尋結果">
      ${search.rows.map((issue, index) => html`<li role="option" id=${`search-result-${index}`}
        aria-selected=${search.active === index} key=${issue.id}>
        <a href=${issuePath(workspace.key, issue.identifier)}
          onClick=${e => {
            if (e.button || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
            e.preventDefault(); search.active = index; open(search.path());
          }}>${issue.identifier} ${issue.title} · ${issue.project_key}</a>
      </li>`)}
    </ul>
    <button type="button" onClick=${() => layers.escape()}>關閉搜尋</button>
  <//>`;
}
