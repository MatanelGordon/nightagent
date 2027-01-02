import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { tick, type ComponentType } from 'svelte';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { RouteID } from '../lib/router';
import type { PageLoader } from '../lib/router/page-view';
import NotFoundPage from '../pages/notfound/NotFoundPage.svelte';
import { goBack } from '../lib/ui/test-history';
import MoonApp from './MoonApp.svelte';
import StubHome from './HomeHarness.svelte';
import StubPage from './PageHarness.svelte';
import { log, stub } from './harness';
import { saveOptions } from './options';

const readStatus = vi.hoisted(() => vi.fn());
const readRuns = vi.hoisted(() => vi.fn());
vi.mock('../lib/page-reads', async (original) => ({ ...await original<object>(), readStatus, readRuns }));

const page = async () => ({ default: StubPage as unknown as ComponentType });
const loaders = Object.fromEntries(
  ['runs', 'run', 'step', 'report', 'page', 'night', 'prompts', 'schedules', 'schedule-new', 'schedule', 'schedule-edit', 'settings', 'logs', 'logs-run', 'logs-step'].map((id) => [id, vi.fn(page)])
) as unknown as Record<RouteID, PageLoader>;
loaders['not-found'] = async () => ({ default: NotFoundPage });

const phase = () => document.querySelector('.moon-app')?.getAttribute('data-phase');
const layer = () => document.querySelector<HTMLElement>('[data-moon-page]');
const title = () => document.getElementById('moon-page-title')!;
const named = () => title().textContent!.replace(/\s+/g, ' ').trim();
const query = () => new URLSearchParams(window.location.search);
const moon = (id: string) => document.querySelector<HTMLElement>(`[data-moon="${id}"]`)!;
const atHome = () => waitFor(() => expect(phase()).toBe('home'));
const onPage = () => waitFor(() => { expect(phase()).toBe('page'); expect(screen.getByTestId('stub-page')).toBeInTheDocument(); });
const settled = () => new Promise((done) => setTimeout(done, 30));
const press = (target: Element | Window, init = {}) => fireEvent.keyDown(target, { key: 'Escape', ...init });

function show(address = '/?ui=moon') {
  window.history.replaceState(window.history.state, '', address);
  return render(MoonApp, { loaders, homeView: StubHome as never });
}
async function openRuns() {
  show();
  await fireEvent.click(moon('runs'));
  await onPage();
}

// Each test begins on an entry of its own that no moon has marked.
let count = 0;
beforeEach(async () => {
  window.scrollTo = vi.fn() as never;
  // Reduced motion: pages fade for 180 ms. MoonApp.join.test.ts has the transmission.
  saveOptions({ still: true });
  Object.assign(stub, { dirty: false, go: null, asked: 0 });
  log.length = 0;
  const finished = '2026-12-21T22:45:00Z';
  readRuns.mockReset().mockResolvedValue({ items: [{ id: 'r1', started: finished, finished, steps: [{ name: 'review.md', started: finished, finished, report: 'ready', events: [] }] }], next_cursor: null });
  readStatus.mockReset().mockResolvedValue({ healthy: true, runs: [], timezone: 'UTC' });
  Object.values(loaders).forEach((load) => vi.isMockFunction(load) && load.mockClear());
  window.location.hash = `#start-${count++}`;
  await settled();
  window.history.replaceState({ nightagentEntry: window.history.state?.nightagentEntry }, '', '/?ui=moon');
});
afterEach(settled);

describe('in from the home', () => {
  it('loads no page at home, warms one under the pointer and opens it in the layer', async () => {
    show();
    await settled();
    expect(phase()).toBe('home');
    expect(document.title).toBe('NightAgent');
    expect(layer()).toBeNull();
    expect(loaders.prompts).not.toHaveBeenCalled();
    await fireEvent.mouseEnter(moon('runs'));
    expect(loaders.prompts).toHaveBeenCalledOnce();

    await fireEvent.click(moon('runs'));
    await waitFor(() => expect(phase()).toBe('opening'));
    await onPage();
    expect(layer()).toHaveAttribute('role', 'region');
    expect(layer()).not.toHaveAttribute('aria-modal');
    expect(layer()).toHaveAccessibleName('Runs');
    expect(layer()!.style.getPropertyValue('--stone')).toBe('stone-runs');
    expect(window.location.hash).toBe('#prompts');
    expect([query().get('page'), query().get('tab')]).toEqual(['runs', 'queue']);
    expect(window.history.state).toMatchObject({ nightagentMoon: { hash: '#prompts' }, nightagentEntry: expect.any(Number) });
    expect(document.title).toBe('Prompts · NightAgent');
    expect(log).toContain('depart runs');
    expect(document.querySelector<HTMLElement>('.moon-behind')!.inert).toBe(true);
    await waitFor(() => expect(title()).toHaveFocus());
  });

  it('leaves the focus where the person has put it', async () => {
    show();
    await fireEvent.click(moon('runs'));
    const field = await screen.findByLabelText('Draft');
    field.focus();
    await onPage();
    await settled();
    expect(field).toHaveFocus();
  });

  it('opens Settings from the gear, with a way home', async () => {
    show();
    await fireEvent.click(screen.getByRole('button', { name: 'Gear' }));
    await fireEvent.click(await screen.findByRole('link', { name: 'All settings' }));
    await onPage();
    expect(named()).toBe('Settings');
    expect(window.location.hash).toBe('#settings');
    expect(window.history.state).toMatchObject({ nightagentMoon: { hash: '#settings' } });
    await press(window);
    await atHome();
    expect(log).toContain('focus null');
  });
});

