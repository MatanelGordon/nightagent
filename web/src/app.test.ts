import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { describe, expect, it } from 'vitest';

const css = readFileSync(resolve(process.cwd(), 'src/app.css'), 'utf8');
const tokens = readFileSync(resolve(process.cwd(), 'src/tokens.css'), 'utf8');
const app = readFileSync(resolve(process.cwd(), 'src/App.svelte'), 'utf8');

describe('the tokens', () => {
  it('come from tokens.css right after Tailwind, and app.css sets no colour of its own', () => {
    expect(css.indexOf('@import "tailwindcss";')).toBeGreaterThanOrEqual(0);
    expect(css.replace(/\r/g, '').split('\n').filter((line) => line.startsWith('@import')).slice(0, 2)).toEqual(['@import "tailwindcss";', '@import "./tokens.css";']);
    expect(css).not.toMatch(/--color-[\w-]+:|--shadow-float:/);
  });

  it('say the night palette: a cool accent, and yellow only as a warning', () => {
    const value = (name: string) => new RegExp(`--color-${name}: (#[0-9a-f]{6});`).exec(tokens)?.[1];
    expect(value('ink-900')).toBe('#080c18');
    expect(value('accent')).toBe('#8fdcff');
    expect(value('warn')).toBe('#f2cf9a');
    expect(tokens).not.toMatch(/#f2b84b|#ffcd70/i);
  });
});

describe('the classic CSS', () => {
  it('keeps Moon and the sheep out of the classic style sheet, right after the imports', () => {
    const lines = css.replace(/\r/g, '').split('\n');
    expect(lines.slice(0, 4)).toEqual(['@import "tailwindcss";', '@import "./tokens.css";', '@source not "./moon";', '@source not "./sheep";']);
  });
});

describe('shared selected states', () => {
  it.each([
    ['seg-item', 'aria-pressed', 'true'],
    ['seg-item', 'aria-selected', 'true'],
    ['tab', 'aria-selected', 'true'],
    ['tab', 'aria-current', 'page']
  ])('styles .%s[%s="%s"]', (className, attribute, value) => {
    expect(css).toContain(`.${className}[${attribute}="${value}"]`);
  });

  // The current page must not be told by hue alone (the accent and the faint text are both pale blue): a bar shows it too.
  it.each([['rail-link', 'inset_2px_0_0'], ['tabbar-link', 'inset_0_2px_0']])('marks .%s[aria-current="page"] with the text colour and an accent bar', (className, inset) => {
    const rule = new RegExp(`\\.${className}\\[aria-current="page"\\]\\s*\\{([^}]*)\\}`).exec(css)?.[1] ?? '';
    expect(rule).toContain('text-fg');
    expect(rule).toContain(`shadow-[${inset}_var(--color-accent)]`);
  });
});

describe('application feedback host', () => {
  it('mounts exactly one shared notice host', () => {
    expect(app.match(/<NoticeHost\s*\/>/g)).toHaveLength(1);
  });

  it('connects failed API calls to the UI log', () => {
    expect(app).toContain("import { onRequestFailed } from './lib/api';");
    expect(app).toContain('installUILog(onRequestFailed)');
  });
});

describe('shared checkboxes', () => {
  it('uses the site treatment and returns to the native control in forced colors', () => {
    expect(css).toMatch(/input\[type="checkbox"\]\s*\{[^}]*appearance:\s*none;/s);
    expect(css).toMatch(/input\[type="checkbox"\]:checked\s*\{[^}]*background:\s*var\(--color-accent\);/s);
    expect(css).toMatch(/input\[type="checkbox"\]:checked::before\s*\{[^}]*border-color:\s*var\(--color-accent-ink\);/s);
    expect(css).toMatch(/input\[type="checkbox"\]:disabled[^{]*\{[^}]*opacity:/s);
    expect(css).toMatch(/@media \(forced-colors:\s*active\)\s*\{[\s\S]*input\[type="checkbox"\]\s*\{[^}]*appearance:\s*auto;/s);
  });
});
