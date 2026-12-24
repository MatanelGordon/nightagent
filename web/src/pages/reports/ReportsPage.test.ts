import { render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { instant } from '../../lib/format';
import ReportsPage from './ReportsPage.svelte';

const run = { id: '2026-12-21_2239', started: '2026-12-21T22:39:00Z', finished: '2026-12-21T23:00:00Z', steps: [
  { name: '1a-budget.md', slug: 'budget', chain: 'a', status: 'done', report: 'ready', attempts: 1, waits: 0, report_at: '2026-12-21T22:50:00Z' },
  { name: '1b-review.md', slug: 'review', chain: 'b', status: 'failed', report: 'generating', attempts: 2, waits: 0 }
] };

describe('ReportsPage', () => {
  afterEach(() => vi.unstubAllGlobals());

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
});
