import { readFileSync } from 'node:fs';
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { editorTheme, hexOf } from '../../logs/engine/editor-theme';
import { builtInTheme, matchBrowserFrame, showTheme } from '.';

const sheets = () => [...document.querySelectorAll<HTMLLinkElement>('link[data-theme-sheet]')];
const names = () => sheets().map((sheet) => sheet.dataset.themeName);

beforeEach(() => { document.head.innerHTML = '<meta name="theme-color" content="#080c18">'; document.body.innerHTML = '<link rel="stylesheet" href="./theme.css" data-theme-sheet>'; });
afterEach(() => { document.documentElement.removeAttribute('style'); });

describe('the theme of the page', () => {
  it('links the sheet that the service answers in the head, so the first paint has the theme', () => {
    const head = readFileSync('index.html', 'utf8').split('</head>')[0];
    expect(head).toContain('<link rel="stylesheet" href="./theme.css" data-theme-sheet>');
  });

  it('shows another theme beside the sheet before, which leaves only when the new one has arrived', () => {
    showTheme('cyber');
    expect(names()).toEqual([undefined, 'cyber']);
    expect(sheets()[1].getAttribute('href')).toBe('./theme.css?name=cyber');
    showTheme('cyber');
    expect(sheets()).toHaveLength(2);
    sheets()[1].dispatchEvent(new Event('load'));
    expect(names()).toEqual(['cyber']);
  });

  it('shows the built-in look by its empty name, and keeps the sheet before when the new one fails', () => {
    showTheme('');
    expect(sheets()[1].getAttribute('href')).toBe('./theme.css?name=');
    sheets()[1].dispatchEvent(new Event('error'));
    expect(names()).toEqual([undefined]);
  });

  it('keeps the last of several themes that were chosen quickly', () => {
    showTheme('cyber');
    showTheme('christmas');
    const [, first, second] = sheets();
    second.dispatchEvent(new Event('load'));
    first.dispatchEvent(new Event('load'));
    expect(names()).toEqual(['christmas']);
  });

  it('gives the frame of the browser the ground of the page', () => {
    document.documentElement.style.setProperty('--color-ink-900', '#040704');
    matchBrowserFrame();
    expect(document.querySelector('meta[name="theme-color"]')?.getAttribute('content')).toBe('#040704');
  });

  it('knows the built-in look as the style sheets say it', () => {
    const css = readFileSync('src/tokens.css', 'utf8') + readFileSync('src/app.css', 'utf8');
    const value = (name: string) => new RegExp(`${name}: ([^;]+);`).exec(css)?.[1];
    expect(builtInTheme.colors).toEqual({ ground: value('--color-ink-900'), panel: value('--color-ink-800'), text: value('--color-fg'), accent: value('--color-accent') });
    expect(builtInTheme.radius).toBe(value('--radius-ctl'));
  });
});

describe('the colours of the SQL editor', () => {
  it('reads what a browser answers for a colour', () => {
    expect(hexOf('rgb(143, 220, 255)')).toBe('8FDCFF');
    expect(hexOf('color(srgb 0.0314 0.0471 0.0941)')).toBe('080C18');
    expect(hexOf('')).toBeUndefined();
    expect(hexOf('var(--color-accent)')).toBeUndefined();
  });

  it('takes a colour of the page, and the built-in one where it cannot be worked out', () => {
    const theme = editorTheme();
    expect(theme.colors['editor.background']).toBe('#0A0F1C');
    expect(theme.rules.find((rule) => rule.token === 'comment')).toEqual({ token: 'comment', foreground: '9BA8CD', fontStyle: 'italic' });
    expect(document.body.querySelector('i')).toBeNull();
  });
});
