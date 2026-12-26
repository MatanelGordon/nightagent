import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { describe, expect, it } from 'vitest';

const read = (path: string) => readFileSync(resolve(process.cwd(), path), 'utf8');
const css = read('src/app.css');
const rule = (selector: string) => css.slice(css.indexOf(`${selector} {`)).split('}')[0];

describe('form controls', () => {
  it('draws one chevron for every select in place of the arrow of the browser', () => {
    const select = rule('  select.input');
    expect(select).toContain('appearance: none');
    expect(select).toContain('padding-right: 32px');
    expect(select).toContain('background-position: right 10px center');
    expect(select).toContain('background-size: 16px');
    expect(select).toContain('text-overflow: ellipsis');
    // The glyph and the colour of Icon name="chevron" with text-muted.
    expect(select).toContain("stroke='%23a3a7c7'");
    expect(select).toContain("d='m8 10 4 4 4-4'");
    expect(css).toContain('--color-muted: #a3a7c7');
    expect(read('src/lib/ui/IconSprite.svelte')).toContain('<symbol id="i-chevron" viewBox="0 0 24 24"><path d="m8 10 4 4 4-4"/>');
  });

  it('gives fields a finger-high box below 800 px and centres a box on its text, each in one rule', () => {
    const phone = css.slice(css.indexOf('@media (width < 800px)')).split('}')[0];
    expect(phone).toContain('input.input, select.input,');
    expect(phone).toContain('min-height: 44px');
    expect(phone).not.toContain('textarea');
    expect(rule('  .choice > :is(input[type="checkbox"], input[type="radio"])')).toContain('margin-top: calc((1lh - 1rem) / 2)');
    for (const page of ['pages/schedules/SchedulesPage.svelte', 'pages/schedules/ScheduleEditor.svelte'])
      expect(read(`src/${page}`)).not.toMatch(/\[&_(input|select)\]:min-h/);
  });

  it('uses only pictures that the content security policy of the server allows', () => {
    const urls = [...css.matchAll(/url\("([^"]+)"\)/g)].map((match) => match[1]);
    expect(urls.filter((url) => url.startsWith('data:')).length).toBe(2);
    for (const url of urls) expect(url).toMatch(/^(data:image\/svg\+xml,|\.\.\/fonts\/)/);
    expect(read('../pages.go')).toContain("img-src 'self' data:");
  });
});
