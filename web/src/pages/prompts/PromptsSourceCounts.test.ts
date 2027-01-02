import { render, screen, waitFor } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { visit } from '../../lib/ui/test-history';
import PromptsPage from './PromptsPage.svelte';
import { pressAddPrompt } from './test-bar';
import '../../lib/flow/FlowCanvas.svelte';

// The service lists a source only when it is asked to, and answers the count of its last list with GET /api/sources.
type Place = { files: string[]; waiting: number; listed: number; off?: boolean };
let places: Record<string, Place>;
let refuse: (source: string) => Promise<Response> | undefined;

const MINUTE = 60_000;
const place = (files: string[], waiting: number, age: number): Place => ({ files, waiting, listed: Date.now() - age });

function source([id, { waiting, listed, off = false }]: [string, Place]) {
  return {
    id: id || 'default', kind: 'folder', name: id || 'Inbox', enabled: !off, priority: 50, schedule_by_name: false, snapshot: 'move',
    read_only: false, timeout: '30s', fields: {}, builtin: !id, environment: {},
    status: { health: 'ok', publishing: 0, copies_waiting: 0, waiting, listed_at: new Date(listed).toISOString() }
  };
}

async function list(id: string) {
  const refused = refuse(id);
  if (refused) return refused;
  const { files } = places[id];
  places[id] = place(files, files.length, 0);
  return Response.json({ source: id, by_name: false, items: files.map((name) => ({ name, bytes: 20, modified: '2026-12-22T21:00:00Z', title: name, issue: '', queued: false })) });
}

const calls = (path: string) => vi.mocked(fetch).mock.calls.map(([input]) => new URL(String(input))).filter((url) => url.pathname === path);
const lists = (id: string) => calls(`/api/sources/${id}/prompts`).length
  + calls('/api/queue/waiting').filter((url) => (url.searchParams.get('source') ?? '') === id).length;
const count = (value: number) => waitFor(() => expect(screen.getByRole('tab', { name: new RegExp(`Drafts\\s*${value}$`) })).toBeVisible());
const show = (params: Record<string, string> = {}) => render(PromptsPage, { props: { params } });

beforeEach(() => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  location.hash = '#prompts';
  places = { '': place(['a.md'], 1, 0), bucket: place([], 1, 3 * MINUTE) };
  refuse = () => undefined;
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} });
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
    const url = new URL(String(input));
    if (url.pathname === '/api/queue/waiting') return list(url.searchParams.get('source') ?? '');
    if (url.pathname === '/api/sources/bucket/prompts') return list('bucket');
    if (url.pathname === '/api/sources') return Response.json({ etag: '', saved_in: '', kinds: [], items: Object.entries(places).map(source) });
    if (url.pathname === '/api/queue') return Response.json({ revision: 'aaaaaaaaaaaaaaaa', chains: [], entries: [], by_name: { source: '', waiting: 1 }, issue: null });
    if (url.pathname === '/api/status') return Response.json({ runs: [], next: '2026-12-26T10:00:00Z', timezone: 'UTC' });
    return Response.json({});
  }));
});
afterEach(() => { vi.useRealTimers(); vi.restoreAllMocks(); vi.unstubAllGlobals(); });

