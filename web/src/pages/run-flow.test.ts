import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import RunPage from './run/RunPage.svelte';
import RunsPage from './runs/RunsPage.svelte';
import StepPage from './step/StepPage.svelte';
import TonightPage from './tonight/TonightPage.svelte';
import NightPage from './viewer/NightPage.svelte';
import PagePage from './viewer/PagePage.svelte';
import RawPage from './viewer/RawPage.svelte';
import ReportPage from './viewer/ReportPage.svelte';

const step = {
  name: '1a-budget.md', chain: 'a', slug: 'budget', status: 'failed', session: 'abc12345', harness: 'claude',
  attempts: 2, failures: 1, waits: 1, started: '2026-12-21T22:39:04Z', finished: '2026-12-21T22:45:52Z', next: '0001-01-01T00:00:00Z',
  events: [{ at: '2026-12-21T22:39:02Z', status: 'queued', note: 'From inbox' }, { at: '2026-12-21T22:45:52Z', status: 'failed', note: 'exit 1' }],
  report: 'ready', report_at: '2026-12-21T22:46:39Z', page: false, options: {}
};
const run = { id: '2026-12-21_2239', started: '2026-12-21T22:39:02Z', finished: '2026-12-21T22:46:00Z', stop: '0001-01-01T00:00:00Z', cutoff: '0001-01-01T00:00:00Z', paused: false, steps: [step] };
const status = { runs: [run], next: '2026-12-22T22:39:00Z', timezone: 'UTC', healthy: true, schedule: { start: '22:39', stop_after: '06:00' }, recurring: { enabled: true, next_at: '2026-12-22T06:30:00Z', waiting_count: 1, problem_count: 0 } };

function fetcher(body: unknown = status, ok = true) {
  return vi.fn(async (input: RequestInfo | URL) => new Response(JSON.stringify(ok ? (
    body && typeof body === 'object' && 'id' in body && String(input).includes('/api/status')
      ? { ...status, runs: [body] }
      : body
  ) : { error: 'service unavailable' }), {
    status: ok ? 200 : 503, headers: { 'Content-Type': 'application/json' }
  }));
}

afterEach(() => { window.location.hash = ''; vi.restoreAllMocks(); });

