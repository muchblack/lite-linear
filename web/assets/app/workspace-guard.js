import { textDraftDirty } from './layers.js';

export function guardWorkspace({ current, target, createDirty, detail, comment = '', confirm }) {
  if (target === current) return false;
  const dirty = createDirty || (detail && (textDraftDirty(detail) || Object.keys(detail.attempt).length)) || comment.trim();
  return !dirty || confirm('放棄未儲存的變更？');
}
