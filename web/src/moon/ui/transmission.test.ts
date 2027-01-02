import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { readFileSync } from 'node:fs';
import { render } from '@testing-library/svelte';
import { moments } from './timing';
import { createTransmission } from './transmission';
import TransmissionFrame from './TransmissionFrame.svelte';

// jsdom has no Web Animations API. This one keeps the keyframes, and the test moves its time by hand.
class FakeAnimation {
  currentTime = 0; playbackRate = 1; playState = 'running'; onfinish: (() => void) | null = null;
  constructor(readonly element: Element, readonly frames: Keyframe[], readonly options: KeyframeAnimationOptions) {}
  get length() { return Number(this.options.duration); }
  // As in a browser: play() at the end of its way starts again at the other one.
  play() {
    if (this.playbackRate > 0 && (this.currentTime < 0 || this.currentTime >= this.length)) this.currentTime = 0;
    if (this.playbackRate < 0 && (this.currentTime <= 0 || this.currentTime > this.length)) this.currentTime = this.length;
    this.playState = 'running';
  }
  pause() { this.playState = 'paused'; }
  finish() { this.currentTime = this.playbackRate > 0 ? this.length : 0; this.playState = 'finished'; }
  cancel() { this.playState = 'idle'; }
  advance(ms: number) {
    if (this.playState !== 'running') return;
    this.currentTime = Math.min(this.length, Math.max(0, this.currentTime + ms * this.playbackRate));
    if (this.currentTime === (this.playbackRate > 0 ? this.length : 0)) { this.playState = 'finished'; this.onfinish?.(); }
  }
}

let made: FakeAnimation[], still: boolean;
const animate = function (this: Element, frames: Keyframe[], options: KeyframeAnimationOptions) {
  const one = new FakeAnimation(this, frames, options);
  made.push(one);
  return one;
} as unknown as Element['animate'];
const live = () => made.filter((one) => one.playState !== 'idle');
const pass = (seconds: number) => { for (const one of live()) one.advance(seconds * 1000); };

// The value of a property of an element at a moment, between the two keyframes around it.
function shown(selector: string, property: string, at: number): number {
  const one = live().find((item) => item.element.matches(selector) && property in item.frames[0])!;
  const next = Math.max(1, one.frames.findIndex((frame) => Number(frame.offset) >= at));
  const [a, b] = [one.frames[next - 1], one.frames[next]];
  const [from, to] = [a, b].map((frame) => Number(String(frame[property]).match(/-?[\d.]+(?:e-?\d+)?/)![0]));
  const part = (at - Number(a.offset)) / (Number(b.offset) - Number(a.offset));
  return from + (to - from) * part;
}

function setup(frame: 'beside' | 'inside' | 'none' = 'beside') {
  document.body.innerHTML = '<div class="moon-app"><div class="moon-page"><header></header><main></main></div></div>';
  const app = document.querySelector<HTMLElement>('.moon-app')!, layer = document.querySelector<HTMLElement>('.moon-page')!;
  if (frame !== 'none') render(TransmissionFrame, { target: frame === 'inside' ? layer : app });
  return { app, layer, effect: createTransmission(layer, { animate }) };
}
// What a promise has said so far: undefined while it waits.
function heard(promise: Promise<boolean>) {
  const answer: { value?: boolean } = {};
  void promise.then((value) => { answer.value = value; });
  return answer;
}
const settle = async () => { await Promise.resolve(); await Promise.resolve(); };

beforeEach(() => {
  made = []; still = false;
  vi.stubGlobal('matchMedia', (query: string) => ({ matches: still && query.includes('prefers-reduced-motion') }));
});
afterEach(() => { vi.unstubAllGlobals(); document.body.innerHTML = ''; });

