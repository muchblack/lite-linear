export function createLayers({ confirm }) {
  const stack = [];
  return {
    push(layer) { stack.push(layer); },
    remove(layer) { const index = stack.indexOf(layer); if (index >= 0) stack.splice(index, 1); },
    top() { return stack.at(-1); },
    dirty() { return stack.some(layer => layer.dirty?.()); },
    escape() {
      const layer = this.top();
      if (!layer || layer.blocked?.()) return false;
      if (layer.dirty?.() && !confirm('放棄未儲存的變更？')) return false;
      this.remove(layer); layer.close(); return true;
    }
  };
}

export function textDraftDirty(detail) {
  return !!detail.draft && ['title', 'description'].some(key => detail.draft[key] !== detail.issue[key]);
}
