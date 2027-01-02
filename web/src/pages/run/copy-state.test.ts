import { render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { get } from 'svelte/store';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import NoticeHost from '../../lib/notices/NoticeHost.svelte';
import { dismiss, notices } from '../../lib/notices';
import { clock, instant } from '../../lib/format';
import type { Publish, Source } from '../../lib/sources';
import StepPage from '../step/StepPage.svelte';
import { copyNotes, copyView } from './copy';
import type { HistoryStep } from './presentation';
import RunPage from './RunPage.svelte';

const source = (id: string, name: string, more: Partial<Source> = {}): Source => ({
  id, kind: 'folder', name, enabled: true, priority: 50, schedule_by_name: false, snapshot: 'move', read_only: false, timeout: '30s',
  fields: { path: `/mnt/${id}`, inbox: 'inbox', outputs: 'outputs' }, builtin: id === 'default', environment: {},
  status: { health: 'ok', publishing: 0, copies_waiting: 0 }, ...more
});
const share = source('default', 'Share');
const lab = source('lab', 'Lab');
const soon = () => new Date(Date.now() + 20 * 60_000).toISOString();
const zero = '0001-01-01T00:00:00Z';
const step = (name: string, more: Partial<HistoryStep> = {}): HistoryStep => ({
  name, chain: 'a', slug: name, status: 'done', attempts: 1, failures: 0, waits: 0, started: '2026-12-21T22:39:04Z',
  finished: '2026-12-21T22:45:52Z', next: zero, events: [], options: {}, ...more
});
const queued = (more: Partial<Publish> = {}): Publish => ({ state: 'queued', next: soon(), tries: 3, error: 'i/o timeout', at: zero, ...more });

describe('copyView', () => {
  const view = (publish: Publish | undefined, sources: Source[] = [share, lab], more: Partial<HistoryStep> = {}) =>
    copyView(step('1a.md', { source: 'lab', ...(publish ? { publish } : {}), ...more }), sources);

  it('tells the states of a copy apart', () => {
    expect(view(queued({ tries: 0, error: '', next: zero }))).toMatchObject({ kind: 'waiting', text: 'Waiting to be copied', canCopy: true });
    expect(view(queued({ tries: 0, error: '' })).text).toMatch(/^Waiting · next try \d/);
    const failed = view(queued());
    expect(failed).toMatchObject({ kind: 'failed', detail: 'Tried 3 times: i/o timeout', canCopy: true });
    expect(failed.text).toMatch(/^Copy failed · next try \d/);
    expect(view({ state: 'publishing', tries: 1 })).toMatchObject({ kind: 'copying', text: 'Copying…', canCopy: false });
    expect(view({ state: 'done', tries: 1, at: '2026-12-21T22:46:00Z' }).text).toBe(`Copied ${instant('2026-12-21T22:46:00Z')}`);
    expect(view({ state: 'skipped', tries: 0, error: 'No outputs' })).toMatchObject({ kind: 'skipped', text: 'Not copied', detail: 'No outputs', canCopy: false });
  });

  it('uses the shared 24-hour clock for the next copy attempt', () => {
    const next = '2026-12-24T17:05:00Z';
    const current = '2026-12-24T17:00:00Z';

    expect(copyView(step('1a.md', { source: 'lab', publish: queued({ next }) }), [share, lab], Date.parse(current)).text)
      .toBe(`Copy failed · next try ${clock(next)}`);
  });

  it('holds a copy while its source is off, and gives it up when the source is gone', () => {
    const off = [share, { ...lab, enabled: false }];
    expect(view(queued(), off)).toMatchObject({ kind: 'held', text: 'Waits · Lab is off', canCopy: false });
    expect(view({ state: 'publishing', tries: 1 }, off).kind).toBe('copying');
    expect(view(queued(), [share])).toMatchObject({ kind: 'skipped', text: 'Not copied · source removed', canCopy: false });
    expect(view(queued(), undefined, { detached: true })).toMatchObject({ kind: 'skipped', text: 'Not copied · source removed' });
    expect(view({ state: 'done', tries: 1, at: zero }, [share]).text).toBe('Copied');
  });

  it('shows a copy that NightAgent gave up, and still offers Copy now', () => {
    const gaveUp = { state: 'failed', tries: 100, error: 'no space left', next: zero, at: zero } as const;
    expect(view(gaveUp)).toMatchObject({ kind: 'stopped', text: 'Copy failed · stopped after 100 tries', detail: 'no space left', canCopy: true });
    expect(view({ ...gaveUp, tries: 1 }).text).toBe('Copy failed · stopped after 1 try');
    // Nothing waits for a source that is off, but Copy now would be refused there.
    expect(view(gaveUp, [share, { ...lab, enabled: false }])).toMatchObject({ kind: 'stopped', canCopy: false });
    expect(view(gaveUp, [share])).toMatchObject({ kind: 'skipped', text: 'Not copied · source removed', canCopy: false });
    // After Copy now the row is new, and only the last error is left to show.
    expect(view(queued({ tries: 0, next: zero }))).toMatchObject({ kind: 'failed', detail: 'i/o timeout', canCopy: true });
  });

  it('counts the copies that gave up apart from those that are tried again', () => {
    const gaveUp = { state: 'failed', tries: 100, error: 'no space left', next: zero, at: zero } as const;
    const steps = [
      step('1a.md', { source: 'lab', publish: queued() }),
      step('2a.md', { source: 'lab', publish: gaveUp }),
      step('3a.md', { source: 'lab', publish: gaveUp }),
    ];
    const notes = copyNotes(steps, [share, lab]);
    expect(notes).toHaveLength(2);
    expect(notes[0]).toBe('1 answer could not be copied to Lab yet. You can read it here; NightAgent keeps trying.');
    expect(notes[1]).toBe('2 answers could not be copied to Lab, and NightAgent stopped trying. You can read them here; use Copy now to try again when Lab works.');
    expect(notes[1]).not.toMatch(/keeps trying/);
  });

  it('tells to switch a source on before Copy now when it is off', () => {
    const gaveUp = { state: 'failed', tries: 100, error: 'no space left', next: zero, at: zero } as const;
    const steps = [step('2a.md', { source: 'lab', publish: gaveUp })];
    expect(copyNotes(steps, [share, { ...lab, enabled: false }])).toEqual(['1 answer could not be copied to Lab, and NightAgent stopped trying. You can read it here; switch Lab on first, then use Copy now.']);
    expect(copyNotes(steps, [share, lab])[0]).toMatch(/use Copy now to try again when Lab works/);
  });

  it('says what happens without a copy', () => {
    expect(copyView(step('1a.md'), [share, lab]).text).toBe('Stays in NightAgent');
    expect(view(undefined, [share, source('lab', 'Lab', { fields: { outputs: '' } })]).text).toBe('Stays in NightAgent');
    expect(view(undefined, undefined, { status: 'running', finished: zero }).text).toBe('After the step ends');
    expect(view(undefined).text).toBe('Nothing to copy');
  });
});

let steps: HistoryStep[] = [];
let sources: Source[] = [];
let copy: () => { status: number; body: unknown };
let sourcesStatus = 200;
const fetcher = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
  const { pathname } = new URL(String(input));
  const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
  if (pathname === '/api/sources') return sourcesStatus === 200 ? json({ etag: '"1"', saved_in: '', kinds: [], items: sources }) : json({ error: 'no' }, sourcesStatus);
  if (init?.method === 'POST') { const reply = copy(); return json(reply.body, reply.status); }
  return json({ runs: [{ id: 'r1', started: '2026-12-21T22:39:02Z', finished: '2026-12-21T22:46:00Z', stop: zero, cutoff: zero, paused: false, steps }], next: '', timezone: 'UTC', healthy: true });
});
const answer = fetcher.getMockImplementation()!;
const asked = (path: string) => fetcher.mock.calls.filter(([url]) => new URL(String(url)).pathname === path);

