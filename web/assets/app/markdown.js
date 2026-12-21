import { Marked } from '../vendor/marked-18.3.0/marked.esm.js';
const escape = value => String(value).replace(/[&<>"']/g, c => ({
  '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;'
})[c]);

export function safeURL(value) {
  // Reject character references before the browser can decode a disguised scheme.
  if (/&(?:#|[a-z]+;)/i.test(value)) return false;
  const normalized = value.replace(/[\s\u0000-\u001f\u007f-\u009f]/g, '').toLowerCase();
  const scheme = /^([^/?#]*):/.exec(normalized);
  return !scheme || ['http', 'https', 'mailto'].includes(scheme[1]);
}
export const externalURL = value => /^(?:https?:|\/\/)/i.test(value.replace(/[\s\u0000-\u001f\u007f-\u009f]/g, ''));
function anchor(href, text) {
  if (!safeURL(href)) return text;
  return `<a href="${escape(href)}"${externalURL(href) ? ' target="_blank" rel="noopener noreferrer"' : ''}>${text}</a>`;
}
const parser = new Marked({ renderer: {
  html({ text }) { return escape(text); },
  link({ href, tokens }) { return anchor(href, this.parser.parseInline(tokens)); },
  image({ href, text }) { return anchor(href, escape(text || href)); }
} });
export function markdown(source) { return parser.parse(source); }
