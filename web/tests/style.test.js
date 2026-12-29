import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync, existsSync } from 'node:fs';
import { createHash } from 'node:crypto';

const root = new URL('../', import.meta.url);
const read = path => readFileSync(new URL(path, root), 'utf8');
const css = read('assets/app/style.css');
test('AC1 light and OS dark tokens, semantic component colors and accessible controls', () => {
  const light = css.match(/:root\s*\{([^}]+)\}/)?.[1];
  const dark = css.match(/@media\s*\(prefers-color-scheme:\s*dark\)\s*\{\s*:root\s*\{([^}]+)\}/)?.[1];
  assert.ok(light && dark, 'missing light/dark token sets');
  assert.match(css, /\.status-paused\s*\{\s*color:\s*var\(--paused-text\);\s*background:\s*color-mix\(in srgb,\s*var\(--paused\) 12%,\s*var\(--surface-1\)\)\s*\}/);
  assert.match(css, /\.status-paused::before\s*\{\s*background:\s*var\(--paused\)\s*\}/);
  const tokens = {canvas:'#090a0f','surface-1':'#0f1117','surface-2':'#161922','surface-3':'#1c202d',hairline:'#262a38','hairline-focus':'#32384c','text-primary':'#f3f4f6','text-muted':'#9ca3af','text-subtle':'#6b7280',accent:'#5e6ad2',done:'#10b981',progress:'#3b82f6',slate:'#64748b',rose:'#f43f5e'};
  for (const [name, value] of Object.entries(tokens)) {
    assert.match(light, new RegExp(`--${name}:`));
    assert.match(dark, new RegExp(`--${name}:\\s*${value}`));
  }
  assert.doesNotMatch(css.replace(light, '').replace(dark, ''), /#[\da-f]{3,8}\b|rgba?\(/i);
  assert.match(css, /color-scheme:\s*light dark/);
  assert.match(css, /prefers-reduced-motion/);
  assert.match(css, /pointer:\s*coarse/);
  assert.match(css, /:focus-visible/);
  const rgb = hex => hex.match(/[\da-f]{2}/gi).map(v => parseInt(v, 16));
  const luminance = values => values.map(v => { v /= 255; return v <= .04045 ? v / 12.92 : ((v + .055) / 1.055) ** 2.4; }).reduce((sum, v, n) => sum + v * [.2126,.7152,.0722][n], 0);
  const contrast = (a, b) => { const x=luminance(a), y=luminance(b); return (Math.max(x,y)+.05)/(Math.min(x,y)+.05); };
  for (const block of [light, dark]) {
    const values = Object.fromEntries([...block.matchAll(/--([\w-]+):\s*(#[\da-f]{6})\s*;/gi)].map(([, name, value]) => [name, rgb(value)]));
    for (const token of ['paused','paused-text']) {
      assert.ok(values[token], `missing ${token} token`);
      for (const other of ['done','done-text','progress','progress-text','slate','rose','rose-text']) {
        assert.notDeepEqual(values[token], values[other], `${token} must differ from ${other}`);
      }
    }
    for (const surface of ['canvas','surface-1','surface-2','surface-3']) {
      for (const text of ['text-primary','text-muted']) assert.ok(contrast(values[text],values[surface]) >= 4.5, `${text} / ${surface} contrast`);
    }
    assert.ok(contrast(values['on-accent'],values['accent-fill']) >= 4.5, 'filled button contrast');
    assert.ok(contrast(values.link, values['surface-1']) >= 4.5, 'link contrast');
    for (const [ink, tint, amount] of [['done-text','done',.12],['progress-text','progress',.12],['paused-text','paused',.12],['rose-text','rose',.1],['amber-text','amber-text',.1]]) {
      const background=values[tint].map((v,n)=>v*amount+values['surface-1'][n]*(1-amount));
      assert.ok(contrast(values[ink],background)>=4.5, `${ink} badge contrast`);
    }
  }
});
test('AC2 self-hosted font faces and documented byte-exact font assets', () => {
  assert.doesNotMatch(css + read('index.html'), /https?:\/\//);
  for (const [family, path] of [['Geist','geist-1.9.2/Geist-Variable.woff2'], ['JetBrains Mono','jetbrains-mono-5.3.0/JetBrainsMono-Variable-latin.woff2']]) {
    assert.ok(css.includes(`/assets/vendor/${path}`), `missing ${family} face`);
    const face = css.split('@font-face').find(block => block.slice(0, block.indexOf('}')).includes(path));
    assert.match(face, /font-display:\s*swap/);
    assert.ok(existsSync(new URL(`assets/vendor/${path}`, root)));
    const hash = createHash('sha256').update(readFileSync(new URL(`assets/vendor/${path}`, root))).digest('hex');
    assert.ok(read('assets/vendor/VENDOR.md').includes(`${hash}  ${path}`));
  }
});
test('票券選擇器限制欄寬，長標題不會把候選下拉選單撐出面板', () => {
  const picker = css.match(/\.picker\s*\{([^}]+)\}/)?.[1] ?? '';
  assert.match(picker, /grid-template-columns:\s*minmax\(0,\s*1fr\)/);
  assert.match(picker, /grid-column:\s*1\/-1/);
});
