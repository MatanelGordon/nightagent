import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { afterEach, expect, it, vi } from 'vitest';
import LogsPage from './LogsPage.svelte';
import { chat, database, hooks, row } from './page-test-data';

afterEach(() => { window.location.hash = ''; localStorage.clear(); });

it.each([[1, '1 day'], [7, '7 days']])('says after how many days the output of a step was removed: %i', async (keep_days, text) => {
  window.history.replaceState(null, '', '#activity');
  const db = database([row(2)], { query: vi.fn(async () => ({ columns: [], rows: [], more: false, ms: 0 })) });
  const output = { state: 'removed', at: '2026-12-22T15:30:00Z', keep_days };
  const steps = [{ name: '1a-check.md', output }];
  const fetcher = vi.fn(async (input: RequestInfo | URL) => Response.json(String(input).includes('/status?')
    ? { runs: [{ id: '2026-12-21_2239', started: '2026-12-21T22:00:00Z', steps }] }
    : { timezone: 'UTC', events: [], runs: [] }));
  render(LogsPage, { controlsOpen: true, engineFactory: () => ({ db, page: hooks(db), chat: chat as never }), fetcher, poll: false });
  await fireEvent.click(await screen.findByText('message 2'));
  await waitFor(() => expect(screen.getByRole('dialog')).toHaveTextContent(`The session of this step is gone: Removed after ${text} (`));
});