describe('back to the moon', () => {
  const ways: [string, () => unknown][] = [
    ['the button', () => fireEvent.click(screen.getByRole('button', { name: 'Back to the moon' }))],
    ['the logo', () => fireEvent.click(within(layer()!).getByRole('button', { name: 'NightAgent' }))],
    ['Escape', () => press(document.body)],
    ["the browser's Back", () => goBack()]
  ];
  it.each(ways)('goes home with %s, and adds no entry', async (_, go) => {
    await openRuns();
    await settled();
    const length = window.history.length;
    await go();
    await waitFor(() => expect(phase()).toBe('closing'));
    expect(screen.queryByTestId('stub-page')).toBeNull();
    expect(layer()).toBeInTheDocument();
    await atHome();
    expect(layer()).toBeNull();
    expect(window.history.length).toBe(length);
    expect(window.location.href).toMatch(/\/\?ui=moon$/);
    expect(document.title).toBe('NightAgent');
    expect(moon('runs')).toHaveFocus();
    expect(log.slice(-3)).toEqual(['arrive', 'release', 'focus runs']);
  });

  it('removes the page before its own listener could read the empty address', async () => {
    await openRuns();
    await press(document.body);
    await atHome();
    expect(log).toContain('page destroyed');
    expect(log.filter((line) => line.startsWith('page heard'))).not.toContain('page heard ""');
  });

  it('goes home from a direct address, where there is no home to go back to, and Back returns to the page', async () => {
    show('/?ui=moon#schedules');
    await onPage();
    await press(document.body);
    await atHome();
    expect(window.location.href).toMatch(/\/\?ui=moon$/);
    expect(moon('schedules')).toHaveFocus();
    await goBack();
    await onPage();
    expect(named()).toBe('Schedules');
  });

  // As the sections of Settings do: on a phone with an entry of their own, else in place of the address.
  const section = '/?ui=moon&page=settings#settings/appearance';
  async function openSettings() {
    show();
    await fireEvent.click(screen.getByRole('button', { name: 'Gear' }));
    await fireEvent.click(await screen.findByRole('link', { name: 'All settings' }));
    await onPage();
    await settled();
  }

  it('goes home at once from an entry that the page has added with a copy of the state', async () => {
    await openSettings();
    window.history.pushState(window.history.state, '', section);
    await press(document.body);
    await atHome();
    expect(window.location.href).toMatch(/\/\?ui=moon$/);
  });

  it('goes back, and adds no entry, when the page has only replaced its address', async () => {
    await openSettings();
    const length = window.history.length, place = window.history.state.nightagentEntry;
    window.history.replaceState(window.history.state, '', section);
    await press(document.body);
    await atHome();
    expect(window.history.length).toBe(length);
    expect(window.history.state.nightagentEntry).toBe(place - 1);
  });

  it('goes back from the entry of the moon after a walk inside the page', async () => {
    await openRuns();
    await settled();
    const place = window.history.state.nightagentEntry;
    window.location.hash = '#prompts/waiting';
    await settled();
    await goBack();
    await settled();
    await press(document.body);
    await atHome();
    expect(window.history.state.nightagentEntry).toBe(place - 1);
  });

  it('turns around when a page is asked for while another one closes', async () => {
    await openRuns();
    await press(document.body);
    await waitFor(() => expect(phase()).toBe('closing'));
    window.location.hash = '#activity';
    await onPage();
    await new Promise((done) => setTimeout(done, 250));
    expect(phase()).toBe('page');
    expect(named()).toBe('Logs');
  });
});

