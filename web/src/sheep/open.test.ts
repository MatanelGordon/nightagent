import { fireEvent, render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { parseHash } from '../lib/router';
import Rail from '../shell/Rail.svelte';
import { goBack } from '../lib/ui/test-history';

const stillMedia = (reduce: boolean) =>
  vi.stubGlobal('matchMedia', (query: string) => ({ matches: reduce && query.includes('reduce'), media: query, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {} }));

// The hidden page opens through the same dynamic import as the logo; a test closes it so the next one starts clean.
async function opened() {
  const logo = screen.getByRole('link', { name: 'NightAgent' });
  await userEvent.click(logo);
  return { logo, page: await screen.findByRole('dialog', { name: 'Counting sheep' }, { timeout: 8000 }) };
}

describe('the sheep page', () => {
  beforeEach(() => { stillMedia(false); window.history.replaceState({ nightagentEntry: 1 }, '', '/#prompts'); });
  afterEach(async () => {
    vi.useRealTimers();
    if (screen.queryByRole('dialog')) await userEvent.click(screen.getByRole('button', { name: 'Back to work' }));
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  it('opens on a press of the logo, with the hash kept and the history entry marked', async () => {
    render(Rail, { route: parseHash('#prompts'), online: true });
    await opened();
    expect(window.location.hash).toBe('#prompts');
    expect(window.history.state).toMatchObject({ nightagentSheep: true, nightagentEntry: 1 });
  });

  it('does not open on a ctrl-click, which follows the link', async () => {
    render(Rail, { route: parseHash('#prompts'), online: true });
    const logo = screen.getByRole('link', { name: 'NightAgent' });
    logo.addEventListener('click', (event) => event.preventDefault()); // jsdom must not navigate
    await fireEvent.click(logo, { ctrlKey: true });
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('keeps the logo a link without a description', () => {
    render(Rail, { route: parseHash('#prompts'), online: true });
    const logo = screen.getByRole('link', { name: 'NightAgent' });
    expect(logo).toHaveAttribute('href', '#prompts');
    expect(logo).not.toHaveAttribute('aria-describedby');
  });

  it('mounts once when the logo is pressed twice', async () => {
    render(Rail, { route: parseHash('#prompts'), online: true });
    const { logo } = await opened();
    await fireEvent.click(logo);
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
    await fireEvent.click(logo);
    await vi.waitFor(() => expect(screen.getByRole('dialog')).toBeInTheDocument(), { timeout: 8000 });
    await fireEvent.click(screen.getByRole('button', { name: 'Sheep 1, asleep on its feet' }));
    await fireEvent.click(await screen.findByRole('button', { name: 'Sheep 1, awake' }));
    expect(await screen.findByRole('button', { name: 'Sheep 1, annoyed' })).toBeInTheDocument();
    await vi.advanceTimersByTimeAsync(9100);
    expect(screen.getByRole('button', { name: 'Sheep 1, awake' })).toBeInTheDocument();
    await vi.advanceTimersByTimeAsync(8000);
    expect(screen.getByRole('button', { name: 'Sheep 1, asleep on its feet' })).toBeInTheDocument();
  });

  it('draws the flat view here, without a sound switch, and stops its timers on close', async () => {
    const intervals = vi.spyOn(window, 'clearInterval');
    render(Rail, { route: parseHash('#prompts'), online: true });
    await opened();
    expect(screen.getByRole('img', { name: /Sheep jumping a fence/ })).toBeInTheDocument();
    expect(screen.queryByRole('switch')).toBeNull();
    await userEvent.click(screen.getByRole('button', { name: 'Back to work' }));
    expect(intervals).toHaveBeenCalled();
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
