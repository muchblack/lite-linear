import test from 'node:test';
import assert from 'node:assert/strict';
import { markdown, externalURL } from '../assets/app/markdown.js';

export const attacks = [
  '<script>alert(1)</script>', '<img src=x onerror=alert(1)>',
  '[x](javascript:alert(1))', '[x](JaVaScRiPt:alert(1))',
  '[x](java\tscript:alert(1))', '[x](&#106;avascript:alert(1))',
  '[x](data:text/html,<script>alert(1)</script>)', '![x](https://example.com/a.png)',
  '<a href="javascript:alert(1)">x</a>', '<iframe src="https://example.com"></iframe>',
  '[x](vbscript:msgbox(1))', '[x](javascript&colon;alert(1))',
  '[x](java&#x09;script:alert(1))', '<span onclick="alert(1)">x</span>'
];
test('AC6 marked escapes HTML, suppresses dangerous links and turns images into safe text links', () => {
  for (const source of attacks) {
    const result=markdown(source);
    assert.doesNotMatch(result, /<(?:script|img|iframe)\b/i,source);
    assert.doesNotMatch(result, /<[^>]+\son\w+\s*=/i,source);
    for (const [,value] of result.matchAll(/(?:href|src)="([^"]*)"/gi)) {
      const decoded=value.replace(/&#(x[0-9a-f]+|\d+);?/gi, (_,n) => String.fromCodePoint(n[0].toLowerCase()==='x' ? parseInt(n.slice(1),16) : Number(n)))
        .replace(/&colon;/gi,':').replace(/[\s\u0000-\u001f\u007f]/g,'').toLowerCase();
      assert.doesNotMatch(decoded,/^(?:javascript|data|vbscript):/,source);
    }
  }
  assert.match(markdown('<b>x</b>'),/&lt;b&gt;x&lt;\/b&gt;/);
  const safe=markdown('# Heading\n\n*em*\n\n- one\n\n```\n<script>x</script>\n```\n\n[ok](https://example.com) [rel](/w/x/issues/A-1) [mail](mailto:x@example.com)');
  for (const pattern of [/<h1>Heading<\/h1>/,/<em>em<\/em>/,/<li>one<\/li>/,/&lt;script&gt;/,
    /href="https:\/\/example.com"/,/target="_blank"/,/rel="noopener noreferrer"/,
    /href="\/w\/x\/issues\/A-1"/,/href="mailto:x@example.com"/]) assert.match(safe,pattern);
});

test('AC6 external link detection ignores URL control characters', () => {
  assert.equal(externalURL('h\tttps://example.com'),true);
  assert.match(markdown('[ok](<https://example.com>)'),/target="_blank"/);
});
