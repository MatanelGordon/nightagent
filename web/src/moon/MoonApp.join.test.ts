// The parts of Moon mode together: the real home in its plain view, a fake transmission and a stub page.
import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import type { ComponentType } from 'svelte';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { RouteID } from '../lib/router';
import type { PageLoader } from '../lib/router/page-view';
// Loaded with this file, so the import() of the logo has nothing left to fetch.
import '../sheep/open';
import { goBack, goForward } from '../lib/ui/test-history';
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

describe('the sheep behind the logo', () => {
  const sheep = () => screen.queryByRole('dialog', { name: 'Counting sheep' });
  const settled = () => new Promise((done) => setTimeout(done, 50));
  async function openSheep() {
    const logo = screen.getByRole('button', { name: 'NightAgent' });
    logo.focus();
    await fireEvent.click(logo, { detail: 1 });
    await fireEvent.click(logo, { detail: 2 });
    await waitFor(() => expect(sheep()).not.toBeNull());
    return logo;
  }

  it.each([['Escape', escape], ['the browser Back', goBack]])('open over the home and close with %s, and no page opens or closes', async (_, leave) => {
    show();
    const address = window.location.href;
    const logo = await openSheep();
    expect(window.history.state.nightagentSheep).toBe(true);
    await leave();
    await waitFor(() => expect(sheep()).toBeNull());
    await waitFor(() => expect(window.history.state?.nightagentSheep).toBeFalsy());
    await settled();
    expect(phase()).toBe('home');
    expect(document.querySelector('[data-moon-page]')).toBeNull();
    expect(window.location.href).toBe(address);
    expect(fake.calls).toEqual([]);
    expect(logo).toHaveFocus();
  });

  it('do not open on a plain click, which stays on the home', async () => {
    show();
    const address = window.location.href;
    await fireEvent.click(screen.getByRole('button', { name: 'NightAgent' }), { detail: 1 });
    await new Promise((done) => setTimeout(done, 400));
    expect(sheep()).toBeNull();
    expect(phase()).toBe('home');
    expect(window.location.href).toBe(address);
    expect(screen.getByRole('button', { name: 'NightAgent' })).toHaveAttribute('aria-current', 'page');
  });

  it('open on a long press and keep the address', async () => {
    show();
    const address = window.location.href;
    const logo = screen.getByRole('button', { name: 'NightAgent' });
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    try {
      logo.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true, isPrimary: true, pointerId: 1, pointerType: 'touch', button: 0 }));
      vi.advanceTimersByTime(600);
    } finally {
      vi.useRealTimers();
    }
    await waitFor(() => expect(sheep()).not.toBeNull());
    window.dispatchEvent(new PointerEvent('pointerup', { pointerId: 1 }));
    expect(window.location.href).toBe(address);
    await escape();
    await waitFor(() => expect(sheep()).toBeNull());
  });

  // A page can open the sheep as well: the page stays under them, and Escape and Back close the sheep alone.
  it.each([['Escape', escape], ['the browser Back', goBack]])('opened over a page close with %s and leave the page', async (_, leave) => {
    saveOptions({ still: true });
    show();
    await fireEvent.click(moon('runs'));
    await inPhase('page');
    const address = window.location.href;
    const logo = within(document.querySelector<HTMLElement>('[data-moon-page]')!).getByRole('button', { name: 'NightAgent' });
    await fireEvent.click(logo, { detail: 1 });
    await fireEvent.click(logo, { detail: 2 });
    await waitFor(() => expect(sheep()).not.toBeNull());
    await leave();
    await waitFor(() => expect(sheep()).toBeNull());
    await settled();
    expect(phase()).toBe('page');
    expect(window.location.href).toBe(address);
    expect(window.history.state?.nightagentSheep).toBeFalsy();
    await waitFor(() => expect(logo).toHaveFocus());
    // The logo still leads home, without another entry in the history.
    const length = window.history.length;
    await fireEvent.click(logo, { detail: 1 });
    await inPhase('home');
    expect(window.location.hash).toBe('');
    expect(window.history.length).toBe(length);
  });

  it.each([['Escape', escape], ['the browser Back', goBack]])('closed with %s, leave the step back home to a page that replaced its address', async (_, leave) => {
    saveOptions({ still: true });
    show();
    await fireEvent.click(moon('runs'));
    await inPhase('page');
    window.history.replaceState(window.history.state, '', '#prompts/waiting');
    const logo = within(document.querySelector<HTMLElement>('[data-moon-page]')!).getByRole('button', { name: 'NightAgent' });
    await fireEvent.click(logo, { detail: 1 });
    await fireEvent.click(logo, { detail: 2 });
    await waitFor(() => expect(sheep()).not.toBeNull());
    await leave();
    await waitFor(() => expect(window.history.state?.nightagentSheep).toBeFalsy());
    await settled();
    const back = vi.spyOn(window.history, 'back');
    await fireEvent.click(screen.getByRole('button', { name: 'Back to the moon' }));
    expect(back).toHaveBeenCalledOnce();
    back.mockRestore();
    await inPhase('home');
    expect(window.location.hash).toBe('');
  });

  it('do not swallow the way home after Back and Forward over a page', async () => {
    saveOptions({ still: true });
    show();
    await fireEvent.click(moon('runs'));
    await inPhase('page');
    const logo = within(document.querySelector<HTMLElement>('[data-moon-page]')!).getByRole('button', { name: 'NightAgent' });
    await fireEvent.click(logo, { detail: 1 });
    await fireEvent.click(logo, { detail: 2 });
    await waitFor(() => expect(sheep()).not.toBeNull());
    await goBack();
    await waitFor(() => expect(sheep()).toBeNull());
    await goForward();
    expect(window.history.state.nightagentSheep).toBe(true);
    await fireEvent.click(screen.getByRole('button', { name: 'Back to the moon' }));
    await inPhase('home');
    expect(window.location.hash).toBe('');
  });

  it('leave the way to a page and back as it was', async () => {
    saveOptions({ still: true });
    show();
    await openSheep();
    await escape();
    await waitFor(() => expect(window.history.state?.nightagentSheep).toBeFalsy());
    await fireEvent.click(moon('runs'));
    await inPhase('page');
    expect(window.history.state.nightagentSheep).toBeUndefined();
    await escape();
    await inPhase('home');
    expect(window.location.hash).toBe('');
  });
});