describe('Escape', () => {
  async function stays(target: Element | Window, init = {}) {
    await press(target, init);
    await settled();
    expect(phase()).toBe('page');
  }

  it.each(['in a menu', 'in a listbox', 'in details', 'in an editor'])('is left alone %s', async (name) => {
    await openRuns();
    await stays(screen.getByRole('button', { name }));
  });

  it('is left alone when a listener added later has used it', async () => {
    await openRuns();
    const use = (event: Event) => event.preventDefault();
    window.addEventListener('keydown', use);
    await stays(document.body);
    window.removeEventListener('keydown', use);
  });

  it('closes what is open on the page first, and then the page', async () => {
    await openRuns();
    await fireEvent.click(screen.getByRole('button', { name: 'Open a dialog' }));
    await stays(document.querySelector('[aria-modal="true"]')!);
    await waitFor(() => expect(document.querySelector('[aria-modal="true"]')).toBeNull());
    await press(document.body);
    await atHome();
  });

  it('empties a search field first', async () => {
    await openRuns();
    const field = screen.getByRole<HTMLInputElement>('searchbox');
    field.value = 'night';
    await stays(field);
    field.value = '';
    await press(field);
    await atHome();
  });

  it('does nothing when it is held down', async () => {
    await openRuns();
    await stays(document.body, { repeat: true });
  });
});

describe('unsaved work', () => {
  const ways: [string, () => unknown][] = [
    ['Escape', () => press(document.body)],
    ['the button', () => fireEvent.click(screen.getByRole('button', { name: 'Back to the moon' }))],
    ['the logo', () => fireEvent.click(within(layer()!).getByRole('button', { name: 'NightAgent' }))],
    ['Back', () => window.history.back()]
  ];
  it.each(ways)('is asked about on %s: stay keeps it, leave goes home', async (_, go) => {
    await openRuns();
    await settled();
    stub.dirty = true;
    await go();
    await waitFor(() => expect(stub.asked).toBe(1));
    expect(phase()).toBe('page');
    expect(window.location.hash).toBe('#prompts');
    expect(screen.getByTestId('stub-page')).toBeInTheDocument();
    // Stay: nothing is called, and the next try asks again.
    await settled();
    await go();
    await waitFor(() => expect(stub.asked).toBe(2));
    stub.dirty = false;
    stub.go!();
    await atHome();
  });
});

