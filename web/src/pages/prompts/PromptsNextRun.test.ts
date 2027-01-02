import { render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { get } from 'svelte/store';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { dismiss, notices } from '../../lib/notices';
import PromptsPage from './PromptsPage.svelte';
import '../../lib/flow/FlowCanvas.svelte';

const entry = (id: string) => ({
  id, name: `${id}.md`, chain: id, label: `1${id}`, title: `Prompt ${id}`, after: [], last: true, digest: id, bytes: 20,
  added: '2026-12-24T20:00:00Z', from: 'upload', links: { raw: `/api/queue/${id}/raw` }
});
const three = ['a', 'b', 'c'].map(entry);
const noDays = { runs: [], timezone: 'UTC', start: { ok: true }, nightly: { ok: false, code: 'no_days' } };
const missed = { at: '2026-12-25T10:00:00Z', code: 'not_running' };
const nothingRunsThem = '3 prompts are waiting and nothing will run them. No weekday is chosen for the working hours.';
const missedLine = 'NightAgent was not running in the working hours of Fri 25 Dec 10:00 UTC, so nothing started then.';

let entries: ReturnType<typeof entry>[];
let status: Record<string, unknown> | null;
let refusal: { error: string; code: string } | null;
// What the service does when a run starts.
let started: () => void;

const queue = () => ({
  revision: 'aaaaaaaaaaaaaaaa', chains: entries.map(({ id }) => ({ id, entries: [id] })), entries,
  by_name: { source: '', waiting: 0, runs: 0 }, issue: null
});
const calls = (method: string, path: string) => vi.mocked(fetch).mock.calls
  .filter(([input, init]) => (init?.method ?? 'GET') === method && new URL(String(input)).pathname === path);
const banner = async () => (await screen.findByText(nothingRunsThem)).closest<HTMLElement>('[role="status"]')!;

beforeEach(() => {
  location.hash = '#prompts';
  entries = three;
  status = noDays;
  refusal = null;
  started = () => undefined;
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} });
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const path = new URL(String(input)).pathname;
    if (path === '/api/status') {
      if (!status) throw new Error('offline');
      return Response.json(status);
    }
    if (path === '/api/runs' && init?.method === 'POST' && refusal) return Response.json(refusal, { status: 409 });
    if (path === '/api/runs' && init?.method === 'POST') {
      started();
      return Response.json({ id: '2026-12-25_1200' }, { status: 201 });
    }
    if (path === '/api/queue/drafts') {
      entries = [];
      return Response.json({ drafts: three.map(({ name }) => ({ source: '', name })), queue: queue() });
    }
    if (path === '/api/queue') return Response.json(queue());
    if (path === '/api/queue/waiting') return Response.json({ source: '', by_name: false, items: [] });
    if (path === '/api/history') return Response.json({ items: [], next_cursor: '', keep_days: 7, kept_since: '2026-12-01T00:00:00Z' });
    return Response.json({});
  }));
});
afterEach(() => {
  vi.useRealTimers();
  for (const notice of get(notices)) dismiss(notice.id);
  vi.unstubAllGlobals();
});

