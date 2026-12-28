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
    expect(select).toContain('text-overflow: ellipsis');
    // Drawn from two gradients and not from a picture, so that its colour is a variable that a theme sets.
    expect(select).toContain('var(--color-muted)');
    expect(select).toContain('background-image: linear-gradient(45deg, var(--chevron)), linear-gradient(135deg, var(--chevron))');
    expect(select).not.toContain('url(');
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

  it('keeps the label of a control on one line, and makes the cross of a chip and a lone link of a list finger-high on a phone', () => {
    expect(rule('  .btn, .btn-primary, .btn-quiet, .btn-danger, .seg-item, .tab, .chip')).toContain('white-space: nowrap');
    const phone = css.slice(css.indexOf('@media (width < 620px)')).split('\n  }')[0];
    expect(phone).toContain('.chip-x { min-width: 44px; min-height: 44px; }');
    expect(phone).toMatch(/\.tbl td > a:not\(\[class\*="btn"\]\) \{[^}]*min-height: 44px/);
  });

  it('shows the words about dropping a file only where a pointer can drag one', () => {
    for (const page of ['pages/prompts/add/PromptFilePicker.svelte', 'pages/prompts/chain/ChainTab.svelte', 'pages/prompts/waiting/WaitingTab.svelte']) {
      const drops = read(`src/${page}`).split('\n').filter((line) => />[^<]*\bDrop a /.test(line));
      expect(drops.length, page).toBeGreaterThan(0);
      for (const line of drops) expect(line, page).toMatch(/class="[^"]*pointer-coarse:hidden[^"]*" data-drop-copy>Drop a /);
    }
  });

  it('uses only pictures that the content security policy of the server allows', () => {
    const urls = [...css.matchAll(/url\("([^"]+)"\)/g)].map((match) => match[1]);
    expect(urls.filter((url) => url.startsWith('data:')).length).toBe(1);
    for (const url of urls) expect(url).toMatch(/^(data:image\/svg\+xml,|\.\.\/fonts\/)/);
    expect(read('../pages.go')).toContain("img-src 'self' data:");
  });
});
