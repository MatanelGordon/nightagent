import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { get } from 'svelte/store';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import NoticeHost from '../lib/notices/NoticeHost.svelte';
import { dismiss, notices } from '../lib/notices';
import '../lib/flow/FlowCanvas.svelte'; globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
import RunPage from './run/RunPage.svelte';
import { graphForRun } from './run/graph';
import RunsPage from './runs/RunsPage.svelte';
import StepPage from './step/StepPage.svelte';
import TonightPage from './tonight/TonightPage.svelte';
import NightPage from './viewer/NightPage.svelte';
import PagePage from './viewer/PagePage.svelte';
import RawPage from './viewer/RawPage.svelte';
import ReportPage from './viewer/ReportPage.svelte';
import { layoutChainGraph } from '../lib/flow/layout';
import { clock, instant, nightly } from '../lib/format';

const step = {
  name: '1a-budget.md', chain: 'a', slug: 'budget', status: 'failed', session: 'abc12345', harness: 'claude',
  attempts: 2, failures: 1, waits: 1, started: '2026-12-21T22:39:04Z', finished: '2026-12-21T22:45:52Z', next: '0001-01-01T00:00:00Z',
  events: [{ at: '2026-12-21T22:39:02Z', status: 'queued', note: 'From inbox' }, { at: '2026-12-21T22:45:52Z', status: 'failed', note: 'exit 1' }],
  report: 'ready', report_at: '2026-12-21T22:46:39Z', page: false, options: {}
};
const run = { id: '2026-12-21_2239', started: '2026-12-21T22:39:02Z', finished: '2026-12-21T22:46:00Z', stop: '0001-01-01T00:00:00Z', cutoff: '0001-01-01T00:00:00Z', paused: false, steps: [step] };
const status = { runs: [run], next: '2026-12-22T22:39:00Z', timezone: 'UTC', healthy: true, schedule: { start: '22:39', stop_after: '06:00' }, recurring: { enabled: true, next_at: '2026-12-22T06:30:00Z', waiting_count: 1, problem_count: 0 }, queue: { entries: 5, chains: 2, joins: 1 } };

function fetcher(body: unknown = status, ok = true) {
  return vi.fn(async (input: RequestInfo | URL, _init?: RequestInit) => new Response(JSON.stringify(ok ? (
    body && typeof body === 'object' && 'id' in body && String(input).includes('/api/status')
      ? { ...status, runs: [body] }
      : body
  ) : { error: 'service unavailable' }), {
    status: ok ? 200 : 503, headers: { 'Content-Type': 'application/json' }
  }));
}

beforeEach(() => {
  vi.stubGlobal('ResizeObserver', class {
    observe() {}
    unobserve() {}
    disconnect() {}
  });
});

