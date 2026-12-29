export function createStatusMenu({ workspace, list, request, readOnly = false }) {
  return {
    issue: null, pending: false, error: null, conflict: false, dragging: false,
    open(issue) {
      if (readOnly || this.pending) return;
      this.issue = issue; this.error = null; this.conflict = false;
    },
    close() { this.issue = null; },
    // Board drag-drop: same PATCH path as the dialog, but the dialog stays hidden
    // (dragging) until the request ends; a failure leaves issue set so it shows the error.
    async move(issue, status) {
      if (readOnly || this.pending) return;
      this.open(issue); this.dragging = true;
      try { return await this.choose(status); } finally { this.dragging = false; }
    },
    async choose(status) {
      if (readOnly || this.pending || !this.issue) return;
      const row = this.issue;
      if (row.status === status) { this.close(); return; }
      const generation = list.generation;
      this.pending = true; this.error = null; this.conflict = false;
      try {
        const result = await request(
          `/api/workspaces/${encodeURIComponent(workspace)}/issues/${encodeURIComponent(row.id)}`,
          { method: 'PATCH', body: JSON.stringify({ version: row.version, status }) }
        );
        if (generation !== list.generation) { this.close(); return result; }
        if (result.ok) {
          list.sequence++;
          list.rows = list.rows.flatMap(i => i.id !== row.id ? [i]
            : list.filters.status && list.filters.status !== result.data.status ? [] : [result.data]);
          this.close();
        } else {
          this.error = result.error;
          this.conflict = result.error?.code === 'VERSION_CONFLICT';
        }
        return result;
      } catch {
        if (generation === list.generation) this.error = { code: 'NETWORK_ERROR', message: '連線失敗，請重試' };
      } finally { this.pending = false; }
    }
  };
}