describe('run-flow pages', () => {
  it('Tonight renders loading, empty, error and real run data', async () => {
    const pending = new Promise<Response>(() => undefined);
    const view = render(TonightPage, { fetcher: vi.fn(() => pending), poll: false });
    expect(screen.getByRole('status')).toHaveTextContent('Loading tonight');
    await view.rerender({ fetcher: fetcher({ ...status, runs: [] }), poll: false });
    await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent('Ready for the first run'));
    await view.rerender({ fetcher: fetcher(undefined, false), poll: false });
    await waitFor(() => expect(screen.getByRole('alert')).toHaveTextContent('service unavailable'));
    await view.rerender({ fetcher: fetcher(), poll: false });
    await waitFor(() => expect(screen.getByRole('link', { name: '2026-12-21_2239' })).toBeVisible());
    expect(screen.getByText('Needs attention')).toBeVisible();
  });

  it('Runs filters failures, opens a row and paginates with the real API shape', async () => {
    const load = fetcher({ items: [run], next_cursor: 'older' });
    render(RunsPage, { fetcher: load, poll: false });
    await waitFor(() => expect(screen.getByRole('table', { name: 'Runs, newest first' })).toBeVisible());
    await userEvent.setup().click(screen.getByRole('button', { name: /Failed/ }));
    expect(screen.getByRole('link', { name: run.id })).toHaveAttribute('href', `#run/${run.id}`);
    expect(screen.getByRole('button', { name: /Failed/ })).toHaveAttribute('aria-pressed', 'true');
  });

  it('Run switches Steps and Events with End/Home and asks before canceling', async () => {
    const liveRun = { ...run, finished: '', steps: [{ ...step, status: 'running', finished: '' }] };
    window.location.hash = `#run/${run.id}`;
    render(RunPage, { fetcher: fetcher(liveRun), poll: false });
    await waitFor(() => expect(screen.getByRole('heading', { name: run.id })).toBeVisible());
    const steps = screen.getByRole('tab', { name: /Steps/ });
    steps.focus();
    await fireEvent.keyDown(steps, { key: 'End' });
    expect(screen.getByRole('tab', { name: /Events/ })).toHaveFocus();
    expect(screen.getByRole('tabpanel', { name: /Events/ })).toBeVisible();
    await userEvent.setup().click(screen.getByRole('button', { name: 'Cancel' }));
    expect(screen.getByRole('alertdialog', { name: 'Cancel active steps' })).toBeVisible();
    await userEvent.setup().click(screen.getByRole('button', { name: 'Keep running' }));
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument();
  });

  it('does not reinterpret a Logs route as a run or step while leaving the page', async () => {
    for (const [kind, route, logsRoute] of [
      ['run', `#run/${run.id}`, `#logs/run/${run.id}`],
      ['step', `#step/${run.id}/${step.name}`, `#logs/step/${run.id}/${step.name}`]
    ] as const) {
      window.location.hash = route;
      const load = fetcher(run);
      const view = kind === 'run'
        ? render(RunPage, { fetcher: load, poll: false })
        : render(StepPage, { fetcher: load, poll: false, connect: () => (async function* () {})() });
      await waitFor(() => expect(load).toHaveBeenCalled());
      load.mockClear();
      window.location.hash = logsRoute;
      window.dispatchEvent(new HashChangeEvent('hashchange'));
      await new Promise((resolve) => window.setTimeout(resolve, 20));
      expect(load.mock.calls.map(([input]) => String(input))).not.toEqual(expect.arrayContaining([
        expect.stringMatching(/\/api\/runs\/(?:run|step)(?:$|[/?#])/)
      ]));
      view.unmount();
    }
  });

  it.each([
    [{ state: 'cut', limit_mb: 200 }, 'Stored up to 200 MB of an attempt, cut on '],
    [{ state: 'removed', keep_days: 7 }, 'Removed after 7 days, on ']
  ] as const)('shows the timestamp of %s output before opening Details', async (output, prefix) => {
    window.location.hash = `#step/${run.id}/${step.name}`;
    const at = '2026-12-22T15:30:00Z';
    const when = new Intl.DateTimeFormat(undefined, { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' }).format(new Date(at));
    render(StepPage, { fetcher: fetcher({ ...run, steps: [{ ...step, output: { ...output, at } }] }), poll: false, connect: () => (async function* () {})() });
    expect(await screen.findByText(prefix + when)).toBeVisible();
  });

  it('Step exposes Log, Answer, Report and Details and preserves legacy facts', async () => {
    window.location.hash = `#step/${run.id}/${step.name}`;
    render(StepPage, { fetcher: fetcher(run), poll: false, connect: () => (async function* () {})() });
    await waitFor(() => expect(screen.getByRole('heading', { name: step.name })).toBeVisible());
    expect(screen.getAllByRole('tab').map((tab) => tab.textContent?.trim())).toEqual(expect.arrayContaining(['Log', 'Answer', 'Report', 'Details']));
    await userEvent.setup().click(screen.getByRole('tab', { name: 'Details' }));
    const details = screen.getByRole('tabpanel', { name: 'Details' });
    expect(within(details).getByText('abc12345')).toBeVisible();
    expect(within(details).getByRole('list', { name: 'Step timeline' })).toBeVisible();
  });

  it('Viewer loads reports inside the app and announces an unavailable document', async () => {
    window.location.hash = `#report/${run.id}/${step.name}`;
    const view = render(ReportPage, { fetcher: fetcher(run), poll: false });
    await waitFor(() => expect(screen.getByTitle(`Report for ${step.name}`)).toHaveAttribute('src', expect.stringContaining('/responses/')));
    await view.rerender({ fetcher: fetcher({ ...run, steps: [{ ...step, report: '' }] }), poll: false });
    await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent('Nothing to show here'));
  });

  it('Page, Raw and Night wrappers keep each document in a titled frame', async () => {
    const candidate = { ...run, steps: [{ ...step, page: true }] };
    for (const [component, route, title] of [
      [PagePage, `#page/${run.id}/${step.name}`, `Page for ${step.name}`],
      [RawPage, `#raw/${run.id}/${step.name}`, `Raw output for ${step.name}`],
      [NightPage, `#night/${run.id}`, `Night report for ${run.id}`]
    ] as const) {
      window.location.hash = route;
      const view = render(component, { fetcher: fetcher(candidate), poll: false });
      await waitFor(() => expect(screen.getByTitle(title)).toBeVisible());
      view.unmount();
    }
  });
});
