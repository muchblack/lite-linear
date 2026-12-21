export const statuses = {
  backlog: '待規劃',
  todo: '待處理',
  in_progress: '進行中',
  paused: '暫停',
  done: '已完成',
  canceled: '已取消'
};
export const priorities = { 0: '未指定', 1: '緊急', 2: '高', 3: '中', 4: '低' };

export function activityValue(field, value) {
  return field === 'status' && typeof value === 'string' && Object.hasOwn(statuses, value)
    ? statuses[value] : JSON.stringify(value);
}

export function boardColumns(list) {
  // Unknown server statuses stay in the list but are ignored by the fixed board.
  return { columns: Object.entries(statuses).map(([key, label]) => ({
    key, label, rows: list.rows.filter(row => row.status === key)
  })), hasMore: list.hasMore };
}

export function issueQuery(filters, cursor) {
  const query = new URLSearchParams();
  for (const key of ['project_key', 'status', 'priority', 'label']) {
    if (filters[key] !== '' && filters[key] != null) query.set(key, filters[key]);
  }
  if (filters.include_archived) query.set('include_archived', 'true');
  if (cursor != null) query.set('cursor', cursor);
  return query.toString();
}

export function createList({ resource = 'issues', workspace, request } = {}) {
  return {
    rows: [],
    cursor: null,
    hasMore: false,
    filters: {},
    generation: 0,
    pages: 0, sequence: 0, pending: false,
    reset(filters) {
      this.filters = filters;
      this.rows = [];
      this.cursor = null;
      this.hasMore = false;
      this.pages = 0;
      this.pending = false;
      this.sequence++;
      return ++this.generation;
    },
    beginLoad() {
      this.pending = true;
      this.sequence++;
      return this.generation;
    },
    finishLoad(generation) {
      if (generation === this.generation) this.pending = false;
    },
    accept(page, append = false, generation = this.generation) {
      if (generation !== this.generation) return;
      this.rows = [
        ...new Map(
          [...(append ? this.rows : []), ...page.data].map(row => [row.id, row])
        ).values()
      ];
      this.cursor = page.next_cursor;
      this.hasMore = this.cursor != null;
      this.pages = append ? this.pages + 1 : 1;
      this.sequence++;
    },
    async poll(options = { workspace, request }) {
      if (this.pending) return;
      const sequence = this.sequence, pages = Math.max(1, this.pages);
      const filters = { ...this.filters };
      const rows = [];
      let cursor = null, loaded = 0;
      try {
        for (; loaded < pages;) {
          const result = await options.request(`/api/workspaces/${encodeURIComponent(options.workspace)}/${resource}?` + issueQuery(filters, cursor));
          if (!result.ok || sequence !== this.sequence) return;
          rows.push(...result.data);
          cursor = result.next_cursor;
          loaded++;
          if (cursor == null) break;
        }
        this.rows = [...new Map(rows.map(row => [row.id, row])).values()];
        this.cursor = cursor;
        this.hasMore = cursor != null;
        this.pages = loaded;
        if ('error' in this) this.error = null;
        return true;
      } catch {}
    }
  };
}
