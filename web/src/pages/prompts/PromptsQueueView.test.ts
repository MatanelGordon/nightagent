import { render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { get } from 'svelte/store';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { dismiss, notices } from '../../lib/notices';
import PromptsPage from './PromptsPage.svelte';
import { pressAddPrompt } from './test-bar';
import '../../lib/flow/FlowCanvas.svelte';

const opening = '2026-12-23T22:30:00Z';
const entry = (id: string) => ({
  id, name: `${id}.md`, chain: id, label: `1${id}`, title: `Prompt ${id}`, after: [], last: true, digest: id, bytes: 20,
  added: '2026-12-22T20:00:00Z', from: 'upload', links: { raw: `/api/queue/${id}/raw` }
});
const waiting = { source: '', by_name: false, items: [{ name: 'merge.md', bytes: 42, modified: '2026-12-22T21:00:00Z', title: 'Merge both answers', issue: '', queued: false }] };

let entries: ReturnType<typeof entry>[];
// Whether the service answers a read of the queue and of the status.
let reads: boolean;

const queue = () => ({
  revision: 'aaaaaaaaaaaaaaaa', chains: entries.map(({ id }) => ({ id, entries: [id] })), entries,
  by_name: { source: '', waiting: 1, runs: 0 }, issue: null
});

beforeEach(() => {
  location.hash = '#prompts';
  localStorage.removeItem('nightagent.flow.view.queue');
  entries = ['a', 'b', 'c'].map(entry);
  reads = true;
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} });
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const path = new URL(String(input), location.origin).pathname;
    const method = init?.method ?? 'GET';
    if (path === '/api/queue' && method === 'POST') {
      const added = { ...entry('d'), name: 'merge.md', when: { code: 'hours', at: opening } };
      if (JSON.parse(String(init?.body)).dry_run) return Response.json({ entry: added, queue: queue() });
      entries = [...entries, added];
      return Response.json({ entry: added, queue: queue() }, { status: 201 });
    }
    if ((path === '/api/queue' || path === '/api/status') && !reads) throw new Error('offline');
    if (path === '/api/queue') return Response.json(queue());
    if (path === '/api/status') return Response.json({ next: opening, timezone: 'UTC', start: { ok: true }, hours: { open: false, opens: opening } });
    if (path === '/api/queue/waiting') return Response.json(waiting);
    if (path === '/api/prompts/merge.md') return Response.json({ name: 'merge.md', content: '# Merge both answers' });
    if (path === '/api/history') return Response.json({ items: [], next_cursor: '', keep_days: 7, kept_since: '2026-12-01T00:00:00Z' });
    return Response.json({});
  }));
});
afterEach(() => {
  for (const notice of get(notices)) dismiss(notice.id);
  localStorage.removeItem('nightagent.flow.view.queue');
  vi.unstubAllGlobals();
});

// Chooses merge.md in Add a prompt, up to the point where Add to queue can be pressed.
async function chooseMerge(user: ReturnType<typeof userEvent.setup>) {
  await screen.findByRole('list', { name: 'Queue as a list' });
  await pressAddPrompt(user);
  const add = (await screen.findByRole('heading', { name: 'Add a prompt' })).closest('section');
  if (!add) throw new Error('The Add a prompt section was not found.');
  await user.click(within(add).getByRole('button', { name: 'Drafts' }));
  await user.click(await within(add).findByRole('option', { name: /merge\.md/ }));
  await waitFor(() => expect(screen.getByRole('status', { name: 'What it waits for' })).toHaveTextContent('Waits for nothing.'));
}

describe('The view of the Queue after a prompt is added', () => {
  it('opens as a Flow when the prompt added through the form is the fourth step', async () => {
    const user = userEvent.setup();
    render(PromptsPage, { props: { poll: false } });
    await chooseMerge(user);
    await user.click(screen.getByRole('button', { name: 'Add to queue' }));

    await waitFor(() => expect(location.hash).toBe('#prompts'));
    expect(await screen.findByLabelText('Queue flow canvas')).toBeInTheDocument();
    expect(screen.queryByRole('list', { name: 'Queue as a list' })).not.toBeInTheDocument();
    expect(get(notices)).toMatchObject([{ tone: 'success', text: 'merge.md was added. Starts Wed 23 Dec 22:30 UTC, when working hours begin.' }]);
  });

  it('goes to the Queue and says the prompt was added also when the queue cannot be read again', async () => {
    const user = userEvent.setup();
    render(PromptsPage, { props: { poll: false } });
    await chooseMerge(user);
    reads = false;
    await user.click(screen.getByRole('button', { name: 'Add to queue' }));

    await waitFor(() => expect(location.hash).toBe('#prompts'));
    expect(screen.queryByRole('heading', { name: 'Add a prompt' })).not.toBeInTheDocument();
    expect(get(notices).filter(({ tone }) => tone === 'success')).toMatchObject([{ text: 'merge.md was added. Starts Wed 23 Dec 22:30 UTC, when working hours begin.' }]);
    expect(screen.queryByText(/Nothing was added/)).not.toBeInTheDocument();
  });
});
