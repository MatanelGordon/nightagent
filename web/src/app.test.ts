import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { describe, expect, it } from 'vitest';

const css = readFileSync(resolve(process.cwd(), 'src/app.css'), 'utf8');
const app = readFileSync(resolve(process.cwd(), 'src/App.svelte'), 'utf8');

describe('shared selected states', () => {
  it.each([
    ['seg-item', 'aria-pressed', 'true'],
    ['seg-item', 'aria-selected', 'true'],
    ['tab', 'aria-selected', 'true'],
    ['tab', 'aria-current', 'page']
  ])('styles .%s[%s="%s"]', (className, attribute, value) => {
    expect(css).toContain(`.${className}[${attribute}="${value}"]`);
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