afterEach(() => {
  for (const notice of get(notices)) dismiss(notice.id);
  window.location.hash = '';
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe('run-flow pages', () => {
  it('lays out joined runs by graph depth and keeps older runs in chain order', () => {
    const joined = {
      ...run,
      steps: [
        { ...step, name: '1a-plan.md', chain: 'a', status: 'done', after: [] },
        { ...step, name: '1b-review.md', chain: 'b', status: 'done', after: [] },
        { ...step, name: '2a-build.md', chain: 'a', status: 'done', after: ['1a-plan.md'] },
        { ...step, name: '2b-test.md', chain: 'b', status: 'done', after: ['1b-review.md'] },
        { ...step, name: '3a-join.md', chain: 'a', status: 'queued', after: ['2a-build.md', '2b-test.md'] }
      ]
    };
    const graph = graphForRun(joined);
    const layout = layoutChainGraph(graph.nodes, graph.lanes, graph.edges);
    expect(layout.nodes.map(({ id, lane, order, position }) => ({ id, lane, order, position }))).toEqual([
      { id: '1a-plan.md', lane: 'a', order: 0, position: { x: 176, y: 48 } },
      { id: '1b-review.md', lane: 'b', order: 0, position: { x: 176, y: 204 } },
      { id: '2a-build.md', lane: 'a', order: 1, position: { x: 480, y: 48 } },
      { id: '2b-test.md', lane: 'b', order: 1, position: { x: 480, y: 204 } },
      { id: '3a-join.md', lane: 'a', order: 2, position: { x: 784, y: 48 } }
    ]);
    expect(graph.edges.map(({ source, target }) => [source, target])).toEqual([
      ['1a-plan.md', '2a-build.md'], ['1b-review.md', '2b-test.md'],
      ['2a-build.md', '3a-join.md'], ['2b-test.md', '3a-join.md']
    ]);

    const older = { ...run, steps: [
      { ...step, name: '1a-old.md', chain: 'a' },
      { ...step, name: '1b-old.md', chain: 'b' },
      { ...step, name: '2a-old.md', chain: 'a' }
    ] };
    const oldGraph = graphForRun(older);
    expect(oldGraph.nodes.map(({ id, order }) => [id, order])).toEqual([
      ['1a-old.md', 0], ['1b-old.md', 0], ['2a-old.md', 1]
    ]);
    expect(oldGraph.edges.map(({ source, target }) => [source, target])).toEqual([['1a-old.md', '2a-old.md']]);
  });

  it('Tonight renders loading, empty, error and real run data', async () => {
    const pending = new Promise<Response>(() => undefined);
    render(NoticeHost);
    const view = render(TonightPage, { fetcher: vi.fn(() => pending), poll: false });
    expect(screen.getByRole('status')).toHaveTextContent('Loading tonight');
    await view.rerender({ fetcher: fetcher({ ...status, runs: [] }), poll: false });
    await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent('Ready for the first run'));
    await view.rerender({ fetcher: fetcher(undefined, false), poll: false });
    await waitFor(() => expect(screen.getByRole('alert')).toHaveTextContent('Tonight could not be updated. Try again or check the Logs page.'));
    await view.rerender({ fetcher: fetcher(), poll: false });
    await waitFor(() => expect(screen.getByRole('link', { name: '2026-12-21_2239' })).toBeVisible());
    expect(screen.getByText('Needs attention')).toBeVisible();
    expect(screen.getByText('5 prompts · 2 chains · 1 join')).toBeVisible();
  });

  it('Tonight includes retry backoff in attention and waiting counts', async () => {
    const retrying = {
      ...run,
      finished: '',
      steps: [{ ...step, status: 'retrying', finished: '', next: new Date(Date.now() + 60_000).toISOString() }]
    };
    render(TonightPage, { fetcher: fetcher({ ...status, runs: [retrying] }), poll: false });

    await screen.findAllByRole('link', { name: step.name });
    expect(screen.getAllByText(/retries in/)).toHaveLength(2);
    expect(screen.getByRole('img', { name: '1 retrying' })).toBeVisible();
  });

  it('separates the attempt total from the current attempt', async () => {
    const retried = { ...run, steps: [{ ...step, options: { max_retries: 2 } }] };
    window.location.hash = `#step/${run.id}/${step.name}`;
    render(StepPage, { fetcher: fetcher(retried), poll: false, connect: () => (async function* () {})() });

    const heading = await screen.findByRole('heading', { name: step.name });
    const header = heading.closest('header')!;
    expect(within(header).getByText((_text, element) => element?.textContent === 'Attempt 2 of 3')).toBeVisible();
  });

  it('Tonight fills the available flow width and keeps complete event times on one line', async () => {
    render(TonightPage, { fetcher: fetcher(), poll: false });

    const canvas = await waitFor(() => {
      const element = document.querySelector<HTMLElement>('[data-flow-canvas]');
      expect(element).toBeInTheDocument();
      return element!;
    });
    expect(canvas).toHaveStyle({ width: '100%' });
    expect(screen.getByText(clock(run.started), { selector: 'span' })).toBeVisible();
    for (const time of screen.getAllByRole('time')) expect(time).toHaveClass('whitespace-nowrap');
  });

  it.each([undefined, '0001-01-01T00:00:00Z'])('Tonight links to schedule settings when the next nightly run is %s', async (next) => {
    const withoutNext: Omit<typeof status, 'next'> & { next?: string } = { ...status, next };
    render(TonightPage, { fetcher: fetcher(withoutNext), poll: false });

    expect(await screen.findByText('No nightly run scheduled')).toBeVisible();
    expect(screen.getByRole('link', { name: 'Set a schedule' })).toHaveAttribute('href', '#settings');
    expect(screen.queryByText(nightly(status.next))).not.toBeInTheDocument();
  });

  it('Tonight formats the next nightly run in the configured time zone', async () => {
    const zoned = { ...status, next: '2026-12-22T01:00:00Z', timezone: 'Pacific/Honolulu' };
    render(TonightPage, { fetcher: fetcher(zoned), poll: false });

    expect(await screen.findByText(nightly(zoned.next, { timeZone: zoned.timezone }))).toBeVisible();
    expect(screen.queryByText(nightly(zoned.next))).not.toBeInTheDocument();
  });

  it('Tonight clears its failed poll notice on leave without clearing an action error', async () => {
    const pollers: Array<() => Promise<void>> = [];
    vi.spyOn(window, 'setInterval').mockImplementation((handler) => {
      pollers.push(handler as () => Promise<void>);
      return pollers.length as never;
    });
    let pollFails = false;
    const api = vi.fn((_input: RequestInfo | URL, init?: RequestInit) => {
      if (init?.method === 'POST') return Promise.resolve(Response.json({ error: 'The step is locked.', code: 'step_locked' }, { status: 409 }));
      return Promise.resolve(pollFails
        ? Response.json({ error: 'The status could not be read.' }, { status: 503 })
        : Response.json(status));
    });
    const view = render(TonightPage, { fetcher: api, poll: true });
    await screen.findByRole('button', { name: 'Retry' });
    pollFails = true;
    await pollers[0]();
    await waitFor(() => expect(get(notices).some(({ key }) => key === 'load:tonight')).toBe(true));
    await userEvent.setup().click(screen.getByRole('button', { name: 'Retry' }));
    await waitFor(() => expect(get(notices).some(({ key }) => key?.startsWith('retry-step:'))).toBe(true));

    view.unmount();

    expect(get(notices).find(({ key }) => key === 'load:tonight')).toBeUndefined();
    expect(get(notices).some(({ key }) => key?.startsWith('retry-step:'))).toBe(true);
  });

  it('Runs filters failures, opens a row and paginates with the real API shape', async () => {
    const load = fetcher({ items: [run], next_cursor: 'older' });
    render(RunsPage, { fetcher: load, poll: false });
    await waitFor(() => expect(screen.getByRole('table', { name: 'Runs, newest first' })).toBeVisible());
    await userEvent.setup().click(screen.getByRole('button', { name: /Failed/ }));
    expect(screen.getByRole('link', { name: run.id })).toHaveAttribute('href', `#run/${run.id}`);
    expect(screen.getByRole('button', { name: /Failed/ })).toHaveAttribute('aria-pressed', 'true');
    expect(screen.getByRole('link', { name: 'Run again' })).toHaveAttribute('href', `#prompts/add/history/${run.id}/${step.name}`);
  });

  it('Runs labels old and rerun triggers and disables removed prompt copies', async () => {
    const archived = { ...run, id: '2026-12-20_2200', trigger: 'rerun', archive: { state: 'removed', at: '2026-12-29T00:00:00Z', keep_days: 7 } };
    render(RunsPage, { fetcher: fetcher({ items: [run, archived], next_cursor: null }), poll: false });
    await waitFor(() => expect(screen.getByRole('table', { name: 'Runs, newest first' })).toBeVisible());
    const rows = screen.getAllByRole('row');
    const legacyRow = rows.find((row) => within(row).queryByRole('link', { name: run.id }));
    const archivedRow = rows.find((row) => within(row).queryByRole('link', { name: archived.id }));
    expect(within(legacyRow!).getByText('Nightly or Run now')).toBeVisible();
    expect(within(archivedRow!).getByText('Rerun')).toBeVisible();
    expect(within(archivedRow!).getByRole('button', { name: 'Run again' })).toBeDisabled();
    expect(within(archivedRow!).getByRole('button', { name: 'Run again' })).toHaveAttribute('title', 'Prompts removed after 7 days.');
  });

  it('Run again stays distinct from in-place Retry and explains removed prompt copies', async () => {
    window.location.hash = `#run/${run.id}`;
    const page = render(RunPage, { fetcher: fetcher(run), poll: false });
    await waitFor(() => expect(screen.getByRole('heading', { name: run.id })).toBeVisible());
    expect(screen.getByRole('button', { name: 'Retry failed' })).toBeVisible();
    await userEvent.setup().click(screen.getByRole('button', { name: 'Run again' }));
    const menu = screen.getByRole('menu', { name: 'Run again' });
    expect(within(menu).getByRole('menuitem', { name: 'All prompts' })).toBeEnabled();
    expect(within(menu).getByRole('menuitem', { name: 'Failed and skipped' })).toBeEnabled();
    expect(within(menu).getByRole('menuitem', { name: 'Choose…' })).toBeEnabled();
    await userEvent.setup().click(within(menu).getByRole('menuitem', { name: 'Failed and skipped' }));
    expect(window.location.hash).toBe(`#prompts/add/history/${run.id}/${step.name}`);
    page.unmount();

    window.location.hash = `#run/${run.id}`;
    const all = render(RunPage, { fetcher: fetcher(run), poll: false });
    await waitFor(() => expect(screen.getByRole('heading', { name: run.id })).toBeVisible());
    await userEvent.setup().click(screen.getByRole('button', { name: 'Run again' }));
    await userEvent.setup().click(within(screen.getByRole('menu', { name: 'Run again' })).getByRole('menuitem', { name: 'All prompts' }));
    expect(window.location.hash).toBe(`#prompts/add/history/${run.id}/${step.name}`);
    all.unmount();

    window.location.hash = `#run/${run.id}`;
    render(RunPage, { fetcher: fetcher({ ...run, archive: { state: 'removed', at: '2026-12-29T00:00:00Z', keep_days: 7 } }), poll: false });
    await waitFor(() => expect(screen.getByText('Prompts removed after 7 days.')).toBeVisible());
    expect(screen.getByRole('button', { name: 'Retry failed' })).toBeDisabled();
    await userEvent.setup().click(screen.getByRole('button', { name: 'Run again' }));
    expect(within(screen.getByRole('menu', { name: 'Run again' })).getByRole('menuitem', { name: 'All prompts' })).toBeDisabled();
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

  it('preserves surviving actions and moves focus only when a run or step action disappears', async () => {
    const liveStep = { ...step, status: 'running', finished: '' };
    const liveRun = { ...run, finished: '', steps: [liveStep] };
    const doneStep = { ...liveStep, status: 'done', finished: '2026-12-21T22:45:52Z' };
    const doneRun = { ...run, steps: [doneStep] };

    window.location.hash = `#run/${run.id}`;
    const stableRunView = render(RunPage, { fetcher: fetcher(liveRun), poll: false });
    const runAgain = await screen.findByRole('button', { name: 'Run again' });
    runAgain.focus();
    await stableRunView.rerender({ fetcher: fetcher(doneRun), poll: false });
    await waitFor(() => expect(runAgain).toHaveFocus());
    stableRunView.unmount();

    window.location.hash = `#run/${run.id}`;
    const runView = render(RunPage, { fetcher: fetcher(liveRun), poll: false });
    const runCancel = await screen.findByRole('button', { name: 'Cancel' });
    runCancel.focus();
    await runView.rerender({ fetcher: fetcher(doneRun), poll: false });
    await waitFor(() => expect(screen.getByRole('heading', { name: run.id })).toHaveFocus());
    runView.unmount();

    window.location.hash = `#step/${run.id}/${step.name}`;
    const stepView = render(StepPage, { fetcher: fetcher(liveRun), poll: false, connect: () => (async function* () {})() });
    const openLogs = await screen.findByRole('link', { name: 'Open in Logs' });
    openLogs.focus();
    await stepView.rerender({ fetcher: fetcher(doneRun), poll: false, connect: () => (async function* () {})() });
    const retry = await screen.findByRole('button', { name: 'Retry' });
    expect(openLogs).toHaveFocus();
    retry.focus();
    await stepView.rerender({ fetcher: fetcher(liveRun), poll: false, connect: () => (async function* () {})() });
    await waitFor(() => expect(screen.getByRole('button', { name: 'Cancel' })).toHaveFocus());
  });

  it('cancels active run steps from descendants back to their parents', async () => {
    const liveRun = {
      ...run,
      finished: '',
      steps: [
        { ...step, name: '1a-parent.md', status: 'running', finished: '' },
        { ...step, name: '2a-child.md', status: 'queued', finished: '' },
        { ...step, name: '3a-grandchild.md', status: 'queued', finished: '' }
      ]
    };
    const load = fetcher(liveRun);
    window.location.hash = `#run/${run.id}`;
    render(RunPage, { fetcher: load, poll: false });
    await screen.findByRole('heading', { name: run.id });

    await userEvent.setup().click(screen.getByRole('button', { name: 'Cancel' }));
    await userEvent.setup().click(screen.getByRole('button', { name: 'Cancel active steps' }));

    await waitFor(() => expect(load.mock.calls.filter(([, init]) => init?.method === 'POST')).toHaveLength(3));
    expect(load.mock.calls.filter(([, init]) => init?.method === 'POST').map(([input]) => decodeURIComponent(String(input)))).toEqual([
      expect.stringMatching(/\/3a-grandchild\.md\/cancel$/),
      expect.stringMatching(/\/2a-child\.md\/cancel$/),
      expect.stringMatching(/\/1a-parent\.md\/cancel$/)
    ]);
  });

  it('continues canceling active branches when a captured step has already finished', async () => {
    const liveRun = {
      ...run,
      finished: '',
      steps: [
        { ...step, name: '1a-still-running.md', chain: 'a', status: 'running', finished: '' },
        { ...step, name: '1b-now-finished.md', chain: 'b', status: 'running', finished: '' },
        { ...step, name: '2b-child.md', chain: 'b', status: 'running', finished: '' }
      ]
    };
    const load = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      if (init?.method === 'POST' && decodeURIComponent(String(input)).includes('1b-now-finished.md')) {
        return Response.json({ error: 'step is already finished' }, { status: 409 });
      }
      return Response.json({ ...status, runs: [liveRun] });
    });
    window.location.hash = `#run/${run.id}`;
    render(RunPage, { fetcher: load, poll: false });
    await screen.findByRole('heading', { name: run.id });

    await userEvent.setup().click(screen.getByRole('button', { name: 'Cancel' }));
    await userEvent.setup().click(screen.getByRole('button', { name: 'Cancel active steps' }));

    await waitFor(() => expect(load.mock.calls.filter(([, init]) => init?.method === 'POST')).toHaveLength(3));
    expect(load.mock.calls.filter(([, init]) => init?.method === 'POST').map(([input]) => decodeURIComponent(String(input)))).toEqual([
      expect.stringMatching(/\/2b-child\.md\/cancel$/),
      expect.stringMatching(/\/1b-now-finished\.md\/cancel$/),
      expect.stringMatching(/\/1a-still-running\.md\/cancel$/)
    ]);
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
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
    ['Run', RunPage, (candidate: typeof run) => `#run/${candidate.id}`, (candidate: typeof run) => candidate.id],
    ['Step', StepPage, (candidate: typeof run) => `#step/${candidate.id}/${candidate.steps[0].name}`, (candidate: typeof run) => candidate.steps[0].name],
    ['Viewer', ReportPage, (candidate: typeof run) => `#report/${candidate.id}/${candidate.steps[0].name}`, (candidate: typeof run) => candidate.steps[0].slug]
  ] as const)('%s ignores a poll response from the previous route', async (_name, _component, routeFor, headingFor) => {
    const older = { ...run, id: 'run-a', steps: [{ ...step, name: '1a-old.md', slug: 'old step' }] };
    const current = { ...run, id: 'run-b', steps: [{ ...step, name: '1a-current.md', slug: 'current step' }] };
    const pollers: Array<() => void> = [];
    vi.spyOn(document, 'hidden', 'get').mockReturnValue(false);
    vi.spyOn(window, 'setInterval').mockImplementation((handler) => {
      pollers.push(handler as () => void);
      return pollers.length as never;
    });
    let stalled = false;
    let finishPoll!: (response: Response) => void;
    const pending = new Promise<Response>((resolve) => { finishPoll = resolve; });
    const load = vi.fn(() => {
      if (stalled) return pending;
      const candidate = window.location.hash.includes(current.id) ? current : older;
      return Promise.resolve(Response.json({ ...status, runs: [candidate] }));
    });
    window.location.hash = routeFor(older);
    const view = _name === 'Step'
      ? render(StepPage, { fetcher: load, poll: true, connect: () => (async function* () {})() })
      : _name === 'Run'
        ? render(RunPage, { fetcher: load, poll: true })
        : render(ReportPage, { fetcher: load, poll: true });
    await screen.findByRole('heading', { name: headingFor(older) });

    const callsBeforePoll = load.mock.calls.length;
    stalled = true;
    if (_name === 'Viewer') document.dispatchEvent(new Event('visibilitychange'));
    else pollers.forEach((poller) => poller());
    await waitFor(() => expect(load.mock.calls.length).toBeGreaterThan(callsBeforePoll));
    stalled = false;
    window.location.hash = routeFor(current);
    window.dispatchEvent(new HashChangeEvent('hashchange'));
    await screen.findByRole('heading', { name: headingFor(current) });
    finishPoll(Response.json({ ...status, runs: [older] }));
    await pending;
    await new Promise((resolve) => window.setTimeout(resolve, 0));

    expect(screen.getByRole('heading', { name: headingFor(current) })).toBeVisible();
    expect(screen.queryByRole('heading', { name: headingFor(older) })).not.toBeInTheDocument();
    view.unmount();
  });

  it.each([
    ['Run', RunPage],
    ['Step', StepPage],
    ['Viewer', ReportPage]
  ] as const)('%s keeps the newest same-route poll response', async (name, component) => {
    const runningStep = { ...step, slug: 'running snapshot', status: 'running', finished: '' };
    const runningRun = { ...run, finished: '', steps: [runningStep] };
    const doneStep = { ...step, slug: 'done snapshot', status: 'done' };
    const doneRun = { ...run, steps: [doneStep] };
    const pollers: Array<() => Promise<void>> = [];
    vi.spyOn(document, 'hidden', 'get').mockReturnValue(false);
    vi.spyOn(window, 'setInterval').mockImplementation((handler) => {
      pollers.push(handler as () => Promise<void>);
      return pollers.length as never;
    });
    let polling = false;
    let resolveOlder!: (response: Response) => void;
    let resolveNewer!: (response: Response) => void;
    const older = new Promise<Response>((resolve) => { resolveOlder = resolve; });
    const newer = new Promise<Response>((resolve) => { resolveNewer = resolve; });
    let pollCall = 0;
    const load = vi.fn(() => polling ? (++pollCall === 1 ? older : newer) : Promise.resolve(Response.json({ ...status, runs: [runningRun] })));
    window.location.hash = name === 'Run'
      ? `#run/${run.id}`
      : name === 'Step' ? `#step/${run.id}/${step.name}` : `#report/${run.id}/${step.name}`;
    const view = name === 'Run'
      ? render(RunPage, { fetcher: load, poll: true })
      : name === 'Step'
        ? render(StepPage, { fetcher: load, poll: true, connect: () => (async function* () {})() })
        : render(component, { fetcher: load, poll: true });
    await screen.findByRole('heading', { name: name === 'Viewer' ? 'running snapshot' : name === 'Run' ? run.id : step.name });

    polling = true;
    const olderPoll = pollers[0]();
    const newerPoll = pollers[0]();
    await waitFor(() => expect(pollCall).toBe(2));
    resolveNewer(Response.json({ ...status, runs: [doneRun] }));
    await newerPoll;
    if (name === 'Viewer') await screen.findByRole('heading', { name: 'done snapshot' });
    else if (name === 'Step') await screen.findByRole('button', { name: 'Retry' });
    else await waitFor(() => expect(screen.queryByRole('button', { name: 'Cancel' })).not.toBeInTheDocument());
    resolveOlder(Response.json({ ...status, runs: [runningRun] }));
    await olderPoll;

    if (name === 'Viewer') expect(screen.getByRole('heading', { name: 'done snapshot' })).toBeVisible();
    else expect(screen.queryByRole('button', { name: 'Cancel' })).not.toBeInTheDocument();
    view.unmount();
  });

  it('Runs keeps the newest same-route poll response', async () => {
    const running = { ...run, finished: '', steps: [{ ...step, status: 'running', finished: '' }] };
    const done = { ...run, steps: [{ ...step, status: 'done' }] };
    const pollers: Array<() => Promise<void>> = [];
    vi.spyOn(window, 'setInterval').mockImplementation((handler) => {
      pollers.push(handler as () => Promise<void>);
      return pollers.length as never;
    });
    let resolveOlder!: (response: Response) => void;
    let resolveNewer!: (response: Response) => void;
    const older = new Promise<Response>((resolve) => { resolveOlder = resolve; });
    const newer = new Promise<Response>((resolve) => { resolveNewer = resolve; });
    let polling = false;
    let pollCall = 0;
    const load = vi.fn((input: RequestInfo | URL) => {
      if (String(input).includes('/api/runs?')) return Promise.resolve(Response.json({ items: [running], next_cursor: null }));
      if (!polling) return Promise.resolve(Response.json({ ...status, runs: [running] }));
      return ++pollCall === 1 ? older : newer;
    });
    render(RunsPage, { fetcher: load, poll: true });
    await screen.findByRole('table', { name: 'Runs, newest first' });

    polling = true;
    const olderPoll = pollers[0]();
    const newerPoll = pollers[0]();
    await waitFor(() => expect(pollCall).toBe(2));
    resolveNewer(Response.json({ ...status, runs: [done] }));
    await newerPoll;
    await screen.findByRole('img', { name: 'done' });
    resolveOlder(Response.json({ ...status, runs: [running] }));
    await olderPoll;

    expect(screen.getByRole('img', { name: 'done' })).toBeVisible();
  });

  it.each([
    ['Run', RunPage],
    ['Step', StepPage],
    ['Viewer', ReportPage],
    ['Runs', RunsPage]
  ] as const)('%s applies same-route poll responses in completion order', async (name, component) => {
    const initialStep = { ...step, slug: 'initial snapshot', status: 'queued', finished: '' };
    const initialRun = { ...run, finished: '', steps: [initialStep] };
    const runningStep = { ...step, slug: 'running snapshot', status: 'running', finished: '' };
    const runningRun = { ...run, finished: '', steps: [runningStep] };
    const doneStep = { ...step, slug: 'done snapshot', status: 'done' };
    const doneRun = { ...run, steps: [doneStep] };
    const pollers: Array<() => Promise<void>> = [];
    vi.spyOn(document, 'hidden', 'get').mockReturnValue(false);
    vi.spyOn(window, 'setInterval').mockImplementation((handler) => {
      pollers.push(handler as () => Promise<void>);
      return pollers.length as never;
    });
    let polling = false;
    let resolveFirst!: (response: Response) => void;
    let resolveSecond!: (response: Response) => void;
    const first = new Promise<Response>((resolve) => { resolveFirst = resolve; });
    const second = new Promise<Response>((resolve) => { resolveSecond = resolve; });
    let pollCall = 0;
    const load = vi.fn((input: RequestInfo | URL) => {
      if (!polling) {
        return Promise.resolve(Response.json(name === 'Runs'
          ? { items: [initialRun], next_cursor: null }
          : { ...status, runs: [initialRun] }));
      }
      if (name === 'Runs' && String(input).includes('/api/runs?')) {
        return Promise.resolve(Response.json({ items: [initialRun], next_cursor: null }));
      }
      return ++pollCall === 1 ? first : second;
    });
    window.location.hash = name === 'Run'
      ? `#run/${run.id}`
      : name === 'Step' ? `#step/${run.id}/${step.name}` : `#report/${run.id}/${step.name}`;
    const view = name === 'Run'
      ? render(RunPage, { fetcher: load, poll: true })
      : name === 'Step'
        ? render(StepPage, { fetcher: load, poll: true, connect: () => (async function* () {})() })
        : render(component, { fetcher: load, poll: true });
    await screen.findByText(name === 'Viewer' ? 'initial snapshot' : name === 'Runs' ? run.id : name === 'Run' ? run.id : step.name);

    polling = true;
    const firstPoll = pollers[0]();
    const secondPoll = pollers[0]();
    await waitFor(() => expect(pollCall).toBe(2));
    resolveFirst(Response.json({ ...status, runs: [runningRun] }));
    await firstPoll;
    if (name === 'Viewer') await screen.findByRole('heading', { name: 'running snapshot' });
    else if (name === 'Runs') await screen.findByRole('img', { name: 'running' });
    else await waitFor(() => expect(view.container.querySelector('header [role="status"]')).toHaveTextContent('Running'));

    resolveSecond(Response.json({ ...status, runs: [doneRun] }));
    await secondPoll;
    if (name === 'Viewer') await screen.findByRole('heading', { name: 'done snapshot' });
    else if (name === 'Runs') await screen.findByRole('img', { name: 'done' });
    else await waitFor(() => expect(view.container.querySelector('header [role="status"]')).toHaveTextContent('Done'));
    view.unmount();
  });

  it.each([
    ['Run', RunPage],
    ['Step', StepPage],
    ['Viewer', ReportPage]
  ] as const)('%s ends loading when its initial load is slower than the first poll', async (name, component) => {
    const pollers: Array<() => Promise<void>> = [];
    vi.spyOn(document, 'hidden', 'get').mockReturnValue(false);
    vi.spyOn(window, 'setInterval').mockImplementation((handler) => {
      pollers.push(handler as () => Promise<void>);
      return pollers.length as never;
    });
    let finishInitial!: (response: Response) => void;
    const initial = new Promise<Response>((resolve) => { finishInitial = resolve; });
    let polling = false;
    const load = vi.fn(() => polling ? Promise.resolve(Response.json({ ...status, runs: [run] })) : initial);
    window.location.hash = name === 'Run'
      ? `#run/${run.id}`
      : name === 'Step' ? `#step/${run.id}/${step.name}` : `#report/${run.id}/${step.name}`;
    const view = name === 'Run'
      ? render(RunPage, { fetcher: load, poll: true })
      : name === 'Step'
        ? render(StepPage, { fetcher: load, poll: true, connect: () => (async function* () {})() })
        : render(component, { fetcher: load, poll: true });
    await waitFor(() => expect(load).toHaveBeenCalled());

    polling = true;
    await pollers[0]();
    finishInitial(Response.json({ ...status, runs: [run] }));
    await initial;

    await waitFor(() => expect(view.container.querySelector('[data-route]')).toHaveAttribute('aria-busy', 'false'));
    view.unmount();
  });

  it.each([
    [{ state: 'cut', limit_mb: 200 }, 'Stored up to 200 MB of an attempt, cut on '],
    [{ state: 'removed', keep_days: 7 }, 'Removed after 7 days, on ']
  ] as const)('shows the timestamp of %s output before opening Details', async (output, prefix) => {
    window.location.hash = `#step/${run.id}/${step.name}`;
    const at = '2026-12-22T15:30:00Z';
    const when = instant(at);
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

  it('Step retries a missing answer and reloads it for a newer attempt', async () => {
    window.location.hash = `#step/${run.id}/${step.name}`;
    let currentStep = { ...step, status: 'running', attempts: 1, finished: '' };
    let storedAnswer = '';
    const nextFetcher = () => vi.fn(async (input: RequestInfo | URL) => {
      if (String(input).includes('/results/')) {
        return storedAnswer
          ? new Response(storedAnswer)
          : new Response('answer not written yet', { status: 404 });
      }
      return Response.json({ ...status, runs: [{ ...run, finished: currentStep.finished, steps: [currentStep] }] });
    });
    const view = render(StepPage, { fetcher: nextFetcher(), poll: false, connect: () => (async function* () {})() });
    await screen.findByRole('heading', { name: step.name });
    await userEvent.setup().click(screen.getByRole('tab', { name: 'Answer' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('answer not written yet');

    currentStep = { ...currentStep, status: 'done', finished: '2026-12-21T22:45:52Z' };
    storedAnswer = 'first answer';
    await view.rerender({ fetcher: nextFetcher(), poll: false, connect: () => (async function* () {})() });
    expect(await screen.findByText('first answer')).toBeVisible();

    currentStep = { ...currentStep, attempts: 2, finished: '2026-12-21T22:55:52Z' };
    storedAnswer = 'second answer';
    await view.rerender({ fetcher: nextFetcher(), poll: false, connect: () => (async function* () {})() });
    expect(await screen.findByText('second answer')).toBeVisible();
    expect(screen.queryByText('first answer')).not.toBeInTheDocument();
  });

  it('Step keeps retry, rerun and report actions independent and disables actions that need removed prompts', async () => {
    window.location.hash = `#step/${run.id}/${step.name}`;
    const load = fetcher(run);
    const view = render(StepPage, { fetcher: load, poll: false, connect: () => (async function* () {})() });
    await waitFor(() => expect(screen.getByRole('heading', { name: step.name })).toBeVisible());
    expect(screen.getByRole('button', { name: 'Retry' })).toBeVisible();
    expect(screen.getByRole('button', { name: 'Rerun chain from here' })).toBeVisible();
    await userEvent.setup().click(screen.getByRole('button', { name: 'Regenerate report' }));
    await waitFor(() => expect(load.mock.calls.some(([input, init]) => init?.method === 'POST' && String(input).endsWith('/report'))).toBe(true));
    expect(screen.getByRole('link', { name: 'Run again' })).toHaveAttribute('href', `#prompts/add/history/${run.id}/${step.name}`);
    view.unmount();

    window.location.hash = `#step/${run.id}/${step.name}/rerun`;
    const rerunView = render(StepPage, { fetcher: fetcher(run), poll: false, connect: () => (async function* () {})() });
    await waitFor(() => expect(screen.getByRole('heading', { name: step.name })).toBeVisible());
    expect(screen.getByRole('button', { name: 'Retry' })).toBeVisible();
    expect(screen.getByRole('button', { name: 'Rerun chain from here' })).toBeVisible();
    rerunView.unmount();

    window.location.hash = `#step/${run.id}/${step.name}`;
    render(StepPage, { fetcher: fetcher({ ...run, archive: { state: 'removed', at: '2026-12-29T00:00:00Z', keep_days: 7 } }), poll: false, connect: () => (async function* () {})() });
    await waitFor(() => expect(screen.getByRole('heading', { name: step.name })).toBeVisible());
    expect(screen.getByRole('button', { name: 'Retry' })).toBeDisabled();
    expect(screen.getByRole('button', { name: 'Rerun chain from here' })).toBeDisabled();
    expect(screen.getByRole('button', { name: 'Regenerate report' })).toBeEnabled();
    expect(screen.getByRole('button', { name: 'Run again' })).toBeDisabled();
    expect(screen.getByText('Prompts removed after 7 days.')).toBeVisible();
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
