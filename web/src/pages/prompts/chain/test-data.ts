// What the chain tests share: the owner's night of Saturday 26 December 2026, in UTC.
import type { QueueEntry, QueueState } from '../../../lib/queue';
import type { NextRun } from '../../../lib/runs/hours';
import type { Run, RunStep } from '../../../lib/timeline/run-data';
import type { ScheduleSummary } from '../../schedules/api';

export const zero = '0001-01-01T00:00:00Z';
export const now = Date.parse('2026-12-26T00:20:00Z');
export const open: NextRun = {
  read: true, at: '2026-12-27T00:00:00Z', timezone: 'UTC', nightly: { ok: true },
  hours: { open: true, closes: '2026-12-26T07:30:00Z', opens: '2026-12-27T00:00:00Z' }
};
export const closed: NextRun = { ...open, hours: { open: false, opens: open.at } };
export const noDays: NextRun = { read: true, at: '', timezone: 'UTC', nightly: { ok: false, code: 'no_days' }, hours: { open: false } };

export const step = (name: string, status: string, more: Partial<RunStep> = {}): RunStep => ({
  name, chain: name.match(/^\d+([a-z])/)?.[1] ?? 'a', slug: name, status, attempts: status === 'queued' ? 0 : 1, failures: 0, waits: 0,
  started: zero, finished: zero, next: zero, events: [], options: {}, ...more
} as RunStep);
export const run = (id: string, steps: RunStep[], more: Partial<Run> = {}): Run => ({
  id, started: '2026-12-26T00:00:00Z', finished: zero, stop: zero, cutoff: zero, paused: false, steps, ...more
} as Run);

// The run of the night: one prompt done, one running, one behind it.
export const working = run('2026-12-26_0000', [
  step('1a-plan.md', 'done', { started: '2026-12-26T00:00:05Z', finished: '2026-12-26T00:12:00Z' }),
  step('2a-build.md', 'running', { started: '2026-12-26T00:14:00Z' }),
  step('3a-tests.md', 'queued')
]);
export const finished = run('2026-12-25_0000', [
  step('1a-old.md', 'done', { started: '2026-12-25T00:00:05Z', finished: '2026-12-25T00:40:00Z' })
], { started: '2026-12-25T00:00:00Z', finished: '2026-12-25T00:40:00Z' });

export const entry = (index: number, more: Partial<QueueEntry> = {}): QueueEntry => ({
  id: String(index).padStart(16, '0'), name: `prompt-${index}.md`, chain: 'a', label: `${index}a`, title: `Prompt ${index}`, after: [], last: true,
  digest: 'd', bytes: 24, added: '2026-12-26T00:15:00Z', from: 'upload', when: { code: 'next' },
  links: { raw: `/api/queue/${String(index).padStart(16, '0')}/raw` }, ...more
});
export const chainOf = (entries: QueueEntry[]): QueueState => ({
  revision: 'aaaaaaaaaaaaaaaa', entries, by_name: { source: '', waiting: 0 }, issue: null,
  chains: [...new Set(entries.map((item) => item.chain))].map((id) => ({ id, entries: entries.filter((item) => item.chain === id).map((item) => item.id) }))
});
export const schedule = (id: string, next_at: string | null, more: Partial<ScheduleSummary> = {}): ScheduleSummary => ({
  id, name: `Every ${id}`, revision: 'r', enabled: true, timezone: 'UTC', type: 'daily', summary: 'Every day', state: 'scheduled', next_at, ...more
});