beforeEach(() => {
  fetcher.mockClear();
  fetcher.mockImplementation(answer);
  sourcesStatus = 200;
  sources = [share, lab];
  steps = [step('1a-share.md'), step('2a-lab.md', { source: 'lab', publish: queued() })];
  copy = () => { steps = [steps[0], { ...steps[1], publish: { state: 'done', tries: 4, at: '2026-12-21T23:00:00Z' } }]; return { status: 202, body: { publish: queued({ next: zero }) } }; };
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} });
  vi.stubGlobal('fetch', vi.fn(async () => new Response('{}')));
});
afterEach(() => {
  for (const notice of get(notices)) dismiss(notice.id);
  window.location.hash = '';
  vi.unstubAllGlobals();
});

describe('copies on the Run page', () => {
  const table = () => screen.findByRole('table');

  it('shows source and copy per step, and copies now', async () => {
    const user = userEvent.setup();
    window.location.hash = '#run/r1';
    render(RunPage, { props: { fetcher, poll: false } });
    const button = await screen.findByRole('button', { name: 'Copy the answer of 2a-lab.md now' });
    expect(within(await table()).getByRole('columnheader', { name: 'Source' })).toBeInTheDocument();
    // The column is called Status here as in the list of runs.
    expect(within(await table()).getByRole('columnheader', { name: 'Status' })).toBeInTheDocument();
    expect(within(await table()).queryByRole('columnheader', { name: 'State' })).toBeNull();
    const row = button.closest('tr')!;
    expect(row).toHaveTextContent('Lab');
    expect(row).toHaveTextContent('Copy failed · next try');
    expect(row).toHaveTextContent('Tried 3 times: i/o timeout');
    expect(screen.getByText(/1 answer could not be copied to Lab yet/)).toBeVisible();
    await user.click(button);
    await waitFor(() => expect(row).toHaveTextContent(/Copied/));
    expect(asked('/api/runs/r1/2a-lab.md/copy')).toHaveLength(1);
    expect(screen.queryByRole('button', { name: /Copy the answer/ })).toBeNull();
    expect(screen.queryByText(/could not be copied to Lab yet/)).toBeNull();
  });

  it('offers Copy now for a copy that NightAgent gave up', async () => {
    const user = userEvent.setup();
    steps = [step('1a-share.md'), step('2a-lab.md', { source: 'lab', publish: { state: 'failed', tries: 100, error: 'no space left', next: zero, at: zero } })];
    window.location.hash = '#run/r1';
    render(RunPage, { props: { fetcher, poll: false } });
    const button = await screen.findByRole('button', { name: 'Copy the answer of 2a-lab.md now' });
    const row = button.closest('tr')!;
    expect(row).toHaveTextContent('Copy failed · stopped after 100 tries');
    expect(row).toHaveTextContent('no space left');
    expect(screen.getByText(/1 answer could not be copied to Lab, and NightAgent stopped trying/)).toBeVisible();
    expect(screen.queryByText(/keeps trying/)).toBeNull();
    await user.click(button);
    await waitFor(() => expect(row).toHaveTextContent(/Copied/));
    expect(asked('/api/runs/r1/2a-lab.md/copy')).toHaveLength(1);
  });

  it('shows a fixed notice when Copy now is refused', async () => {
    const user = userEvent.setup();
    render(NoticeHost);
    copy = () => { sources = [share, { ...lab, enabled: false }]; return { status: 409, body: { error: 'Lab is switched off. Switch it on first.', code: 'source_off' } }; };
    window.location.hash = '#run/r1';
    render(RunPage, { props: { fetcher, poll: false } });
    await user.click(await screen.findByRole('button', { name: 'Copy the answer of 2a-lab.md now' }));
    const notice = await screen.findByRole('alert');
    expect(notice).toHaveTextContent('The answer could not be copied. Try again or check the Activity page.');
    expect(notice).toHaveTextContent('Lab is switched off. Switch it on first.');
    await waitFor(() => expect(screen.getAllByText('Waits · Lab is off')[0]).toBeInTheDocument());
    expect(screen.queryByRole('button', { name: /Copy the answer/ })).toBeNull();
  });

  it('offers one Copy now under the step on a phone, and moves it when the width changes', async () => {
    const user = userEvent.setup();
    render(NoticeHost);
    let wide = false;
    const listeners = new Set<() => void>();
    vi.stubGlobal('matchMedia', () => ({
      get matches() { return wide; },
      addEventListener: (_: string, listener: () => void) => listeners.add(listener),
      removeEventListener: (_: string, listener: () => void) => listeners.delete(listener)
    }));
    copy = () => ({ status: 409, body: { error: 'The copy is already running.', code: 'busy' } });
    window.location.hash = '#run/r1';
    const { unmount } = render(RunPage, { props: { fetcher, poll: false } });
    const name = { name: 'Copy the answer of 2a-lab.md now' };
    const button = await screen.findByRole('button', name);
    const cards = screen.getByRole('list', { name: 'Steps' });
    const link = within(cards).getByRole('link', { name: '2a-lab.md' });
    expect(button.closest('li')).toBe(link.closest('li'));
    expect(button.closest('li')).toHaveTextContent('Attempts');
    expect(button.closest('li')).toHaveTextContent('Duration');
    expect(screen.queryByRole('table')).toBeNull();
    expect(screen.getAllByText(/^Copy failed/)).toHaveLength(1);
    await user.click(button);
    expect(await screen.findByRole('alert')).toHaveTextContent('The answer could not be copied. Try again or check the Activity page.');
    expect(asked('/api/runs/r1/2a-lab.md/copy')).toHaveLength(1);
    expect(window.location.hash).toBe('#run/r1');
    wide = true;
    listeners.forEach((listener) => listener());
    await waitFor(() => expect(within(screen.getByRole('table')).getByRole('button', name).closest('td')).not.toBe(within(screen.getByRole('table')).getByRole('link', { name: '2a-lab.md' }).closest('td')));
    unmount();
    expect(listeners.size).toBe(0);
  });

  it('keeps a running Copy now, and its refusal, when the phone is turned meanwhile', async () => {
    const user = userEvent.setup();
    render(NoticeHost);
    let wide = false, release: () => void = () => undefined;
    const listeners = new Set<() => void>();
    vi.stubGlobal('matchMedia', () => ({
      get matches() { return wide; },
      addEventListener: (_: string, listener: () => void) => listeners.add(listener), removeEventListener: () => undefined
    }));
    copy = () => ({ status: 409, body: { error: 'The copy is already running.', code: 'busy' } });
    fetcher.mockImplementation(async (input, init) => {
      if (init?.method === 'POST') await new Promise<void>((resolve) => { release = resolve; });
      return answer(input, init);
    });
    window.location.hash = '#run/r1';
    render(RunPage, { props: { fetcher, poll: false } });
    const name = { name: 'Copy the answer of 2a-lab.md now' };
    await user.click(await screen.findByRole('button', name));
    wide = true;
    listeners.forEach((listener) => listener());
    await waitFor(() => expect(within(screen.getByRole('table')).getByRole('columnheader', { name: 'Source' })).toBeInTheDocument());
    expect(screen.getByRole('button', name)).toBeDisabled();
    release();
    expect(await screen.findByRole('alert')).toHaveTextContent('The answer could not be copied. Try again or check the Activity page.');
    await waitFor(() => expect(screen.getByRole('button', name)).toBeEnabled());
  });

  it('looks as before with only the share: no column, no state, no request for the sources', async () => {
    steps = [step('1a-share.md')];
    window.location.hash = '#run/r1';
    render(RunPage, { props: { fetcher, poll: false } });
    const shown = await table();
    expect(within(shown).queryByRole('columnheader', { name: 'Source' })).toBeNull();
    expect(shown).not.toHaveTextContent('Stays in NightAgent');
    expect(asked('/api/sources')).toHaveLength(0);
  });

  it('says that the source of an old run was removed, also when only the share is left', async () => {
    sources = [share];
    window.location.hash = '#run/r1';
    render(RunPage, { props: { fetcher, poll: false } });
    const shown = await table();
    await waitFor(() => expect(within(shown).getByRole('columnheader', { name: 'Source' })).toBeInTheDocument());
    const row = within(shown).getByText('2a-lab.md').closest('tr')!;
    expect(row).toHaveTextContent('lab (removed)');
    expect(row).toHaveTextContent('Not copied · source removed');
    expect(within(shown).getByText('1a-share.md').closest('tr')!).toHaveTextContent('Stays in NightAgent');
    expect(screen.queryByRole('button', { name: /^Copy the answer/ })).toBeNull();
  });

  it('names the removed source, not the new one that has its ID now', async () => {
    steps = [step('1a-old.md', { source: 'lab', detached: true })];
    window.location.hash = '#run/r1';
    render(RunPage, { props: { fetcher, poll: false } });
    await waitFor(() => expect(within(screen.getByRole('table')).getByText('1a-old.md').closest('tr')!).toHaveTextContent('lab (removed)'));
  });

  it('keeps the state of a step from a source called inbox, without a record of its copy', async () => {
    steps = [step('1a-box.md', { source: 'inbox' })];
    sources = [share, source('inbox', 'Box')];
    window.location.hash = '#run/r1';
    render(RunPage, { props: { fetcher, poll: false } });
    await waitFor(() => expect(within(screen.getByRole('table')).getByText('1a-box.md').closest('tr')!).toHaveTextContent('Box'));
  });

  it('still shows the copies when the sources cannot be read', async () => {
    sourcesStatus = 500;
    window.location.hash = '#run/r1';
    render(RunPage, { props: { fetcher, poll: false } });
    const row = (await screen.findByRole('button', { name: 'Copy the answer of 2a-lab.md now' })).closest('tr')!;
    expect(row).toHaveTextContent('lab');
    expect(row).toHaveTextContent('Copy failed');
  });
});

