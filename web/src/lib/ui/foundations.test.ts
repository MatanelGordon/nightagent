import { readFileSync, readdirSync } from 'node:fs';
import { join } from 'node:path';
import { describe, expect, it } from 'vitest';

const css = readFileSync('src/app.css', 'utf8');
// The colours live in tokens.css, which app.css imports.
const tokens = readFileSync('src/tokens.css', 'utf8');
function sources(folder: string): string[] {
  return readdirSync(folder, { withFileTypes: true }).flatMap(entry => {
    const path = join(folder, entry.name);
    return entry.isDirectory() ? sources(path) : /\.(svelte|ts)$/.test(path) && !path.endsWith('.test.ts') ? [path] : [];
  });
}
describe('design foundations', () => {
  it('uses the five-size type scale throughout the UI', () => {
    expect(css).toContain('font-size: var(--text-sm)');
    for (const path of ['src/app.css', ...sources('src')]) {
      const content = readFileSync(path, 'utf8');
      for (const match of content.matchAll(/text-\[(\d+(?:\.\d+)?)px\]|font-size:\s*(\d+(?:\.\d+)?)px|fontSize:\s*(\d+(?:\.\d+)?)/g)) {
        expect([12, 14, 16, 20, 24], path).toContain(Number(match[1] ?? match[2] ?? match[3]));
      }
    }
  });

  it('uses a readable faint colour and dedicated focus, link and running tokens', () => {
    const luminance = (hex: string) => {
      const rgb = hex.match(/../g)!.map(part => parseInt(part, 16) / 255)
        .map(n => n <= 0.04045 ? n / 12.92 : ((n + 0.055) / 1.055) ** 2.4);
      return rgb[0] * 0.2126 + rgb[1] * 0.7152 + rgb[2] * 0.0722;
    };
    const value = (name: string) => tokens.match(new RegExp('--color-' + name + ': #([a-f0-9]{6})'))![1];
    for (const surface of ['ink-950', 'ink-900', 'ink-850', 'ink-800', 'ink-700', 'ink-600']) {
      expect((luminance(value('faint')) + 0.05) / (luminance(value(surface)) + 0.05), surface).toBeGreaterThanOrEqual(4.5);
    }
    // The third level of text is still a level of its own beside the second.
    expect((luminance(value('muted')) + 0.05) / (luminance(value('faint')) + 0.05)).toBeGreaterThanOrEqual(1.25);
    expect(css).toContain('outline: 2px solid var(--color-focus)');
    expect(tokens).toContain('--color-link: var(--color-info)');
    expect(tokens).toContain('--color-running: color-mix(in srgb, var(--color-info)');
  });

  it('dims a disabled control, so that it differs from one that works', () => {
    for (const selector of ['.btn', '.btn-danger', '.btn-quiet', '.btn-icon', '.input']) {
      expect(css.slice(css.indexOf(`${selector} {`)).split('}')[0], selector).toContain('disabled:opacity-50');
    }
    // A primary button that cannot be used is a neutral surface with faint text, not a dimmed accent.
    const primary = css.slice(css.indexOf('.btn-primary {')).split('}')[0];
    expect(primary).toContain('disabled:bg-ink-700 disabled:text-faint');
    expect(primary).not.toContain('disabled:opacity-50');
    expect(readFileSync('src/lib/ui/Menu.svelte', 'utf8')).toContain('disabled:opacity-50');
    expect(readFileSync('src/lib/ui/Pick.svelte', 'utf8')).toContain('has-[:disabled]:opacity-50');
    for (const path of ['src/app.css', ...sources('src')]) expect(readFileSync(path, 'utf8').replace(primary, ''), path).not.toMatch(/disabled:text-faint/);
  });

  it('uses shared sizes for standard controls', () => {
    expect(css).toContain('--spacing-control: 36px; --spacing-control-compact: 28px');
    for (const selector of ['.btn-primary', '.btn', '.btn-danger', '.btn-quiet', '.input']) {
      expect(css.slice(css.indexOf(`${selector} {`)).split('}')[0]).toContain('h-control');
    }
    expect(css).toContain('min-height: 44px');
  });

  it('gives small print inside generated HTML a size of the scale', () => {
    for (const path of sources('src')) expect(readFileSync(path, 'utf8'), path).not.toMatch(/<small(?![^>]*\btext-xs\b)[^>]*>/);
  });

  it('keeps the accent colour for the one main action and what is chosen, not for marks and notes', () => {
    const marks: Array<[string, RegExp]> = [
      ['src/pages/prompts/waiting/WaitingTab.svelte', /dirty \? 'bg-accent'/],
      ['src/pages/settings/SettingsPage.svelte', /<i class="dot bg-accent"/],
      ['src/pages/settings/SettingsAssistant.svelte', /text-accent" data-to/],
      ['src/logs/page/Details.svelte', /border-accent/],
      ['src/pages/settings/ConnectSettings.svelte', /border-accent\/40 bg-accent\/10/],
      ['src/lib/logview/LiveLogViewer.svelte', /bg-accent\/10/]
    ];
    for (const [path, mark] of marks) expect(readFileSync(path, 'utf8'), path).not.toMatch(mark);
  });

  it('draws every switch with the one Switch', () => {
    for (const path of sources('src').filter(path => path.endsWith('.svelte') && !path.endsWith('ui/Switch.svelte'))) {
      expect(readFileSync(path, 'utf8'), path).not.toMatch(/<button[^>]*role="switch"/);
    }
  });

  it('leaves Escape in a question to the Dialog', () => {
    for (const path of sources('src/pages').filter(path => path.endsWith('.svelte'))) {
      const content = readFileSync(path, 'utf8');
      if (content.includes('<Dialog')) expect(content.match(/<svelte:window[^\n]*/)?.[0] ?? '', path).not.toContain("'Escape'");
    }
  });

  it('keeps Space Grotesk for the wordmark and gives each level of heading one shared style', () => {
    for (const name of ['page-title', 'heading', 'subheading', 'eyebrow']) expect(css, name).toMatch(new RegExp(`\\.${name} \\{ @apply font-sans `));
    const views = sources('src').filter(path => path.endsWith('.svelte'));
    const eyebrows = /(RunPage|StepPage|HistoryDetails|NeedsAttention|Details)\.svelte$/;
    for (const path of views) {
      const content = readFileSync(path, 'utf8');
      if (!path.endsWith('Rail.svelte')) expect(content, path).not.toMatch(/font-display|Space Grotesk/);
      if (!/src[\\/](pages|shell|logs)[\\/]/.test(path)) continue;
      for (const [tag, level] of content.matchAll(/<h([1-6])\b[^>]*>/g)) {
        const classes = tag.match(/class=(?:"([^"]*)"|\{`([^`]*)`\})/)?.slice(1).find(Boolean) ?? '';
        if (/\bsr-only\b/.test(classes)) continue;
        // One style per level: a tab's own title is an h2 with the page title's style, and a small
        // upper-case label over a panel (eyebrow) is left in the views named here.
        const style = level === '1' ? /(^| )page-title( |$)/ : level === '2' ? /(^| )(page-title|heading)( |$)/ : /(^| )subheading( |$)/;
        if (level === '1' || !eyebrows.test(path) || !/(^| )eyebrow( |$)/.test(classes)) expect(classes, `${path} ${tag}`).toMatch(style);
        // The shared class sets size, weight and family; only a file name or an ID below the page title is mono.
        expect(classes, `${path} ${tag}`).not.toMatch(/\btext-(xs|sm|base|lg|xl|2xl)\b|\bfont-(bold|semibold|medium|display)\b|\buppercase\b/);
        if (level === '1') expect(classes, `${path} ${tag}`).not.toContain('font-mono');
      }
    }
  });

  it('colours every link with the one link class', () => {
    expect(css).toContain('.link { @apply text-link ');
    for (const path of sources('src')) {
      const content = readFileSync(path, 'utf8');
      expect(content, path).not.toMatch(/(?<![\w-])text-link\b|decoration-link\b|decoration-dashed\b|hover:underline\b/);
      for (const [tag] of content.matchAll(/<a\b[^>]*>/g)) expect(tag, path).not.toMatch(/\btext-(accent|info)(?![\w-])/);
      // An underline that is always shown belongs to a link of the one class, never to a look of its own.
      for (const [tag] of content.matchAll(/<(?:a|button)\b[^>]*>/g)) {
        if (/(?<![\w:-])underline(?![\w-])/.test(tag)) expect(tag, path).toMatch(/(?<![\w:-])link(?![\w-])/);
      }
    }
    // A link keeps its colour under the pointer: a button class beside it would turn it white.
    for (const path of sources('src').filter(path => path.endsWith('.svelte'))) {
      for (const [tag] of readFileSync(path, 'utf8').matchAll(/<(?:a|button)\b[^>]*>/g)) {
        if (/(?<![\w:-])link(?![\w-])/.test(tag)) expect(tag, path).not.toMatch(/(?<![\w:-])btn(-quiet|-primary|-danger|-icon)?(?![\w-])/);
      }
    }
  });

  it('shows a page that is loading with the shared Empty state', () => {
    // These belong to other work in progress and move over later.
    const later = /(RunPage|StepPage|ViewerPage|ByPrompt|HistoryDetails|SourceNotice|ChainTab|ChainGraph|RerunFiles|RemoveSource)\.svelte$/;
    for (const path of [...sources('src/pages'), ...sources('src/lib/flow')].filter(path => !later.test(path))) {
      expect(readFileSync(path, 'utf8'), path).not.toMatch(/role="status"[^>]*>\s*(Loading|Reading)/);
    }
  });

  it('draws every dialog with the shared Drawer, Dialog or Popover', () => {
    for (const path of sources('src').filter(path => path.endsWith('.svelte') && !path.replaceAll('\\', '/').includes('src/lib/ui/'))) {
      const content = readFileSync(path, 'utf8');
      // The role that the shared Dialog is given is its own; any other, in any way of writing it, is a dialog drawn here.
      const drawn = content.replace(/<Dialog\b[^>]*>/g, '').match(/\srole=(?:["'](?:alert)?dialog["']|\{[^}]*dialog)|<svelte:element\b[^>]*\srole=/g) ?? [];
      expect(drawn, path).toEqual([]);
      // A drawer has a name: its title, its label or the heading it points to.
      for (const [tag] of content.matchAll(/<Drawer\b[^>]*>/g)) expect(tag, path).toMatch(/\s(title|label|aria-labelledby)=|\{title\}|\{label\}/);
    }
  });

  it('sets the page gutter once on the shell', () => {
    expect(readFileSync('src/shell/Shell.svelte', 'utf8')).toContain('class="page-container"');
    for (const path of sources('src/pages')) {
      const content = readFileSync(path, 'utf8');
      expect(content.match(/<section[^>]*data-route=[^>]*>/)?.[0] ?? '', path).not.toContain('tab:px-6');
    }
  });
});