describe('the moments of the transmission', () => {
  it('is a point, a line, an opening and then the page', () => {
    const { effect } = setup();
    void effect.open(1);
    const [point] = moments.point, [drawn, across] = moments.draw, [widen, wide] = moments.widen, [page] = moments.page;
    expect(shown('.tx-line', 'opacity', point)).toBe(0);
    expect(shown('.tx-line', 'opacity', moments.point[1])).toBe(1);
    expect(shown('.tx-line', 'transform', drawn)).toBeCloseTo(0.04);
    expect(shown('.tx-line', 'transform', across)).toBeCloseTo(1);
    expect(shown('.tx-line', 'opacity', wide)).toBe(0);
    for (const selector of ['.moon-page', '.tx-signal']) {
      expect(shown(selector, 'clipPath', widen), selector).toBeCloseTo(50);
      expect(shown(selector, 'clipPath', wide), selector).toBeCloseTo(46);
      expect(shown(selector, 'clipPath', 1), selector).toBeCloseTo(0);
    }
    expect(shown('.tx-signal', 'opacity', moments.clear[0])).toBe(1);
    expect(shown('.tx-signal', 'opacity', moments.clear[1])).toBeCloseTo(0);
    for (const part of ['header', 'main']) {
      expect(shown(part, 'opacity', page), part).toBe(0);
      expect(shown(part, 'opacity', 1), part).toBe(1);
    }
  });

  it('moves both edges with the opening, and hushes the names before the line begins', () => {
    const { effect } = setup();
    void effect.open(1);
    for (const at of [0.4, 0.5, 0.7, 1]) {
      const open = 50 - shown('.moon-page', 'clipPath', at);
      expect(shown('.tx-edge-top', 'transform', at)).toBeCloseTo(-open);
      expect(shown('.tx-edge-bottom', 'transform', at)).toBeCloseTo(open);
    }
    expect(shown('.moon-app', '--names', 0)).toBe(1);
    expect(shown('.moon-app', '--names', moments.hush[1])).toBe(0);
    expect(moments.hush[1]).toBeLessThan(moments.point[0]);
  });

  it('gives a browser keyframes it accepts: from 0 to 1, in order, and filled on both sides', () => {
    const { effect } = setup();
    void effect.open(1);
    for (const { frames, options } of made) {
      const offsets = frames.map((frame) => Number(frame.offset));
      expect(offsets[0]).toBe(0);
      expect(offsets.at(-1)).toBe(1);
      expect(offsets).toEqual([...offsets].sort((a, b) => a - b));
      expect(options.fill).toBe('both');
    }
  });

  it('writes no word on the line', () => {
    const { app } = setup();
    const frame = app.querySelector('.tx')!;
    expect(frame.textContent?.trim()).toBe('');
    expect(frame.getAttribute('aria-hidden')).toBe('true');
    for (const part of ['signal', 'noise', 'edge', 'line']) expect(frame.querySelector(`.tx-${part}`), part).not.toBeNull();
  });
});

describe('opening and closing', () => {
  it.each([0.5, 0.8, 1.5])('takes the %s seconds it is given, both ways', async (seconds) => {
    const { effect } = setup();
    const opened = heard(effect.open(seconds));
    pass(seconds * 0.5); await settle();
    expect(effect.progress()).toBeCloseTo(0.5);
    expect(opened.value).toBeUndefined();
    pass(seconds * 0.51); await settle();
    expect(opened.value).toBe(true);
    expect(effect.progress()).toBe(1);

    const closed = heard(effect.close(seconds));
    pass(seconds * 0.25); await settle();
    expect(effect.progress()).toBeCloseTo(0.75);
    expect(closed.value).toBeUndefined();
    pass(seconds * 0.76); await settle();
    expect(closed.value).toBe(true);
    expect(effect.progress()).toBe(0);
  });

  it('closes from the whole page after a reset', async () => {
    const { effect } = setup();
    void effect.open(1); pass(1); effect.reset();
    const closed = heard(effect.close(0.4));
    expect(effect.progress()).toBe(1);
    pass(0.41); await settle();
    expect(closed.value).toBe(true);
  });

  it('turns around in the middle of opening', async () => {
    const { effect } = setup();
    const opened = heard(effect.open(1));
    pass(0.6);
    const closed = heard(effect.close(0.5)); await settle();
    expect(opened.value).toBe(false);
    expect(effect.progress()).toBeCloseTo(0.6);
    pass(0.1);
    expect(effect.progress()).toBeCloseTo(0.4);
    pass(0.25); await settle();
    expect(closed.value).toBe(true);
    expect(effect.progress()).toBe(0);
  });

  it('turns around in the middle of closing, and again', async () => {
    const { effect } = setup();
    void effect.open(1); pass(1);
    const closed = heard(effect.close(1));
    pass(0.3);
    const opened = heard(effect.open(1)); await settle();
    expect(closed.value).toBe(false);
    pass(0.1);
    const again = heard(effect.close(1)); await settle();
    expect(opened.value).toBe(false);
    expect(effect.progress()).toBeCloseTo(0.8);
    pass(0.9); await settle();
    expect(again.value).toBe(true);
  });

  it('is home at once when it is turned around before it began', async () => {
    const { effect } = setup();
    void effect.open(1);
    const closed = heard(effect.close(1)); await settle();
    expect(closed.value).toBe(true);
    expect(effect.progress()).toBe(0);
  });

  it('answers both callers that ask for the same way', async () => {
    const { effect } = setup();
    const first = heard(effect.open(1)); pass(0.5);
    const second = heard(effect.open(1)); pass(0.51); await settle();
    expect([first.value, second.value]).toEqual([true, true]);
  });
});