describe('addresses', () => {
  it('shows the page of a hash at once, and names it in the query', async () => {
    show('/?ui=moon&page=logs#prompts/waiting');
    expect(phase()).toBe('page');
    await onPage();
    expect([query().get('page'), query().get('tab')]).toEqual(['runs', 'drafts']);
    expect(window.location.hash).toBe('#prompts/waiting');
  });

  it.each([
    ['page=runs&tab=drafts', '#prompts/waiting', 'Runs'], ['page=queue', '#prompts', 'Runs'],
    ['page=activity', '#activity', 'Logs'], ['page=history', '#runs', 'History']
  ])('reads %s without a hash', async (asked, hash, name) => {
    show(`/?ui=moon&${asked}`);
    await onPage();
    expect(window.location.hash).toBe(hash);
    expect(named()).toBe(name);
  });

  it('follows an old address to its page', async () => {
    show('/?ui=moon#logs');
    await onPage();
    expect(window.location.hash).toBe('#activity');
    expect(query().get('page')).toBe('logs');
  });

  it.each(['&page=projects', '#projects', '#settings/projects'])('opens Settings at the section Projects with %s', async (asked) => {
    show(`/?ui=moon${asked}`);
    await onPage();
    expect(window.location.search + window.location.hash).toBe('?ui=moon&page=settings#settings/projects');
    expect(named()).toBe('Settings');
    expect(document.title).toBe('Settings · NightAgent');
    expect(loaders.settings).toHaveBeenCalled();
  });

  it('says of an unknown page that it is not there', async () => {
    show('/?ui=moon#nowhere');
    expect((await screen.findAllByText('Page not found')).length).toBeGreaterThan(0);
    expect(window.location.hash).toBe('#nowhere');
    expect(document.title).toBe('Page not found · NightAgent');
    await press(document.body);
    await atHome();
  });

  it('writes the query after every change of the hash, and names a page below its moon', async () => {
    await openRuns();
    window.location.hash = '#run/r1';
    await waitFor(() => expect(layer()).toHaveAccessibleName('History r1'));
    expect([query().get('page'), query().get('tab')]).toEqual(['history', 'runs']);
    expect(screen.getByRole('link', { name: 'History' })).toHaveAttribute('href', '#runs');
    expect(document.title).toBe('r1 · Runs · NightAgent');
    expect(document.querySelectorAll('h1')).toHaveLength(1);
  });

  it('gives History the tabs Runs and Reports, and Runs none of its own', async () => {
    await openRuns();
    expect(screen.queryByRole('tablist')).toBeNull();
    window.location.hash = '#runs';
    const reports = await screen.findByRole('tab', { name: 'Reports' });
    expect(screen.getByRole('tab', { name: 'Runs' })).toHaveAttribute('aria-selected', 'true');
    await fireEvent.click(reports);
    await waitFor(() => expect(reports).toHaveAttribute('aria-selected', 'true'));
    expect(window.location.hash).toBe('#reports');
    expect(query().get('tab')).toBe('reports');
    expect(await screen.findByText('review.md')).toBeInTheDocument();
    expect(screen.queryByTestId('stub-page')).toBeNull();
    expect(document.title).toBe('Reports · NightAgent');
    expect([...document.querySelectorAll('h1')].map((heading) => heading.textContent)).toEqual(['Reports']);
  });

  it.each(['#run/r1/review.md/report', '#report/r1/review.md'])('shows the report itself at %s, not the list', async (address) => {
    show('/?ui=moon#reports');
    fireEvent.click(await screen.findByRole('link', { name: /review\.md/ }));
    await onPage();
    expect(window.location.hash).toBe('#run/r1/review.md/report');
    window.location.hash = '#reports';
    await waitFor(() => expect(screen.queryByTestId('stub-page')).toBeNull());
    window.location.hash = address;
    await onPage();
    expect(loaders.report).toHaveBeenCalled();
    expect(screen.queryByRole('link', { name: /review\.md/ })).toBeNull();
    expect(screen.getByRole('heading', { name: 'Report' })).toBeInTheDocument();
    expect(layer()).toHaveAccessibleName('History review.md');
    expect(query().get('tab')).toBe('reports');
  });

  it('goes from a report to the list of runs without the list of reports in between', async () => {
    show('/?ui=moon#run/r1/review.md/report');
    await onPage();
    readRuns.mockClear();
    window.location.hash = '#runs';
    await waitFor(() => expect(document.title).toBe('Runs · NightAgent'));
    await settled();
    expect(readRuns).not.toHaveBeenCalled();
  });

  it('says of a report address that cannot be read that it is not there', async () => {
    show('/?ui=moon#report/%E0%A4%A/review.md');
    expect((await screen.findAllByText('Page not found')).length).toBeGreaterThan(0);
    expect(readRuns).not.toHaveBeenCalled();
  });

  it('tells two steps apart in the title of the browser', async () => {
    show('/?ui=moon#step/r1/review.md');
    await onPage();
    await waitFor(() => expect(document.title).toBe('review.md · r1 · Runs · NightAgent'));
    window.location.hash = '#run/r1/review.md/report';
    await waitFor(() => expect(document.title).toBe('review.md · Report · r1 · Runs · NightAgent'));
    window.location.hash = '#page/r1/review.md';
    await waitFor(() => expect(document.title).toBe('review.md · Page · r1 · Runs · NightAgent'));
  });

  it('mounts another schedule anew', async () => {
    show('/?ui=moon#schedules/one');
    await onPage();
    log.length = 0;
    window.location.hash = '#schedules/two';
    await waitFor(() => expect(log).toContain('page destroyed'));
  });
});

describe('what the pages need', () => {
  it('says that a page could not load', async () => {
    vi.mocked(loaders.schedules).mockRejectedValueOnce(new Error('gone'));
    show('/?ui=moon#schedules');
    expect(await screen.findByText('This page could not load')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Reload the page' })).toBeInTheDocument();
  });

  it('says that the service is offline, in words', async () => {
    readStatus.mockRejectedValue(new Error('gone'));
    show('/?ui=moon#schedules');
    expect(await screen.findByText('Service offline')).toHaveAttribute('role', 'status');
  });

  it('warns of a Data folder at risk', async () => {
    readStatus.mockResolvedValue({ healthy: true, runs: [], data_at_risk: true });
    show('/?ui=moon#schedules');
    expect(await screen.findByText(/outside the volume/)).toBeInTheDocument();
    expect(layer()!.style.getPropertyValue('--banner')).toBe('0px');
  });

  it('stops listening when it is gone', async () => {
    const { unmount } = show('/?ui=moon#schedules');
    await onPage();
    unmount();
    window.location.hash = '#runs';
    await settled();
    await tick();
    expect(query().get('page')).toBe('schedules');
  });
});
