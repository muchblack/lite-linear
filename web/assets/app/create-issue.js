export function createIssueForm({ uuid, request }) {
  return {
    isOpen: false,
    pending: false,
    error: null,
    fields: {},
    requestID: null,
    defaults: null,
    get dirty() {
      return JSON.stringify({ ...this.fields, priority: Number(this.fields.priority) }) !== this.defaults;
    },
    open(project = '') {
      this.requestID = uuid();
      this.isOpen = true;
      this.error = null;
      this.fields = {
        project_key: project,
        title: '',
        description: '',
        status: 'todo',
        priority: 0,
        estimate_hours: '',
        label_ids: []
      };
      this.defaults = JSON.stringify(this.fields);
    },
    cancel() {
      if (!this.pending) this.isOpen = false;
    },
    async submit() {
      if (this.pending) return;
      this.pending = true;
      this.error = null;
      const payload = {
        ...this.fields,
        priority: Number(this.fields.priority),
        label_ids: this.fields.label_ids.map(String),
        request_id: this.requestID
      };
      if (!payload.description) delete payload.description;
      if (payload.estimate_hours === '') delete payload.estimate_hours;
      else payload.estimate_hours = Number(payload.estimate_hours);
      try {
        const result = await request(payload);
        if (result.ok) this.isOpen = false;
        else this.error = result.error;
        return result;
      } catch {
        this.error = { code: 'NETWORK_ERROR', message: '連線失敗，請重試' };
        return { ok: false, error: this.error };
      } finally {
        this.pending = false;
      }
    }
  };
}
