import { screen, waitFor } from '@testing-library/svelte';
import type userEvent from '@testing-library/user-event';
import { expect, vi } from 'vitest';
import type { QueueEntry, QueueState } from '../../../lib/queue';
import type { When } from '../../../lib/queue/types';
import type { NextRun } from '../../../lib/runs/hours';

// What the tests of Add a prompt share: a chain, waiting files, kept prompts and a service that answers them.
const revision = 'aaaaaaaaaaaaaaaa';
export const tail: QueueEntry = {
  id: '1111111111111111', name: 'first.md', chain: 'a', label: '1a', title: 'First prompt', after: [], last: true,
  digest: 'a', bytes: 20, added: '2026-12-22T20:00:00Z', from: 'source', file: 'first.md', links: { raw: '/api/queue/1111111111111111/raw' }
};
export const queued: QueueState = {
  revision, chains: [{ id: 'a', entries: [tail.id] }], entries: [tail], by_name: { source: '', waiting: 1 }, issue: null
};
export const empty = { ...queued, chains: [], entries: [] };
export const noTail: QueueState = { ...queued, entries: [{ ...tail, last: false }] };
export const waiting = {
  source: '', by_name: false,
  items: [{ name: 'next.md', bytes: 42, modified: '2026-12-22T21:00:00Z', title: 'Next prompt', issue: '', queued: false, runs: false }]
};
export const share = {
  id: 'default', kind: 'folder', name: 'Inbox', enabled: true, priority: 50, schedule_by_name: false,
  snapshot: 'move', read_only: false, timeout: '30s', fields: {}, builtin: true, environment: {},
  status: { health: 'ok' as const, publishing: 0, copies_waiting: 0 }
};
export const inboxNamedSource = { ...share, id: 'inbox', name: 'Named inbox', builtin: false };
export const lab = { ...share, id: 'lab', name: 'Lab share', builtin: false };

export const history = [
  {
    run: '2026-12-22_2300', step: '1a-budget.md', chain: 'a', slug: 'budget', trigger: 'schedule', schedule: 'Nightly', source: '',
    rerun_of: null, status: 'done', attempts: 1, started: '2026-12-22T21:00:00Z', finished: '2026-12-22T21:02:00Z',
    run_finished: '2026-12-22T21:04:00Z', prompt: 'kept', removes_at: '2026-12-29T21:04:00Z', title: 'Check the budget',
    bytes: 1536, files: { count: 2, bytes: 20, digest: 'files' }, report: '', page: false, output: null, links: {},
    content: '# Check the budget', utf8: true, too_large: false, digest: '1234567890abcdef', options: {}, issue: ''
  },
  {
    run: '2026-12-22_2300', step: '2a-follow-up.md', chain: 'a', slug: 'follow-up', trigger: 'schedule', schedule: 'Nightly', source: '',
    rerun_of: null, status: 'done', attempts: 1, started: '2026-12-22T21:02:00Z', finished: '2026-12-22T21:04:00Z',
    run_finished: '2026-12-22T21:04:00Z', prompt: 'kept', removes_at: '2026-12-29T21:04:00Z', title: 'Check the result',
    bytes: 47, report: '', page: false, output: null, links: {}, content: '# Check the result', utf8: true, too_large: false,
    digest: 'abcdef1234567890', options: {}, issue: ''
  }
];
const thirdHistory = {
  ...history[1], step: '3a-verify.md', slug: 'verify', title: 'Verify the result', content: '# Verify the result'
};
export const historyThree = [...history, thirdHistory];

export function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json', ETag: `"${revision}"` } });
}

export const nextNight: NextRun = { read: true, at: '2026-12-25T22:30:00Z', timezone: 'UTC' };
export const noDays: NextRun = { read: true, at: '', timezone: 'UTC', nightly: { ok: false, code: 'no_days' } };

// when is what the service says about a prompt that is added: by default it starts when working hours open.
export function api(when: When = { code: 'hours', at: nextNight.at }) {
  return vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(String(input));
    const method = init?.method ?? 'GET';
    const found = history.find((item) => url.pathname.endsWith(`/api/history/${item.run}/${item.step}`));
    if (found) return json(found);
    if (url.pathname.endsWith('/api/queue') && method === 'POST') return json({ entry: { ...tail, when }, queue: queued }, 200);
    if (url.pathname.endsWith('/api/queue/waiting')) return json(waiting);
    if (url.pathname.endsWith('/api/runs') && method === 'POST') {
      return json({ id: '2026-12-24_1015', started: '', finished: '', stop: '', cutoff: '', paused: false, steps: [], behind: '2026-12-24_1000' }, 201);
    }
    if (url.pathname.endsWith('/api/runs/2026-12-22_2300')) return json({ steps: history.map((item) => ({ name: item.step, source: '' })) });
    return json({});
  });
}

export function props(overrides: Record<string, unknown> = {}) {
  return {
    queue: queued, params: {}, next: nextNight, onrefresh: vi.fn(async () => nextNight),
    ondone: vi.fn(), oncancel: vi.fn(), ...overrides
  };
}

// The bodies sent with one method to one address, in order.
export function sent(method: string, path: string) {
  return vi.mocked(fetch).mock.calls
    .filter(([url, init]) => new URL(String(url)).pathname === path && init?.method === method)
    .map(([, init]) => JSON.parse(String(init?.body)));
}

export async function confirmTiming(user: ReturnType<typeof userEvent.setup>, name: 'Run now' | 'Save as draft') {
  const option = await screen.findByRole('radio', { name });
  await waitFor(() => expect(option).toBeEnabled());
  await user.click(option);
  await user.click(screen.getByRole('button', { name }));
}
