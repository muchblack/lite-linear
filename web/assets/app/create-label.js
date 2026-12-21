export function createLabelForm({ request }) {
  return {
    name: '', color: '', pending: false, error: null,
    async submit() {
      if (this.pending) return;
      this.pending = true;
      this.error = null;
      try {
        const body = { name: this.name };
        if (this.color.trim()) body.color = this.color.trim();
        const result = await request(body);
        if (!result.ok) this.error = result.error;
        return result;
      } catch {
        this.error = { code: 'NETWORK_ERROR', message: '連線失敗，請重試' };
        return { ok: false, error: this.error };
      } finally { this.pending = false; }
    }
  };
}
