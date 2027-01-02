import { vi } from 'vitest';

export const kept = [
  {
    run: '2026-12-22_2300', step: '1a-budget.md', chain: 'a', slug: 'budget', trigger: 'schedule', schedule: 'Nightly audit',
    source: '', rerun_of: null, status: 'done', attempts: 1, started: '2026-12-22T21:00:00Z', finished: '2026-12-22T21:02:00Z',
    run_finished: '2026-12-22T21:04:00Z', prompt: 'kept', removes_at: '2026-12-29T21:04:00Z', title: 'Check the budget', bytes: 47,
    report: 'ready', page: true, output: null,
    links: { answer: '/results/2026-12-22_2300/1a-budget.md', report: '/responses/2026-12-22_2300/1a-budget.html', page: '/pages/2026-12-22_2300/1a-budget.html' }
  },
  {
    run: '2026-12-22_2300', step: '2a-follow-up.md', chain: 'a', slug: 'follow-up', trigger: 'schedule', schedule: 'Nightly audit',
    source: 'team', rerun_of: null, status: 'failed', attempts: 2, started: '2026-12-22T21:02:00Z', finished: '2026-12-22T21:04:00Z',
    run_finished: '2026-12-22T21:04:00Z', prompt: 'kept', removes_at: '2026-12-29T21:04:00Z', title: 'Follow up', bytes: 31,
    report: '', page: false, output: null, links: {}
  },
  {
    run: '2026-12-21_2300', step: '1b-missing.md', chain: 'b', slug: 'missing', trigger: 'manual', schedule: '',
    source: '', rerun_of: null, status: 'skipped', attempts: 0, started: '', finished: '', run_finished: '2026-12-21T21:04:00Z',
    prompt: 'missing', removes_at: '2026-12-28T21:04:00Z', title: 'Missing copy', bytes: 0, report: '', page: false, output: null, links: {}
  }
];

export const exact = '---\r\nmodel: sonnet\r\n---\r\n# Check the budget\r\n';

export function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
}

export function list(items = kept, next = 'older') {
  return { items, next_cursor: next, keep_days: 7, kept_since: '2026-12-01T00:00:00Z' };
}

export function detail() {
  return { ...kept[0], content: exact, utf8: true, too_large: false, digest: '1234567890abcdef1234567890abcdef1234567890abcdef1234567890abcdef', options: { model: 'sonnet' }, issue: '' };
}

// stubHistory answers the list, the details of the first prompt and a Put back of it.
export function stubHistory() {
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(String(input));
    if (url.pathname.endsWith('/api/history') && (!init?.method || init.method === 'GET')) return json(list());
    if (url.pathname.endsWith('/api/history/2026-12-22_2300/1a-budget.md')) return json(detail());
    if (url.pathname.endsWith('/api/history/enqueue')) return json({ items: [{ run: kept[0].run, step: kept[0].step, name: kept[0].step, source: '', renamed: false, edited: false }], failed: null });
    return json({ error: 'not found', code: 'not_found', retryable: false }, 404);
  }));
}
