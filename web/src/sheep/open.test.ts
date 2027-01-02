import { fireEvent, render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { parseHash } from '../lib/router';
import Rail from '../shell/Rail.svelte';
import { goBack } from '../lib/ui/test-history';
// Loaded with this file, so the import() of the logo has nothing left to fetch and no test waits for it under load.
import './open';

const stillMedia = (reduce: boolean) =>
  vi.stubGlobal('matchMedia', (query: string) => ({ matches: reduce && query.includes('reduce'), media: query, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {} }));

// The hidden page opens through the same dynamic import as the logo; a test closes it so the next one starts clean.
async function opened() {
  const logo = screen.getByRole('link', { name: 'NightAgent' });
  await userEvent.dblClick(logo);
  return { logo, page: await screen.findByRole('dialog', { name: 'Counting sheep' }) };
}

describe('the sheep page', () => {
  beforeEach(() => { stillMedia(false); window.history.replaceState({ nightagentEntry: 1 }, '', '/#prompts'); });
  afterEach(async () => {
    vi.useRealTimers();
    if (screen.queryByRole('dialog')) await userEvent.click(screen.getByRole('button', { name: 'Back to work' }));
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  it('opens on a double-click on the logo, with the hash kept and the history entry marked', async () => {
    render(Rail, { route: parseHash('#prompts'), online: true });
    await opened();
    expect(window.location.hash).toBe('#prompts');
    expect(window.history.state).toMatchObject({ nightagentSheep: true, nightagentSheepAt: window.location.href, nightagentEntry: 1 });
  });

  it('tells the opener when the page closes', async () => {
    const { openSheep } = await import('./open');
    const closed = vi.fn();
    await openSheep(closed);
    const page = await screen.findByRole('dialog', { name: 'Counting sheep' });
    expect(page).toBeVisible();
    expect(closed).not.toHaveBeenCalled();
    await userEvent.click(screen.getByRole('button', { name: 'Back to work' }));
    expect(closed).toHaveBeenCalledOnce();
  });

  it('does not open on a ctrl-click, which follows the link', async () => {
    render(Rail, { route: parseHash('#prompts'), online: true });
    const logo = screen.getByRole('link', { name: 'NightAgent' });
    logo.addEventListener('click', (event) => event.preventDefault()); // jsdom must not navigate
    await fireEvent.click(logo, { ctrlKey: true });
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('goes to the main page on a plain click and opens no sheep', async () => {
    window.history.replaceState({ nightagentEntry: 1 }, '', '/#settings');
    render(Rail, { route: parseHash('#settings'), online: true });
    await userEvent.click(screen.getByRole('link', { name: 'NightAgent' }));
    await vi.waitFor(() => expect(window.location.hash).toBe('#prompts'));
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('opens on Shift+Enter and keeps the address', async () => {
    render(Rail, { route: parseHash('#prompts'), online: true });
    const logo = screen.getByRole('link', { name: 'NightAgent' });
    logo.focus();
    await userEvent.keyboard('{Shift>}{Enter}{/Shift}');
    expect(await screen.findByRole('dialog', { name: 'Counting sheep' })).toBeVisible();
    expect(window.location.hash).toBe('#prompts');
  });

  it('opens on a long press', async () => {
    render(Rail, { route: parseHash('#prompts'), online: true });
    const logo = screen.getByRole('link', { name: 'NightAgent' });
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    logo.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true, isPrimary: true, pointerId: 1, pointerType: 'mouse', button: 0 }));
    vi.advanceTimersByTime(600);
    vi.useRealTimers();
    expect(await screen.findByRole('dialog', { name: 'Counting sheep' })).toBeVisible();
    window.dispatchEvent(new PointerEvent('pointerup', { pointerId: 1 }));
    expect(window.location.hash).toBe('#prompts');
  });

  it('keeps the logo a link without a description', () => {
    render(Rail, { route: parseHash('#prompts'), online: true });
    const logo = screen.getByRole('link', { name: 'NightAgent' });
    expect(logo).toHaveAttribute('href', '#prompts');
    expect(logo).not.toHaveAttribute('aria-describedby');
  });

  it('mounts once when the logo is double-clicked twice', async () => {
    render(Rail, { route: parseHash('#prompts'), online: true });
    const { logo } = await opened();
    await fireEvent.click(logo, { detail: 1 });
    await fireEvent.click(logo, { detail: 2 });
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(screen.getAllByRole('dialog')).toHaveLength(1);
  });

  it('closes with Escape, takes its history entry back and gives the focus to the logo', async () => {
    render(Rail, { route: parseHash('#prompts'), online: true });
    const { logo } = await opened();
    const before = window.history.length;
    await userEvent.keyboard('{Escape}');
    expect(screen.queryByRole('dialog')).toBeNull();
    await vi.waitFor(() => expect(window.history.state?.nightagentSheep).toBeFalsy());
    expect(window.history.length).toBe(before);
    await vi.waitFor(() => expect(logo).toHaveFocus());
  });

  it('closes with the button Back to work', async () => {
    render(Rail, { route: parseHash('#prompts'), online: true });
    await opened();
    expect(screen.getByRole('button', { name: 'Back to work' })).toHaveFocus();
    await userEvent.click(screen.getByRole('button', { name: 'Back to work' }));
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('closes with the browser Back', async () => {
    render(Rail, { route: parseHash('#prompts'), online: true });
    await opened();
    await goBack();
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(window.history.state?.nightagentSheep).toBeFalsy();
  });

  it('closes with the browser Back also when the entry below carries the mark (after a reload of the sheep)', async () => {
    window.history.replaceState({ nightagentEntry: 1, nightagentSheep: true }, '', '/#prompts');
    render(Rail, { route: parseHash('#prompts'), online: true });
    await opened();
    await goBack();
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('names every sheep with its mood word and raises it on a poke', async () => {
    render(Rail, { route: parseHash('#prompts'), online: true });
    await opened();
    expect(screen.getAllByRole('button', { name: /^Sheep \d, / })).toHaveLength(5);
    const third = screen.getByRole('button', { name: 'Sheep 3, asleep on its feet' });
    third.focus();
    await userEvent.keyboard('{Enter}');
    expect(screen.getByRole('button', { name: 'Sheep 3, awake' })).toBeInTheDocument();
    await userEvent.keyboard(' ');
    expect(screen.getByRole('button', { name: 'Sheep 3, annoyed' })).toBeInTheDocument();
    expect(screen.getByRole('status')).toHaveTextContent('Sheep 3 is annoyed.');
  });

  it('calms a sheep down by one level every 8 seconds', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval', 'Date'] });
    render(Rail, { route: parseHash('#prompts'), online: true });
    const logo = screen.getByRole('link', { name: 'NightAgent' });
    await fireEvent.click(logo, { detail: 1 });
    await fireEvent.click(logo, { detail: 2 });
    await vi.waitFor(() => expect(screen.getByRole('dialog')).toBeInTheDocument());
    await fireEvent.click(screen.getByRole('button', { name: 'Sheep 1, asleep on its feet' }));
    await fireEvent.click(await screen.findByRole('button', { name: 'Sheep 1, awake' }));
    expect(await screen.findByRole('button', { name: 'Sheep 1, annoyed' })).toBeInTheDocument();
    await vi.advanceTimersByTimeAsync(9100);
    expect(screen.getByRole('button', { name: 'Sheep 1, awake' })).toBeInTheDocument();
    await vi.advanceTimersByTimeAsync(8000);
    expect(screen.getByRole('button', { name: 'Sheep 1, asleep on its feet' })).toBeInTheDocument();
  });

  it('draws the flat view here, without a sound switch, and stops its timers on close', async () => {
    const frames = new Map<number, FrameRequestCallback>();
    let id = 0;
    vi.stubGlobal('requestAnimationFrame', (call: FrameRequestCallback) => { frames.set(++id, call); return id; });
    vi.stubGlobal('cancelAnimationFrame', (frame: number) => { frames.delete(frame); });
    const intervals = vi.spyOn(window, 'clearInterval');
    render(Rail, { route: parseHash('#prompts'), online: true });
    await opened();
    expect(screen.getByRole('img', { name: /Sheep jumping a fence/ })).toBeInTheDocument();
    expect(screen.queryByRole('switch')).toBeNull();
    expect(frames.size).toBe(1);
    intervals.mockClear();
    await userEvent.click(screen.getByRole('button', { name: 'Back to work' }));
    expect(intervals).toHaveBeenCalled();
    expect(frames.size).toBe(0);
  });

  it('stands the sheep still in a row when motion is reduced', async () => {
    stillMedia(true);
    render(Rail, { route: parseHash('#prompts'), online: true });
    await opened();
    expect(screen.getByText(/the sheep stand still/)).toBeInTheDocument();
    expect(screen.queryByText(/Sheep that jumped/)).toBeNull();
    const img = screen.getByRole('img', { name: /Sheep jumping a fence/ });
    expect(img.querySelectorAll('g.sheep-hit')).toHaveLength(5);
    expect(img.querySelectorAll('path')).toHaveLength(5); // five closed eyes
  });
});
