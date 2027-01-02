import { readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';

describe('brand icon', () => {
  it('the sprite symbol i-moon-mark exists and takes its colours from the tokens', () => {
    const sprite = readFileSync('src/lib/ui/IconSprite.svelte', 'utf8');
    const symbol = /<symbol id="i-moon-mark"[^>]*>.*?<\/symbol>/s.exec(sprite)?.[0] ?? '';
    expect(symbol).toContain('viewBox=');
    expect(symbol).toContain('currentColor');
    expect(symbol).toContain('var(--color-accent)');
    expect(symbol).not.toMatch(/#[0-9a-fA-F]{3,8}\b|rgba?\(|hsla?\(|url\(/);
    expect(symbol).not.toMatch(/(?:fill|stroke)="(?!none|currentColor|var\()/);
  });

  it('favicon.svg is an SVG with a viewBox and no amber', () => {
    const svg = readFileSync('favicon.svg', 'utf8');
    expect(svg).toMatch(/^<svg\b[^>]*xmlns="http:\/\/www\.w3\.org\/2000\/svg"/);
    expect(svg).toMatch(/<svg\b[^>]*viewBox="0 0 \d+ \d+"/);
    expect(svg.trim().endsWith('</svg>')).toBe(true);
    expect(svg.toLowerCase()).not.toContain('#f2b84b');
  });
});
