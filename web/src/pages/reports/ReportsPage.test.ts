import { render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { get } from 'svelte/store';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { instant } from '../../lib/format';
import { dismiss, notices } from '../../lib/notices';
import ReportsPage from './ReportsPage.svelte';

const run = { id: '2026-12-21_2239', started: '2026-12-21T22:39:00Z', finished: '2026-12-21T23:00:00Z', steps: [
  { name: '1a-budget.md', slug: 'budget', chain: 'a', status: 'done', report: 'ready', attempts: 1, waits: 0, report_at: '2026-12-21T22:50:00Z' },
  { name: '1b-review.md', slug: 'review', chain: 'b', status: 'failed', report: 'generating', attempts: 2, waits: 0 }
] };

describe('ReportsPage', () => {
  afterEach(() => {
    for (const notice of get(notices)) dismiss(notice.id);
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  it('shows loading, empty and error states accessibly', async () => {
    let resolve!: (value: Response) => void;
    vi.stubGlobal('fetch', vi.fn(() => new Promise<Response>(yes => { resolve = yes; })));
    const view = render(ReportsPage);
    expect(screen.getByRole('status')).toHaveTextContent('Loading reports');
    resolve(new Response(JSON.stringify({ runs: [] }), { headers: { 'Content-Type': 'application/json' } }));
    expect(await screen.findByText('No reports yet')).toBeVisible();
    view.unmount();
    vi.mocked(fetch).mockRejectedValueOnce(new Error('disconnected'));
    render(ReportsPage);
    expect(await screen.findByRole('alert')).toHaveTextContent('disconnected');
  });

  it('renders nights, grouped reports, and opens the selected report', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ runs: [run] }), { headers: { 'Content-Type': 'application/json' } })));
    render(ReportsPage);
    const item = await screen.findByRole('button', { name: /budget/ });
    await userEvent.setup().click(item);
    expect(screen.getByTitle('budget report')).toHaveAttribute('src', expect.stringContaining('responses/2026-12-21_2239/1a-budget.html'));
    expect(screen.getByText('Generating')).toBeVisible();
    expect(screen.getByRole('navigation', { name: 'Nights' })).toBeVisible();
    expect(screen.getAllByText(instant(run.started)).length).toBeGreaterThan(0);
  });

  it('says 1 report for a night with one, and 2 reports for a night with two', async () => {
    const two = { ...run, id: '2026-12-20_2239', steps: run.steps.map((step) => ({ ...step, report: 'ready' })) };
    vi.stubGlobal('fetch', vi.fn(async () => Response.json({ runs: [run, two] })));
    render(ReportsPage);
    const nights = within(await screen.findByRole('navigation', { name: 'Nights' }));

    expect(nights.getByText('1 report')).toBeVisible();
    expect(screen.getByText(`Started ${instant(run.started)} · 1 report`)).toBeVisible();
    await userEvent.setup().click(nights.getByText('2 reports'));
    expect(screen.getByText(`Started ${instant(two.started)} · 2 reports`)).toBeVisible();
  });

  it('ignores a poll failure that arrives after leaving Reports', async () => {
    let poll!: () => void;
    let reject!: (reason: Error) => void;
    const failedRequest = new Promise<Response>((_, no) => { reject = no; });
    vi.spyOn(window, 'setInterval').mockImplementation((handler, timeout) => {
      if (timeout === 1500) poll = handler as () => void;
      return 1 as unknown as ReturnType<typeof setInterval>;
    });
    vi.stubGlobal('fetch', vi.fn()
      .mockResolvedValueOnce(new Response(JSON.stringify({ runs: [run] }), { headers: { 'Content-Type': 'application/json' } }))
      .mockImplementationOnce(() => failedRequest));
    const view = render(ReportsPage);
    await screen.findByRole('button', { name: /budget/ });

    poll();
    await waitFor(() => expect(fetch).toHaveBeenCalledTimes(2));
    view.unmount();
    reject(new Error('offline'));

    await failedRequest.catch(() => undefined);
    await Promise.resolve();
    expect(get(notices).find(({ key }) => key === 'load:reports')).toBeUndefined();
  });

  it('does not let a poll overtake a running report load', async () => {
    let poll!: () => void;
    let release!: (response: Response) => void;
    const pending = new Promise<Response>((resolve) => { release = resolve; });
    vi.spyOn(window, 'setInterval').mockImplementation((handler, timeout) => {
      if (timeout === 1500) poll = handler as () => void;
      return 1 as unknown as ReturnType<typeof setInterval>;
    });
    let calls = 0;
    vi.stubGlobal('fetch', vi.fn(() => {
      calls += 1;
      return calls === 1 ? pending : Promise.resolve(new Response(JSON.stringify({ runs: [] }), { headers: { 'Content-Type': 'application/json' } }));
    }));
    render(ReportsPage);
    await waitFor(() => expect(calls).toBe(1));

    poll();
    await Promise.resolve();
    const callsBeforeRelease = calls;
    release(new Response(JSON.stringify({ runs: [run] }), { headers: { 'Content-Type': 'application/json' } }));

    await screen.findByRole('button', { name: /budget/ });
    expect(callsBeforeRelease).toBe(1);
  });
});
