// The parts of Moon mode together: the real home in its plain view, a fake transmission and a stub page.
import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import type { ComponentType } from 'svelte';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { RouteID } from '../lib/router';
import type { PageLoader } from '../lib/router/page-view';
import MoonApp from './MoonApp.svelte';
import { saveOptions } from './options';
import StubPage from './PageHarness.svelte';

vi.mock('../lib/page-reads', async (original) => ({ ...await original<object>(), readStatus: vi.fn(async () => ({ healthy: true, runs: [], timezone: 'UTC' })) }));

const loaders = Object.fromEntries(['prompts', 'runs', 'schedules', 'logs', 'settings'].map((id) => [id, async () => ({ default: StubPage as unknown as ComponentType })])) as unknown as Record<RouteID, PageLoader>;
const phase = () => document.querySelector('.moon-app')?.getAttribute('data-phase');
const inPhase = (name: string) => waitFor(() => expect(phase()).toBe(name));
const moon = (id: string) => document.querySelector<HTMLElement>(`[data-moon="${id}"]`)!;
const escape = () => fireEvent.keyDown(document.activeElement ?? document.body, { key: 'Escape' });

// As the real one: a way ends with true, and with false when the other way is asked for before.
function fakeTransmission() {
  const calls: string[] = [];
  let answer: ((arrived: boolean) => void) | null = null;
  const end = (arrived: boolean) => { const now = answer; answer = null; now?.(arrived); };
  const way = (name: string) => (seconds: number) => { calls.push(`${name} ${seconds}`); end(false); return new Promise<boolean>((done) => { answer = done; }); };
  const effect = { open: way('open'), close: way('close'), finish: () => { calls.push('finish'); end(true); }, reset: () => { calls.push('reset'); end(false); }, progress: () => 0.5, seek: () => undefined };
  return { calls, arrive: () => end(true), of: vi.fn(() => effect) };
}

let fake: ReturnType<typeof fakeTransmission>;
function show(address = '/?ui=moon&nowebgl') {
  window.history.replaceState(null, '', address);
  return render(MoonApp, { loaders, transmissionOf: fake.of });
}

beforeEach(() => {
  window.scrollTo = vi.fn() as never;
  fake = fakeTransmission();
  saveOptions({ still: false, speed: 'normal', look: 2, plain: false });
});

describe('the transmission', () => {
  it('opens a page, is taken away at rest, and is shorter from the second page on', async () => {
    show();
    expect(document.querySelectorAll('.tx')).toHaveLength(1);
    await fireEvent.click(moon('runs'));
    await waitFor(() => expect(fake.calls).toEqual(['open 0.8']));
    expect(phase()).toBe('opening');
    expect(document.querySelector<HTMLElement>('.moon-app')!.style.getPropertyValue('--stone')).toMatch(/^#/);
    fake.arrive();
    await inPhase('page');
    await waitFor(() => expect(fake.calls).toEqual(['open 0.8', 'reset']));
    await waitFor(() => expect(document.getElementById('moon-page-title')).toHaveFocus());

    await escape();
    await waitFor(() => expect(fake.calls.at(-1)).toBe('close 0.35'));
    fake.arrive();
    await inPhase('home');
    await waitFor(() => expect(moon('runs')).toHaveFocus());
    expect(fake.calls.at(-1)).toBe('reset');

    await fireEvent.click(moon('logs'));
    await waitFor(() => expect(fake.calls.at(-1)).toBe('open 0.5'));
    expect(fake.of).toHaveBeenCalledTimes(2); // each layer has its own
    fake.arrive();
    await inPhase('page');
  });

  it('turns around when Escape comes during the opening', async () => {
    show();
    await fireEvent.click(moon('runs'));
    await waitFor(() => expect(fake.calls).toEqual(['open 0.8']));
    await escape();
    await waitFor(() => expect(fake.calls).toEqual(['open 0.8', 'close 0.35']));
    expect(phase()).toBe('closing');
    expect(fake.of).toHaveBeenCalledOnce();
    fake.arrive();
    await inPhase('home');
    await waitFor(() => expect(moon('runs')).toHaveFocus());
    expect(document.querySelector('[data-moon-page]')).toBeNull();
  });

  it('jumps to its end in a hidden tab, where no animation would end', async () => {
    show();
    await fireEvent.click(moon('runs'));
    await waitFor(() => expect(fake.calls).toEqual(['open 0.8']));
    Object.defineProperty(document, 'hidden', { configurable: true, get: () => true });
    document.dispatchEvent(new Event('visibilitychange'));
    Reflect.deleteProperty(document, 'hidden');
    await inPhase('page');
    expect(fake.calls).toContain('finish');
  });

  it.each([
    ['the option', () => saveOptions({ still: true })],
    ['the system', () => { saveOptions({ still: null }); vi.stubGlobal('matchMedia', (query: string) => ({ matches: query.includes('reduce'), addEventListener() {}, removeEventListener() {} })); }]
  ])('is never made with reduced motion by %s', async (_, prepare) => {
    prepare();
    show();
    await fireEvent.click(moon('runs'));
    await inPhase('page');
    await escape();
    await inPhase('home');
    expect(fake.of).not.toHaveBeenCalled();
    vi.unstubAllGlobals();
  });
});

describe('the fade of reduced motion', () => {
  it('begins at nothing for every page, not only for the first', async () => {
    const drawn: unknown[] = [];
    const animate = vi.fn((frames: Keyframe[]) => { drawn.push(frames.map((frame) => String(frame.opacity))); return { cancel() {} } as unknown as Animation; });
    Object.defineProperty(Element.prototype, 'animate', { configurable: true, value: animate });
    try {
      saveOptions({ still: true });
      show();
      for (const id of ['runs', 'logs']) {
        await fireEvent.click(moon(id));
        await inPhase('page');
        await escape();
        await inPhase('home');
      }
      expect(drawn).toEqual([['0', '1'], ['1', '0'], ['0', '1'], ['1', '0']]);
    } finally { Reflect.deleteProperty(Element.prototype, 'animate'); }
  });
});

describe('the gear', () => {
  it('opens its panel over the home, closes with Escape and has the focus again', async () => {
    show();
    const gear = screen.getByRole('button', { name: 'Settings' });
    moon('logs').focus(); // Safari leaves the focus there when the gear is pressed
    await fireEvent.click(gear);
    expect(await screen.findByRole('dialog', { name: 'Settings' })).toBeInTheDocument();
    expect(phase()).toBe('home');
    await escape();
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    await waitFor(() => expect(gear).toHaveFocus());
    expect(phase()).toBe('home');
  });

  it('leads to all settings in the layer, and back to the gear', async () => {
    saveOptions({ still: true });
    show();
    await fireEvent.click(screen.getByRole('button', { name: 'Settings' }));
    await fireEvent.click(await screen.findByRole('link', { name: 'All settings' }));
    await inPhase('page');
    expect(window.location.hash).toBe('#settings');
    expect(screen.queryByRole('dialog')).toBeNull();
    await escape();
    await inPhase('home');
    await waitFor(() => expect(screen.getByRole('button', { name: 'Settings' })).toHaveFocus());
  });
});
