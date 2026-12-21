import { workspacePath } from './routes.js';
import { createList } from './issues.js';

export function documentsPath(workspace, project) {
  return workspacePath(workspace, project) + '/documents';
}

export function documentPath(workspace, id) {
  return workspacePath(workspace) + '/documents/' + encodeURIComponent(id);
}

export function createDocumentHistory({ workspace, id, request }) {
  const path = `/api/workspaces/${encodeURIComponent(workspace)}/documents/${encodeURIComponent(id)}/revisions`;
  return {
    list: createList(), loaded: false, error: null,
    selected: null, selectedPending: false, selectedError: null, selection: 0,
    get pending() { return this.list.pending; },
    async load(append = false) {
      const list = this.list;
      if (list.pending) return;
      const generation = list.beginLoad();
      try {
        const query = append ? '?' + new URLSearchParams({ cursor: list.cursor }) : '';
        const result = await request(path + query);
        if (generation !== list.generation || result.aborted) return;
        this.error = result.ok ? null : result.error;
        if (result.ok) list.accept({ ...result, data: result.data.map(row => ({ ...row, id: String(row.version) })) }, append, generation);
      } catch {
        if (generation === list.generation) this.error = { code: 'NETWORK_ERROR' };
      } finally { list.finishLoad(generation); }
    },
    open() { this.loaded = true; this.list.reset({}); return this.load(); },
    refresh() { return this.open(); },
    more() { if (this.list.hasMore) return this.load(true); },
    async show(version) {
      const selection = ++this.selection;
      this.selectedPending = true;
      try {
        const result = await request(path + '/' + encodeURIComponent(version));
        if (selection !== this.selection || result.aborted) return;
        this.selectedError = result.ok ? null : result.error;
        if (result.ok) this.selected = result.data;
      } catch {
        if (selection === this.selection) this.selectedError = { code: 'NETWORK_ERROR' };
      } finally { if (selection === this.selection) this.selectedPending = false; }
    },
    close() { this.selection++; this.selected = null; this.selectedPending = false; this.selectedError = null; },
    reset() { this.list.reset({}); this.close(); }
  };
}

export function createDocumentDetail({ workspace, id, request }) {
  const path = `/api/workspaces/${encodeURIComponent(workspace)}/documents/${encodeURIComponent(id)}`;
  return {
    doc: null, draft: null, pending: false, error: null, conflict: false, remoteUpdated: false, sequence: 0,
    get dirty() { return !!this.draft && (this.draft.title !== this.doc.title || this.draft.body !== this.doc.body); },
    async poll(history) {
      if (!this.doc || this.pending) return;
      const sequence = this.sequence;
      try {
        const result = await request(path);
        if (result.aborted || !result.ok || sequence !== this.sequence || result.data.version === this.doc.version) return;
        if (this.draft) { this.remoteUpdated = true; return; }
        this.doc = result.data;
        if (history?.loaded) await history.refresh();
        return true;
      } catch {}
    },
    edit() {
      this.sequence++;
      if (!this.pending) this.draft = { title: this.doc.title, body: this.doc.body };
    },
    cancel() { this.sequence++; if (!this.pending) { this.draft = null; this.remoteUpdated = false; } },
    setDraft(field, value) { this.sequence++; this.draft[field] = value; },
    async send(fields, options = {}) {
      this.sequence++;
      if (this.pending) return;
      this.pending = true;
      try {
        const result = await request(path, fields === undefined ? options : { method: 'PATCH', body: JSON.stringify({ version: this.doc.version, ...fields }) });
        if (result.aborted) return result;
        this.error = result.ok ? null : result.error;
        this.conflict = !result.ok && result.error?.code === 'VERSION_CONFLICT';
        if (result.ok) {
          this.doc = result.data;
          this.remoteUpdated = false;
          if (fields && !('archived' in fields)) this.draft = null;
        }
        return result;
      } catch {
        this.error = { code: 'NETWORK_ERROR' };
        return { ok: false, error: this.error };
      } finally { this.pending = false; }
    },
    load(options) { return this.send(undefined, options); },
    reload() { return this.send(); },
    save() { return this.send({ ...this.draft }); },
    setArchived(archived) { return this.send({ archived }); }
  };
}

export function createDocumentList({ workspace, project, request }) {
  const list = createList({ resource: 'documents', workspace, request });
  list.reset({ project_key: project });
  list.error = null;
  list.setIncludeArchived = function(flag) {
    this.reset(flag ? { project_key: project, include_archived: true } : { project_key: project });
    return this.load();
  };
  list.load = async function(append = false) {
    if (this.pending) return;
    const generation = this.beginLoad();
    this.error = null;
    const query = new URLSearchParams(this.filters);
    if (append && this.cursor != null) query.set('cursor', this.cursor);
    try {
      const result = await request(`/api/workspaces/${encodeURIComponent(workspace)}/documents?` + query);
      if (generation !== this.generation || result.aborted) return;
      if (result.ok) this.accept(result, append, generation);
      else this.error = result.error;
    } catch {
      if (generation === this.generation) this.error = { code: 'NETWORK_ERROR' };
    } finally {
      this.finishLoad(generation);
    }
  };
  return list;
}

export function createDocumentForm({ uuid, request }) {
  return {
    fields: {}, requestID: null, isOpen: false, pending: false, error: null,
    get dirty() { return this.fields.title !== '' || this.fields.body !== ''; },
    open(project) {
      this.fields = { project_key: project, title: '', body: '' };
      this.requestID = uuid();
      this.isOpen = true;
      this.error = null;
    },
    async submit() {
      if (this.pending) return;
      this.pending = true;
      this.error = null;
      try {
        const result = await request({ ...this.fields, request_id: this.requestID });
        if (result.aborted) return result;
        if (result.ok) this.isOpen = false;
        else this.error = result.error;
        return result;
      } catch {
        this.error = { code: 'NETWORK_ERROR' };
        return { ok: false, error: this.error };
      } finally {
        this.pending = false;
      }
    }
  };
}