describe('The count of waiting files', () => {
  it('is right soon after the page opens, although nobody chose the bucket whose file was deleted', async () => {
    show();
    await count(1);
    expect(lists('bucket')).toBe(1);
  });

  it('follows a source that is not shown about once a minute', async () => {
    places.bucket = place(['b.md'], 1, 0);
    show();
    await count(2);
    places.bucket.files = [];
    await vi.advanceTimersByTimeAsync(0.8 * MINUTE);
    expect(lists('bucket')).toBe(0);
    await vi.advanceTimersByTimeAsync(0.5 * MINUTE);
    await count(1);
    expect(lists('bucket')).toBe(1);
    await vi.advanceTimersByTimeAsync(3 * MINUTE);
    expect(lists('bucket')).toBeGreaterThanOrEqual(3);
    expect(lists('bucket')).toBeLessThanOrEqual(4);
  });

  it('follows the source chosen last, and the Inbox, also on another tab', async () => {
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    places.bucket = place(['b.md', 'c.md'], 2, 0);
    show();
    await user.click(await screen.findByRole('tab', { name: /Drafts/ }));
    await user.click(await screen.findByRole('button', { name: /^bucket/ }));
    await screen.findByRole('button', { name: 'Edit b.md' });
    await user.click(screen.getByRole('tab', { name: /Queue/ }));
    await count(3);
    places[''].files = [];
    places.bucket.files = ['c.md'];
    await vi.advanceTimersByTimeAsync(1.3 * MINUTE);
    await count(1);
  });

  it('asks a source that does not answer only once, and never holds up the queue', async () => {
    refuse = (id) => id === 'bucket' ? new Promise(() => undefined) : undefined;
    show();
    await waitFor(() => expect(lists('bucket')).toBe(1));
    const reads = calls('/api/queue').length;
    await vi.advanceTimersByTimeAsync(4 * MINUTE);
    expect(lists('bucket')).toBe(1);
    expect(calls('/api/queue').length).toBeGreaterThan(reads + 30);
    await count(2);
  });

  it('waits for the running request when the person picks that source meanwhile', async () => {
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    let answer!: () => void;
    refuse = (id) => id === 'bucket' && lists('bucket') === 1
      ? new Promise((resolve) => { answer = () => resolve(Response.json({ source: 'bucket', by_name: false, items: [] })); }) : undefined;
    places.bucket.files = ['b.md'];
    show({ tab: 'waiting' });
    await waitFor(() => expect(lists('bucket')).toBe(1));
    await user.click(await screen.findByRole('button', { name: /^bucket/ }));
    expect(await screen.findByText(/Reading bucket…/)).toBeVisible();
    expect(lists('bucket')).toBe(1);
    answer();
    expect(await screen.findByRole('button', { name: 'Edit b.md' })).toBeVisible();
    expect(lists('bucket')).toBe(2);
  });

  it('asks a source that fails again after a minute, and keeps what was known of it', async () => {
    places.bucket = place(['b.md', 'c.md'], 1, 3 * MINUTE);
    refuse = (id) => id === 'bucket' ? Promise.resolve(Response.json({ error: 'No.', code: 'source_unavailable' }, { status: 503 })) : undefined;
    show();
    await waitFor(() => expect(lists('bucket')).toBe(1));
    await count(2);
    expect(screen.queryByRole('alert')).toBeNull();
    refuse = () => undefined;
    await vi.advanceTimersByTimeAsync(1.2 * MINUTE);
    expect(lists('bucket')).toBe(2);
    await count(3);
  });

  it('asks nothing while the page is hidden', async () => {
    const hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(true);
    show();
    await count(2);
    await vi.advanceTimersByTimeAsync(3 * MINUTE);
    expect(lists('bucket')).toBe(0);
    hidden.mockReturnValue(false);
    await vi.advanceTimersByTimeAsync(10_000);
    expect(lists('bucket')).toBe(1);
    await count(1);
  });

  it('stops every poll while a selected bucket is hidden', async () => {
    places.bucket = place(['b.md'], 1, 0);
    show({ tab: 'waiting', source: 'bucket' });
    await screen.findByRole('button', { name: 'Edit b.md' });
    const hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(true);
    const reads = vi.mocked(fetch).mock.calls.length;
    await vi.advanceTimersByTimeAsync(MINUTE);
    expect(fetch).toHaveBeenCalledTimes(reads);
    hidden.mockReturnValue(false);
    await vi.advanceTimersByTimeAsync(6000);
    expect(lists('bucket')).toBe(2);
  });

  it('shares an outstanding bucket listing with Add a prompt', async () => {
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    let answer!: (value: Response) => void;
    refuse = (id) => id === 'bucket' ? new Promise((resolve) => { answer = resolve; }) : undefined;
    await visit('#prompts/waiting/bucket');
    show();
    await screen.findByText(/Reading bucket…/);
    await pressAddPrompt(user);
    await user.click(await screen.findByRole('button', { name: 'Drafts' }));
    expect(lists('bucket')).toBe(1);
    answer(Response.json({ source: 'bucket', by_name: false, items: [] }));
    expect(await screen.findByText('No prompts here.')).toBeVisible();
    expect(lists('bucket')).toBe(1);
  });

  it('leaves the sources to the file picker while that one shows them all', async () => {
    show({ tab: 'add' });
    await screen.findByRole('heading', { name: 'Add a prompt' });
    await vi.advanceTimersByTimeAsync(10_000);
    expect(lists('bucket')).toBe(1);
  });

  it('never asks a source that is switched off', async () => {
    places.bucket.off = true;
    show();
    await count(1);
    await vi.advanceTimersByTimeAsync(2 * MINUTE);
    expect(lists('bucket')).toBe(0);
  });
});
