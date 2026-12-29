import { createList } from './issues.js';

export function issueInputValue(target) {
  return target.validity?.badInput ? undefined : target.value;
}

export function issueTimeValue(field, value) {
  if (value === '') return null;
  return field.endsWith('_hours') || field.startsWith('tokens_') ? Number(value) : value;
}

export function createDetail({ workspace, ref, request, readOnly = false }) {
  const base = `/api/workspaces/${encodeURIComponent(workspace)}`;
  const path = `${base}/issues/${encodeURIComponent(ref)}`;
  return {
    readOnly, issue: null, draft: null, attempt: {}, pending: false, error: null, conflict: false,
    comments: createList(), activity: createList(), activityLoaded: false, pagePending: null,
    remoteUpdated: false, sequence: 0,
    accept(issue) {
      this.issue = issue;
      this.remoteUpdated = false;
      this.comments.reset({});
      this.comments.accept({ data: issue.comments, next_cursor: issue.comments_next_cursor });
      this.activity.reset({});
      this.activityLoaded = false;
    },
    async refresh(issue, pollSequence = null) {
      const comments = {
        data: [...this.comments.rows, ...issue.comments],
        next_cursor: this.comments.rows.length >= issue.comments.length
          ? this.comments.cursor : issue.comments_next_cursor
      };
      const activity = { data: this.activity.rows, next_cursor: this.activity.cursor };
      const activityLoaded = this.activityLoaded;
      this.accept(issue);
      this.comments.accept(comments);
      if (!readOnly && activityLoaded) {
        this.activityLoaded = true;
        this.activity.accept(activity);
        const result = await this.send(`${path}/activity`);
        if (pollSequence !== null && pollSequence !== this.sequence) return;
        if (result.ok) this.activity.accept(result);
        else if (pollSequence === null) this.fail(result);
      }
    },
    async poll() {
      if (!this.issue || this.pending || this.pagePending) return;
      const sequence = this.sequence;
      const result = await this.send(path);
      if (!result.ok || sequence !== this.sequence) return;
      if (this.draft || Object.keys(this.attempt).length) {
        if (result.data.version !== this.issue.version) this.remoteUpdated = true;
      } else await this.refresh(result.data, sequence);
    },
    edit() { if (!readOnly) this.draft = { title: this.issue.title, description: this.issue.description }; },
    cancel() { if (!this.pending) this.draft = null; },
    async send(url, options) {
      try { return await request(url, options); }
      catch { return { ok: false, error: { code: 'NETWORK_ERROR', message: '連線失敗，請重試' } }; }
    },
    fail(result) {
      if (result.aborted) return;
      this.error = result.error;
      this.conflict = result.error?.code === 'VERSION_CONFLICT';
    },
    async reload() {
      if (this.pending) return;
      this.sequence++;
      this.pending = true;
      this.error = null;
      const result = await this.send(path);
      if (result.ok) { this.accept(result.data); this.conflict = false; }
      else this.fail(result);
      this.pending = false;
      return result;
    },
    async patch(fields) {
      if (readOnly || this.pending || !Object.keys(fields).length) return;
      this.sequence++;
      this.pending = true;
      this.error = null;
      this.conflict = false;
      const result = await this.send(path, {
        method: 'PATCH', body: JSON.stringify({ version: this.issue.version, ...fields })
      });
      if (result.ok) {
        await this.refresh(result.data);
        for (const key of Object.keys(fields)) delete this.attempt[key];
      }
      else this.fail(result);
      this.pending = false;
      return result;
    },
    async saveText() {
      if (readOnly || !this.draft) return;
      const fields = {};
      for (const key of ['title', 'description']) {
        if (this.draft[key] !== this.issue[key]) fields[key] = this.draft[key];
      }
      const result = await this.patch(fields);
      if (result?.ok) this.draft = null;
      return result;
    },
    async pick(kind, text) {
      const query = new URLSearchParams();
      if (kind === 'parent') query.set('project_key', this.issue.project_key);
      if (text.trim()) query.set('query', text.trim());
      const result = await this.send(`${base}/issues?${query}`);
      if (result.ok) result.data = result.data.filter(i => i.id !== this.issue.id);
      return result;
    },
    async mutate(url, method, body) {
      if (readOnly || this.pending) return;
      this.sequence++;
      this.pending = true;
      this.error = null;
      const result = await this.send(url, { method, body: JSON.stringify(body) });
      if (result.ok) {
        const fresh = await this.send(path);
        if (fresh.ok) { await this.refresh(fresh.data); this.conflict = false; }
        else this.fail(fresh);
      } else this.fail(result);
      this.pending = false;
      return result;
    },
    relation(kind, target, remove = false) {
      return this.mutate(`${base}/relations`, remove ? 'DELETE' : 'POST', {
        issue_id: kind === 'blocked_by' ? target : this.issue.id,
        related_issue_id: kind === 'blocked_by' ? this.issue.id : target,
        type: kind === 'blocked_by' ? 'blocks' : kind
      });
    },
    async comment(body) {
      const result = await this.mutate(`${path}/comments`, 'POST', { body });
      if (result?.ok) {
        this.comments.accept({ data: [result.data], next_cursor: this.comments.cursor }, true);
      }
      return result;
    },
    async more(kind) {
      if ((readOnly && kind !== 'comments') || this.pagePending || this.pending) return;
      this.sequence++;
      const list = this[kind];
      const generation = list.generation;
      const query = new URLSearchParams();
      if (list.cursor != null) query.set('cursor', list.cursor);
      this.pagePending = kind;
      this.error = null;
      const result = await this.send(`${path}/${kind}?${query}`);
      if (generation === list.generation) {
        if (result.ok) {
          list.accept(result, true, generation);
          if (kind === 'activity') this.activityLoaded = true;
        } else this.fail(result);
      }
      this.pagePending = null;
      return result;
    }
  };
}