describe('copies on the Step page', () => {
  it('shows the source and the copy once in the header, and copies now', async () => {
    const user = userEvent.setup();
    window.location.hash = '#step/r1/2a-lab.md';
    render(StepPage, { props: { fetcher, poll: false } });
    const line = await screen.findByRole('group', { name: 'Answer back at the source' });
    expect(line).toHaveTextContent('Lab');
    expect(line).toHaveTextContent('Tried 3 times: i/o timeout');
    await user.click(within(line).getByRole('button', { name: 'Copy the answer of 2a-lab.md now' }));
    await waitFor(() => expect(line).toHaveTextContent('Copied'));
  });

  it('says that the source was removed when only the share is left', async () => {
    sources = [share];
    window.location.hash = '#step/r1/2a-lab.md';
    render(StepPage, { props: { fetcher, poll: false } });
    const line = await screen.findByRole('group', { name: 'Answer back at the source' });
    expect(line).toHaveTextContent('lab (removed)');
    expect(line).toHaveTextContent('Not copied · source removed');
  });

  it('shows no copy for a step of the share', async () => {
    window.location.hash = '#step/r1/1a-share.md';
    steps = [step('1a-share.md')];
    render(StepPage, { props: { fetcher, poll: false } });
    await screen.findByRole('heading', { name: '1a-share.md' });
    expect(screen.queryByRole('group', { name: 'Answer back at the source' })).toBeNull();
  });
});