describe('Prompts of the queue that nothing will run', () => {
  it.each([[{}], [{ tab: 'waiting' }], [{ tab: 'history' }], [{ tab: 'add' }]])('says so above every tab: %o', async (params) => {
    render(PromptsPage, { props: { params, poll: false } });
    const found = within(await banner());
    expect(found.getByRole('button', { name: 'Run now' })).toBeEnabled();
    expect(found.getByRole('link', { name: 'Open settings' })).toHaveAttribute('href', '#settings/schedule');
    expect(found.getByRole('button', { name: 'Move to drafts' })).toBeEnabled();
  });

  it('asks on the first page about steps that went back to the queue after the last weekday was removed', async () => {
    const run = '2026-12-25_0700';
    entries = ['b', 'c'].map((id) => ({ ...entry(id), from: 'run', went_on: { run, step: `${id}.md` }, when: { code: 'none' } }));
    // Their run still works on the step that had started.
    status = { ...noDays, start: { ok: false, code: 'run_active' }, runs: [{ id: run, started: '2026-12-25T07:00:00Z', finished: '', paused: false, steps: [] }] };
    location.hash = '';
    render(PromptsPage, { props: { poll: false } });
    const asked = (await screen.findByText('2 prompts are waiting and nothing will run them. No weekday is chosen for the working hours.')).closest<HTMLElement>('[role="status"]')!;
    expect(screen.getByRole('tab', { name: /^Queue/ })).toHaveAttribute('aria-selected', 'true');
    expect(within(asked).getByRole('button', { name: 'Run now' })).toBeInTheDocument();
    expect(within(asked).getByRole('link', { name: 'Open settings' })).toHaveAttribute('href', '#settings/schedule');
    expect(within(asked).getByRole('button', { name: 'Move to drafts' })).toBeEnabled();
    expect(await screen.findAllByText(/Nothing starts it/)).not.toHaveLength(0);
  });

  it.each([[{}, '#prompts'], [{ tab: 'waiting' }, '#prompts/waiting']])('starts them all and shows the run in the queue: %o', async (params, hash) => {
    location.hash = hash;
    render(PromptsPage, { props: { params, poll: false } });
    const found = await banner();
    // The run takes the prompts and works.
    started = () => {
      entries = [];
      status = { ...noDays, runs: [{ id: '2026-12-25_1200', started: '2026-12-25T12:00:00Z', finished: '', paused: false, steps: [] }] };
    };
    const visited: string[] = [];
    const visit = () => visited.push(location.hash);
    window.addEventListener('hashchange', visit);
    await userEvent.setup().click(within(found).getByRole('button', { name: 'Run now' }));

    const working = await screen.findByRole('link', { name: '2026-12-25_1200' });
    window.removeEventListener('hashchange', visit);
    expect(visited.filter((hash) => hash.startsWith('#run/'))).toEqual([]);
    expect(working.closest('[data-chain-status]')).not.toBeNull();
    expect(location.hash).toBe('#prompts');
    expect(screen.getByRole('tab', { name: /^Queue/ })).toHaveAttribute('aria-selected', 'true');
    expect(calls('POST', '/api/runs')[0][1]?.body).toBe('{}');
  });

  it('says why they could not be started in the banner, and nowhere else', async () => {
    refusal = { error: 'busy', code: 'start_busy' };
    render(PromptsPage, { props: { poll: false } });
    const found = await banner();
    await userEvent.setup().click(within(found).getByRole('button', { name: 'Run now' }));
    expect(await within(found).findByRole('alert')).toHaveTextContent('NightAgent is still collecting prompts. Try again in a moment.');
    expect(get(notices)).toEqual([]);
    expect(location.hash).toBe('#prompts');
  });

  it('reads the queue and the waiting files again after they moved to the drafts', async () => {
    const user = userEvent.setup();
    render(PromptsPage, { props: { poll: false } });
    await user.click(within(await banner()).getByRole('button', { name: 'Move to drafts' }));
    const reads = calls('GET', '/api/queue/waiting').length;
    await user.click(screen.getByRole('button', { name: 'Move prompts' }));
    await waitFor(() => expect(screen.queryByText(nothingRunsThem)).toBeNull());
    expect(screen.getByRole('tab', { name: /Queue\s*0/ })).toBeVisible();
    expect(calls('GET', '/api/queue/waiting').length).toBeGreaterThan(reads);
  });

  it.each([
    ['the queue is empty', [], noDays],
    ['working hours come', three, { ...noDays, next: '2026-12-26T10:00:00Z', nightly: { ok: true } }],
    ['the status was never read', three, null]
  ])('says nothing of the kind when %s', async (_name, queued, answer) => {
    entries = queued;
    status = answer;
    render(PromptsPage, { props: { poll: false } });
    await waitFor(() => expect(screen.getByLabelText('Prompts')).toHaveAttribute('aria-busy', 'false'));
    expect(screen.queryByText(/nothing will run/)).toBeNull();
  });

  it('keeps what it knew when the status cannot be read again', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    render(PromptsPage, { props: { poll: true } });
    await banner();
    status = null;
    await vi.advanceTimersByTimeAsync(6000);
    await waitFor(() => expect(get(notices).some(({ key }) => key === 'load:prompts-status')).toBe(true));
    expect(screen.getByText(nothingRunsThem)).toBeVisible();
  });
});

describe('Working hours that passed without NightAgent', () => {
  it('are explained in the banner when no working hours come', async () => {
    status = { ...noDays, nightly: { ...noDays.nightly, missed } };
    render(PromptsPage, { props: { poll: false } });
    expect(await banner()).toHaveTextContent(missedLine);
    expect(screen.getAllByText(missedLine)).toHaveLength(1);
  });

  it('are a quiet line when working hours come', async () => {
    status = { ...noDays, next: '2026-12-26T10:00:00Z', nightly: { ok: true, missed } };
    render(PromptsPage, { props: { poll: false } });
    const line = await screen.findByText(missedLine);
    expect(line).toBeVisible();
    expect(line).not.toHaveClass('text-warn');
  });

  it('are of no interest to prompts that were added after them', async () => {
    entries = three.map((value) => ({ ...value, added: '2026-12-25T11:00:00Z' }));
    status = { ...noDays, nightly: { ...noDays.nightly, missed } };
    render(PromptsPage, { props: { poll: false } });
    await banner();
    expect(screen.queryByText(missedLine)).toBeNull();
  });
});
