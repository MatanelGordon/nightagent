import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { describe, expect, it } from 'vitest';

// Every pair of the palette in tokens.css, read as text, with the contrast that WCAG asks for. A pair under its
// limit is a fault of the palette: change the colour, not the limit.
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

const grounds = ['ink-950', 'ink-900', 'ink-800', 'ink-700'];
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

  it.each(['ink-950', 'ink-900', 'ink-800', 'ink-700'])('running on %s is at least 4.5', (ground) => {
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

  it('keeps the focus ring at 3 on a chosen thing, and it is the text colour', () => {
    expect(css).toContain('--color-focus: var(--color-fg)');
    expect(ratio(colour('fg'), colour('ink-700'))).toBeGreaterThanOrEqual(3);
  });

  it('keeps yellow for the warning: the accent is cool, not amber', () => {
    const [r, , b] = colour('accent');
    expect(b).toBeGreaterThan(r);
  });

  it('prints the table of ratios', () => {
    const rows = [...texts.map((text) => `| ${text} ${token[text]} | ${grounds.map((ground) => ratio(colour(text), colour(ground)).toFixed(2)).join(' | ')} |`),
      `| running | ${grounds.map((ground) => ratio(running(), colour(ground)).toFixed(2)).join(' | ')} |`];
    console.info(`| Text | ${grounds.join(' | ')} |\n|---|---:|---:|---:|---:|\n${rows.join('\n')}\n`
      + `faint on ink-600 ${ratio(colour('faint'), colour('ink-600')).toFixed(2)}; accent-ink on accent ${ratio(colour('accent-ink'), colour('accent')).toFixed(2)}, on accent-hi ${ratio(colour('accent-ink'), colour('accent-hi')).toFixed(2)}; `
      + `line-strong ${grounds.map((ground) => ratio(colour('line-strong'), colour(ground)).toFixed(2)).join(' / ')}; focus on ink-700 ${ratio(colour('fg'), colour('ink-700')).toFixed(2)}`);
  });
});
