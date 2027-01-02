import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { describe, expect, it } from 'vitest';

// The pairs of the palette in tokens.css that the UI really draws, read as text, with the contrast that WCAG asks for:
// every text colour on the grounds ink-950 to ink-700, the tinted grounds in use, the selection of the SQL editor and
// a field's border. The states and the accent are also kept apart, as the Go test asks of a shipped theme. A pair
// under its limit is a fault of the palette: change the colour, not the limit.
const css = readFileSync(resolve(process.cwd(), 'src/tokens.css'), 'utf8');
const token = Object.fromEntries([...css.matchAll(/--color-([\w-]+):\s*(#[0-9a-f]{6})\b/gi)].map((match) => [match[1], match[2].toLowerCase()]));

type RGB = [number, number, number];
const rgb = (hex: string): RGB => [1, 3, 5].map((at) => parseInt(hex.slice(at, at + 2), 16)) as RGB;
const light = (colour: RGB) => colour.map((v) => v / 255).map((v) => (v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4)).reduce((sum, v, i) => sum + v * [0.2126, 0.7152, 0.0722][i], 0);
const ratio = (a: RGB, b: RGB) => { const [hi, lo] = [light(a), light(b)].sort((x, y) => y - x); return (hi + 0.05) / (lo + 0.05); };
const colour = (name: string) => rgb(token[name]);

// --color-running is color-mix(in srgb, first share%, second) over the page: resolve it as a browser does.
function running(): RGB {
  const [, first, share, second] = /--color-running:\s*color-mix\(in srgb,\s*var\(--color-([\w-]+)\)\s+(\d+)%,\s*(#[0-9a-f]{6})\)/i.exec(css) ?? [];
  expect(first, 'the mix of --color-running').toBeDefined();
  const [a, b] = [colour(first), rgb(second)];
  return a.map((v, i) => Math.round((v * Number(share)) / 100 + (b[i] * (100 - Number(share))) / 100)) as RGB;
}

const mix = (first: RGB, share: number, second: RGB) => first.map((v, i) => Math.round((v * share) / 100 + (second[i] * (100 - share)) / 100)) as RGB;

// How far two colours are from each other in Oklab (1 is black to white), the function of themes_shipped_test.go.
function apart(a: RGB, b: RGB) {
  const lab = (colour: RGB) => {
    const [r, g, bl] = colour.map((v) => v / 255).map((v) => (v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4));
    const l = Math.cbrt(0.4122214708 * r + 0.5363325363 * g + 0.0514459929 * bl);
    const m = Math.cbrt(0.2119034982 * r + 0.6806995451 * g + 0.1073969566 * bl);
    const s = Math.cbrt(0.0883024619 * r + 0.2817188376 * g + 0.6299787005 * bl);
    return [0.2104542553 * l + 0.793617785 * m - 0.0040720468 * s, 1.9779984951 * l - 2.428592205 * m + 0.4505937099 * s, 0.0259040371 * l + 0.7827717662 * m - 0.808675766 * s];
  };
  const [x, y] = [lab(a), lab(b)];
  return Math.hypot(x[0] - y[0], x[1] - y[1], x[2] - y[2]);
}

const grounds = ['ink-950', 'ink-900', 'ink-850', 'ink-800', 'ink-700'];
const texts = ['fg', 'muted', 'faint', 'accent', 'accent-hi', 'info', 'ok', 'bad', 'warn'];

describe('the contrast of the palette', () => {
  it('reads every colour of the palette', () => {
    for (const name of [...grounds, ...texts, 'ink-850', 'ink-600', 'line-strong', 'accent-ink', 'focus']) {
      expect(name === 'focus' ? css : token[name], name).toBeTruthy();
    }
  });

  it.each(texts.flatMap((text) => grounds.map((ground) => [text, ground])))('%s on %s is at least 4.5', (text, ground) => {
    expect(ratio(colour(text), colour(ground))).toBeGreaterThanOrEqual(4.5);
  });

  it.each(grounds)('running on %s is at least 4.5', (ground) => {
    expect(ratio(running(), colour(ground))).toBeGreaterThanOrEqual(4.5);
  });

  it('keeps the quietest text readable on a chosen thing, ink-600', () => {
    expect(ratio(colour('faint'), colour('ink-600'))).toBeGreaterThanOrEqual(4.5);
  });

  it.each(['accent', 'accent-hi'])('the ink of a main button is at least 4.5 on %s', (ground) => {
    expect(ratio(colour('accent-ink'), colour(ground))).toBeGreaterThanOrEqual(4.5);
  });

  it.each(grounds)('the border of a field (line-strong) is at least 3 on %s', (ground) => {
    expect(ratio(colour('line-strong'), colour(ground))).toBeGreaterThanOrEqual(3);
  });

  it.each(['ok', 'bad'])('the %s part of a progress bar is at least 3 on its empty track, ink-700', (state) => {
    expect(ratio(colour(state), colour('ink-700'))).toBeGreaterThanOrEqual(3);
  });

  it('keeps the running part of a progress bar at 3 on its track', () => {
    expect(ratio(running(), colour('ink-700'))).toBeGreaterThanOrEqual(3);
  });

  it.each(['pages/prompts/chain/ChainStatus.svelte', 'pages/runs/RunsPage.svelte'])('%s paints an empty track with a quiet ground, not the border colour', (file) => {
    expect(readFileSync(resolve(process.cwd(), 'src', file), 'utf8')).not.toContain('bg-line-strong');
  });

  it('keeps the focus ring at 3 on a chosen thing, and it is the text colour', () => {
    expect(css).toContain('--color-focus: var(--color-fg)');
    expect(ratio(colour('fg'), colour('ink-700'))).toBeGreaterThanOrEqual(3);
  });

  it('keeps yellow for the warning: the accent is cool, not amber', () => {
    const [r, , b] = colour('accent');
    expect(b).toBeGreaterThan(r);
  });

  // The tints of the UI (bg-bad/10, bg-accent/15 ...) lie over a ground, so the text on them is worked out over each ground.
  // The text on a tint is the colour of the tint, and the logo (text-fg) on the accent at 15 %.
  const tints: [text: string, tint: string, share: number][] = [
    ['bad', 'bad', 10], ['warn', 'warn', 10], ['ok', 'ok', 10], ['accent', 'accent', 10], ['accent', 'accent', 15], ['accent', 'accent', 16],
    ['accent', 'accent', 25], ['bad', 'bad', 20], ['fg', 'accent', 15], ['fg', 'fg', 10], ['muted', 'fg', 10]
  ];
  it.each(tints.flatMap(([text, tint, share]) => grounds.map((ground) => [text, tint, share, ground] as const)))('%s on %s at %i percent over %s is at least 4.5', (text, tint, share, ground) => {
    expect(ratio(colour(text), mix(colour(tint), share, colour(ground)))).toBeGreaterThanOrEqual(4.5);
  });
  it.each(grounds)('running on its tint at 10 % over %s is at least 4.5', (ground) => {
    expect(ratio(running(), mix(running(), 10, colour(ground)))).toBeGreaterThanOrEqual(4.5);
  });

  // Monaco keeps the colours of the syntax on top of the selection (editor-theme.ts), so each of them must be readable on it.
  const editor = readFileSync(resolve(process.cwd(), 'src/logs/engine/editor-theme.ts'), 'utf8');
  const selection = /'editor\.selectionBackground': \[plain\('([\w-]+)'\), '([0-9A-F]{6})'\]/.exec(editor) ?? [];
  it('reads the selection of the editor as a ground of the palette, with the same fallback', () => {
    expect(selection[1], 'the selection of editor-theme.ts').toBe('ink-600');
    expect(selection[2].toLowerCase()).toBe(token[selection[1]].slice(1));
  });
  const onSelection: Record<string, RGB> = {
    fg: colour('fg'), keyword: colour('accent'), operator: colour('muted'), type: colour('bad'), predefined: colour('info'),
    string: mix(colour('ok'), 77, colour('fg')), number: colour('warn'), comment: mix(colour('muted'), 50, colour('faint')), 'identifier.quoted': mix(colour('fg'), 56, colour('info'))
  };
  it.each(Object.entries(onSelection))('the editor text %s on its selection is at least 4.5', (_, text) => {
    expect(ratio(text, colour(selection[1]))).toBeGreaterThanOrEqual(4.5);
  });

  // The line numbers are text on the editor ground, which is worked out from the palette as editor-theme.ts says.
  it('the line number of the editor is at least 4.5 on the editor background', () => {
    const entry = (name: string) => new RegExp(`'${name}': \\[mix\\('([\\w-]+)', (\\d+), '([\\w-]+)'\\), '([0-9A-F]{6})'\\]`).exec(editor) ?? [];
    const [, first, share, second, fallback] = entry('editorLineNumber\\.foreground');
    const [, groundA, groundShare, groundB] = entry('editor\\.background');
    const ground = mix(colour(groundA), Number(groundShare), colour(groundB));
    expect(ratio(mix(colour(first), Number(share), colour(second)), ground), 'the mix of the line number').toBeGreaterThanOrEqual(4.5);
    expect(ratio(rgb(`#${fallback}`), ground), 'the fallback of the line number').toBeGreaterThanOrEqual(4.5);
  });

  // One colour per meaning: the states and the accent must not look alike. The limit is that of a shipped theme.
  const states = ['info', 'ok', 'bad', 'warn', 'accent'];
  it.each(states.flatMap((a, i) => states.slice(i + 1).map((b) => [a, b])))('%s and %s are at least 0.10 apart in Oklab', (a, b) => {
    expect(apart(colour(a), colour(b))).toBeGreaterThanOrEqual(0.1);
  });

  it('prints the table of ratios', () => {
    const rows = [...texts.map((text) => `| ${text} ${token[text]} | ${grounds.map((ground) => ratio(colour(text), colour(ground)).toFixed(2)).join(' | ')} |`),
      `| running | ${grounds.map((ground) => ratio(running(), colour(ground)).toFixed(2)).join(' | ')} |`];
    console.info(`| Text | ${grounds.join(' | ')} |\n|---|---:|---:|---:|---:|\n${rows.join('\n')}\n`
      + `faint on ink-600 ${ratio(colour('faint'), colour('ink-600')).toFixed(2)}; accent-ink on accent ${ratio(colour('accent-ink'), colour('accent')).toFixed(2)}, on accent-hi ${ratio(colour('accent-ink'), colour('accent-hi')).toFixed(2)}; `
      + `line-strong ${grounds.map((ground) => ratio(colour('line-strong'), colour(ground)).toFixed(2)).join(' / ')}; focus on ink-700 ${ratio(colour('fg'), colour('ink-700')).toFixed(2)}`);
  });
});
