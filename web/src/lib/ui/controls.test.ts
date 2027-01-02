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

  it('keeps the label of a control on one line, and makes a lone link of a list as large as a finger on a phone', () => {
    expect(rule('  .btn, .btn-primary, .btn-quiet, .btn-danger, .seg-item, .tab, .chip')).toContain('white-space: nowrap');
    const phone = css.slice(css.indexOf('@media (width < 620px)')).split('\n  }')[0];
    // Only a link that is alone in its cell and does not cover its row: the name of a row must not make the row higher.
    const lone = phone.match(/\.tbl td > a:only-child:not\(\[class\*="btn"\]\):not\(\[class\*="after:inset-0"\]\) \{([^}]*)\}/)?.[1] ?? '';
    expect(lone).toContain('min-width: 44px');
    expect(lone).toContain('min-height: 44px');
    expect(phone).not.toContain('.tbl td > a:not(');
    const line = phone.match(/li\.panel > a\.link \{([^}]*)\}/)?.[1] ?? '';
    expect(line).toContain('min-width: 44px');
    expect(line).toContain('min-height: 44px');
  });

  it('makes a short button, a row button and the label of a box or a radio as large as a finger on a phone', () => {
    const tablet = css.slice(css.indexOf('@media (width < 800px)')).split('\n  }')[0];
    expect(tablet).toMatch(/\.chip, \.tab, \.seg-item, \.btn, \.btn-primary, \.btn-quiet, \.btn-danger \{ min-width: 44px; \}/);
    // A full-width control, as a line of a menu, is not centred.
    expect(tablet).toMatch(/:is\(\.chip, \.tab, \.seg-item, \.btn, \.btn-primary, \.btn-quiet, \.btn-danger\):not\(\.w-full\) \{ justify-content: center; \}/);
    expect(tablet.match(/justify-content: center/g)).toHaveLength(1);
    const phone = css.slice(css.indexOf('@media (width < 620px)')).split('\n  }')[0];
    expect(phone).toMatch(/\.tbl td > button:not\(\[class\*="btn"\]\) \{ min-height: 44px; \}/);
    expect(phone).toMatch(/\.choice, label:has\(> input\[type="checkbox"\], > input\[type="radio"\]\) \{ min-height: 44px; \}/);
  });

  it('leaves Save as the one primary action of a Settings section: Add model and Add source are secondary', () => {
    expect(read('src/pages/settings/ModelsSettings.svelte')).toMatch(/class="btn" data-add-model/);
    const sources = read('src/pages/settings/SourcesSettings.svelte');
    expect(sources.match(/class="btn" data-add-source/g)).toHaveLength(2);
    expect(sources).not.toMatch(/btn-primary" data-add-source/);
  });

  it('shows the words about dropping a file only where a pointer can drag one', () => {
    for (const page of ['pages/prompts/add/PromptFilePicker.svelte', 'pages/prompts/waiting/WaitingTab.svelte']) {
      const source = read(`src/${page}`);
      const drops = [...source.matchAll(/<(\w+)\s([^>]*)>[^<]*\bdrop a /gi)];
      expect(drops.length, page).toBeGreaterThan(0);
      for (const drop of drops) expect(drop[2], page).toMatch(/class="[^"]*pointer-coarse:hidden[^"]*"\s+data-drop-copy/);
    }
  });

  it('says on a touch screen what to do in place of dropping a file', () => {
    // The Queue has no drop zone: Add a prompt is its one button, for every pointer.
    expect(read('src/pages/prompts/chain/ChainTab.svelte')).not.toMatch(/border-dashed|type="file"/);
    // The empty Drafts list names the button for every pointer, so a touch screen needs no other sentence.
    expect(read('src/pages/prompts/waiting/WaitingTab.svelte')).toMatch(/<Empty title="No drafts" description="Use Add a prompt\.">/);
    expect(read('src/pages/prompts/add/PromptFilePicker.svelte')).toContain('Choose a file…');
  });

  it('uses only pictures that the content security policy of the server allows', () => {
    const urls = [...css.matchAll(/url\("([^"]+)"\)/g)].map((match) => match[1]);
    expect(urls.filter((url) => url.startsWith('data:')).length).toBe(1);
    for (const url of urls) expect(url).toMatch(/^(data:image\/svg\+xml,|\.\.\/fonts\/)/);
    expect(read('../pages.go')).toContain("img-src 'self' data:");
  });
});
