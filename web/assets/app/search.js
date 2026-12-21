import { issuePath } from './routes.js';

export function createSearch({ workspace, request, setTimeout, clearTimeout, changed = () => {} }) {
  let generation = 0, timer, controller;
  return {
    text: '', rows: [], active: -1, loading: false, error: null,
    input(text) {
      const current = ++generation;
      clearTimeout(timer); controller?.abort();
      this.text = text; this.rows = []; this.active = -1; this.error = null; this.loading = false;
      if (text.trim()) timer = setTimeout(async () => {
        controller = new AbortController();
        this.loading = true; changed();
        const query = new URLSearchParams({ query: text.trim(), limit: '20' });
        let result;
        try {
          result = await request(`/api/workspaces/${encodeURIComponent(workspace)}/issues?${query}`,
            { signal: controller.signal });
        } catch { result = { ok: false, error: { code: 'NETWORK_ERROR', message: '連線失敗，請重試' } }; }
        if (current !== generation) return;
        this.loading = false;
        if (result.ok) { this.rows = result.data; this.active = this.rows.length ? 0 : -1; }
        else this.error = result.error;
        changed();
      }, 250);
      changed();
    },
    // Arrow navigation wraps at either end.
    move(delta) {
      this.active = this.rows.length ? (this.active + delta + this.rows.length) % this.rows.length : -1;
      changed();
    },
    path() { return this.rows[this.active] ? issuePath(workspace, this.rows[this.active].identifier) : null; },
    dispose() { ++generation; clearTimeout(timer); controller?.abort(); }
  };
}