describe('finish, seek and reset', () => {
  it('finish jumps to the end of the way it is on', async () => {
    const { effect } = setup();
    const opened = heard(effect.open(1)); pass(0.2); effect.finish(); await settle();
    expect(opened.value).toBe(true);
    expect(effect.progress()).toBe(1);
    const closed = heard(effect.close(1)); pass(0.2); effect.finish(); await settle();
    expect(closed.value).toBe(true);
    expect(effect.progress()).toBe(0);
  });

  it('seek stops at a moment, and open goes on from there', async () => {
    const { effect } = setup();
    effect.seek(0.5);
    expect(effect.progress()).toBe(0.5);
    expect(live().length).toBeGreaterThan(0);
    pass(5);
    expect(effect.progress()).toBe(0.5);
    const opened = heard(effect.open(1)); pass(0.4); await settle();
    expect(effect.progress()).toBeCloseTo(0.9);
    expect(opened.value).toBeUndefined();
    effect.seek(7);
    expect(effect.progress()).toBe(1);
  });

  it('reset takes every animation away and leaves no inline style', async () => {
    const { app, effect } = setup();
    const opened = heard(effect.open(1)); pass(0.5); effect.reset(); await settle();
    expect(opened.value).toBe(false);
    expect(live()).toHaveLength(0);
    expect(effect.progress()).toBe(0);
    for (const element of [app, ...app.querySelectorAll('*')]) expect(element.hasAttribute('style'), element.className).toBe(false);
  });
});

describe('without the whole effect', () => {
  it('fades the layer when the frame is missing', async () => {
    const { effect, layer } = setup('none');
    const opened = heard(effect.open(0.5));
    expect(made.map(({ element, frames }) => [element, Object.keys(frames[0]).sort()])).toEqual([[layer, ['offset', 'opacity']]]);
    pass(0.51); await settle();
    expect(opened.value).toBe(true);
  });

  it('only fades, for 180 ms at most, with reduced motion', async () => {
    still = true;
    const { effect, layer } = setup();
    const opened = heard(effect.open(1.5));
    expect(made).toHaveLength(1);
    expect(made[0].element).toBe(layer);
    expect('opacity' in made[0].frames[0]).toBe(true);
    pass(0.181); await settle();
    expect(opened.value).toBe(true);
    const closed = heard(effect.close(0.1)); pass(0.101); await settle();
    expect(closed.value).toBe(true);
  });

  it('becomes the fade when reduced motion is turned on while a page is open', () => {
    const { effect, layer } = setup();
    void effect.open(1); pass(1);
    still = true;
    void effect.close(1);
    expect(live()).toHaveLength(1);
    expect(live()[0].element).toBe(layer);
    expect(effect.progress()).toBe(1);
  });

  it('keeps the line in sight when the frame is inside the layer', () => {
    const { effect, layer } = setup('inside');
    void effect.open(1);
    const clip = live().find((one) => one.element === layer && 'clipPath' in one.frames[0])!;
    expect(String(clip.frames.find((frame) => Number(frame.offset) >= moments.point[0])!.clipPath)).toContain('1px');
    expect(live().filter((one) => one.element.matches('.tx') && 'opacity' in one.frames[0])).toHaveLength(0);
  });

  it('is there at once in a browser that cannot animate', async () => {
    const { layer } = setup();
    const opened = heard(createTransmission(layer).open(1)); await settle();
    expect(opened.value).toBe(true);
  });
});

describe('the styles', () => {
  const css = readFileSync('src/moon/ui/transmission.css', 'utf8');
  it('take every colour from a token or the stone', () => {
    expect(css).not.toMatch(/#[0-9a-f]{3,8}\b|rgba?\(|hsla?\(|\bwhite\b|\bblack\b/i);
    expect(css).toContain('pointer-events: none');
  });
  it('apply to nothing but the frame', () => {
    const rules = [...css.replace(/\/\*[\s\S]*?\*\//g, '').matchAll(/([^{}]+)\{/g)].map((match) => match[1].trim());
    for (const rule of rules.filter((name) => !name.startsWith('@'))) for (const part of rule.split(/,(?![^(]*\))/)) expect(part).toMatch(/\.tx/);
  });
});
