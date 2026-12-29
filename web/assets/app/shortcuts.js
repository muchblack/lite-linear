export function shortcut(event, readOnly = false) {
  if (event.isComposing || event.keyCode === 229) return null;
  const key = event.key?.toLowerCase();
  if (key === 'escape') return 'escape';
  if (key === 'k' && (event.metaKey || event.ctrlKey)) return 'search';
  if (readOnly) return null;
  if (event.metaKey || event.ctrlKey || event.altKey) return null;
  const target = event.target;
  if (/^(INPUT|TEXTAREA|SELECT)$/i.test(target?.tagName) || target?.isContentEditable ||
      target?.closest?.('input,textarea,select,[contenteditable]')) return null;
  return key === 'c' ? 'create' : key === 's' ? 'status' : null;
}
