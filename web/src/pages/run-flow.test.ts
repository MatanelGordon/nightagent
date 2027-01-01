import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { get } from 'svelte/store';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import NoticeHost from '../lib/notices/NoticeHost.svelte';
import { dismiss, notices } from '../lib/notices';
import { posts as sent } from '../lib/uilog/test-posts';
import '../lib/flow/FlowCanvas.svelte'; globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
import RunPage from './run/RunPage.svelte';
import { graphForRun } from './run/graph';
import RunsPage from './runs/RunsPage.svelte';
import StepPage from './step/StepPage.svelte';
import { moreActions } from './step/test-actions';
import PagePage from './viewer/PagePage.svelte';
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

  it('old run without the key reads as must succeed, and a new run says how each step ran', () => {
    const skipped = { at: '2026-12-21T22:45:53Z', status: 'skipped', note: 'Skipped: the previous step failed' };
    const older = graphForRun({ ...run, steps: [
      { ...step, name: '1a-old.md' }, { ...step, name: '2a-old.md', status: 'skipped', events: [skipped] }
    ] });
    expect(older.edges).toEqual([{
      id: '1a-old.md-2a-old.md', source: '1a-old.md', target: '2a-old.md', state: 'blocked', requires: true,
      label: 'Skipped: the previous step failed', reason: 'Skipped: the previous step failed'
    }]);
    expect(older.nodes.map((node) => node.requiresSuccess)).toEqual([undefined, true]);

    // After a failed step the next one runs anyway; only the one that needs a success is held, with its reason.
    const newer = graphForRun({ ...run, steps: [
      { ...step, name: '1a-fails.md', requires_success: false },
      { ...step, name: '2a-anyway.md', status: 'done', requires_success: false },
      { ...step, name: '3a-strict.md', status: 'queued', requires_success: true }
    ] });
    expect(newer.edges.map(({ target, state, requires, label }) => [target, state, requires, label])).toEqual([
      ['2a-anyway.md', 'queued', undefined, undefined], ['3a-strict.md', 'done', true, undefined]
    ]);
    expect(newer.nodes.map((node) => node.requiresSuccess)).toEqual([undefined, undefined, true]);
  });

  it('separates the attempt total from the current attempt', async () => {
    const retried = { ...run, steps: [{ ...step, options: { max_retries: 2 } }] };
    window.location.hash = `#step/${run.id}/${step.name}`;
    render(StepPage, { fetcher: fetcher(retried), poll: false, connect: () => (async function* () {})() });

    const heading = await screen.findByRole('heading', { name: step.name });
    const header = heading.closest('header')!;
    expect(within(header).getByText((_text, element) => element?.textContent === 'Attempt 2 of 3')).toBeVisible();
  });

  it('Runs filters failures, opens a row and paginates with the real API shape', async () => {
    const load = fetcher({ items: [run], next_cursor: 'older' });
    render(RunsPage, { fetcher: load, poll: false });
    await waitFor(() => expect(screen.getByRole('table', { name: 'Runs' })).toBeVisible());
    await userEvent.setup().click(screen.getByRole('button', { name: /Failed/ }));
    expect(screen.getByRole('link', { name: step.name })).toHaveAttribute('href', `#run/${run.id}`);
    expect(screen.getByRole('button', { name: /Failed/ })).toHaveAttribute('aria-pressed', 'true');
    expect(screen.getByRole('button', { name: 'Show 50 more' })).toBeVisible();
  });

  it('Runs labels old and rerun triggers and disables removed prompt copies', async () => {
    const archived = { ...run, id: '2026-12-20_2200', trigger: 'rerun', archive: { state: 'removed', at: '2026-12-29T00:00:00Z', keep_days: 7 } };
    render(RunsPage, { fetcher: fetcher({ items: [run, archived], next_cursor: null }), poll: false });
    await waitFor(() => expect(screen.getByRole('table', { name: 'Runs' })).toBeVisible());
    const rows = screen.getAllByRole('row');
    const legacyRow = rows.find((row) => row.textContent?.includes(run.id));
    const archivedRow = rows.find((row) => row.textContent?.includes(archived.id));
    expect(within(legacyRow!).getByText('Queued')).toBeVisible();
    expect(within(archivedRow!).getByText('Rerun')).toBeVisible();
    expect(within(legacyRow!).queryByText('Nightly audit')).toBeNull();
    expect(within(archivedRow!).getByRole('button', { name: 'Run again' })).toBeDisabled();
    expect(within(archivedRow!).getByRole('button', { name: 'Run again' })).toHaveAttribute('title', 'Prompts removed after 7 days.');
  });

  it('a run that a schedule started names the schedule beside its trigger, in the list and on its page', async () => {
    const scheduled = { ...run, origin: { kind: 'recurring', schedule_id: 'nightly-audit', name: 'Nightly audit', scheduled_for: '2026-12-21T22:39:00Z', summary: 'Every night' } };
    const list = render(RunsPage, { fetcher: fetcher({ items: [scheduled], next_cursor: null }), poll: false });
    await waitFor(() => expect(screen.getByRole('table', { name: 'Runs' })).toBeVisible());
    const cell = screen.getByRole('cell', { name: /^Schedule/ });
    expect(within(cell).getByText('Schedule')).toBeVisible();
    expect(within(cell).getByText('Nightly audit')).toBeVisible();
    list.unmount();

    window.location.hash = '#run/gone';
    const missing = render(RunPage, { fetcher: async () => Response.json({ error: 'run not found', code: 'not_found' }, { status: 404 }), poll: false });
    expect(await screen.findByText('This run does not exist or was deleted.')).toBeVisible();
    expect(screen.getByRole('link', { name: 'Back to Runs' })).toHaveAttribute('href', '#runs');
    expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull();
    expect(screen.queryByText('run not found')).toBeNull();
    expect(get(notices)).toHaveLength(0);
    missing.unmount();

    window.location.hash = `#run/${run.id}`;
    render(RunPage, { fetcher: fetcher(scheduled), poll: false });
    await waitFor(() => expect(screen.getByRole('heading', { name: run.id })).toBeVisible());
    const trigger = screen.getByText('Trigger').parentElement!;
    expect(within(trigger).getByText('Schedule')).toBeVisible();
    expect(within(trigger).getByText('Nightly audit')).toBeVisible();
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

    // Choose… lists the prompts of this run in Runs, by prompt.
    window.location.hash = `#run/${run.id}`;
    const choose = render(RunPage, { fetcher: fetcher(run), poll: false });
    await waitFor(() => expect(screen.getByRole('heading', { name: run.id })).toBeVisible());
    await userEvent.setup().click(screen.getByRole('button', { name: 'Run again' }));
    await userEvent.setup().click(within(screen.getByRole('menu', { name: 'Run again' })).getByRole('menuitem', { name: 'Choose…' }));
    expect(window.location.hash).toBe(`#runs/prompts?in=${run.id}`);
    choose.unmount();

    window.location.hash = `#run/${run.id}`;
    render(RunPage, { fetcher: fetcher({ ...run, archive: { state: 'removed', at: '2026-12-29T00:00:00Z', keep_days: 7 } }), poll: false });
    await waitFor(() => expect(screen.getByText('Prompts removed after 7 days.')).toBeVisible());
    expect(screen.getByRole('button', { name: 'Retry failed' })).toBeDisabled();
    await userEvent.setup().click(screen.getByRole('button', { name: 'Run again' }));
    expect(within(screen.getByRole('menu', { name: 'Run again' })).getByRole('menuitem', { name: 'All prompts' })).toBeDisabled();
  });

  it('opens larger runs as a list', async () => {
    const large = { ...run, steps: Array.from({ length: 5 }, (_, i) => ({ ...step, name: `${i}-step.md` })) };
    window.location.hash = `#run/${run.id}`;
    render(RunPage, { fetcher: fetcher(large), poll: false });
    expect(await screen.findByRole('list', { name: `Run ${run.id} as a list` })).toBeVisible();
  });

  it('shows all run states in the flow legend', async () => {
    const mixed = { ...run, steps: [step, { ...step, name: 'waiting.md', status: 'waiting_for_budget' }, { ...step, name: 'done.md', status: 'done' }] };
    window.location.hash = `#run/${run.id}`;
    render(RunPage, { fetcher: fetcher(mixed), poll: false });
    const legend = await screen.findByRole('list', { name: 'Legend' });
    for (const state of ['Failed', 'Waiting', 'Done']) expect(within(legend).getByText(state)).toBeVisible();
  });

  it('says on the run page and the step page that a ready step waits for a free lane', async () => {
    const waiting = { ...run, finished: '0001-01-01T00:00:00Z', steps: [{ ...step, name: '2b-docs.md', status: 'queued', attempts: 0, events: [], waits_for: 'lane' }] };
    window.location.hash = '#run/2026-12-21_2239';
    const page = render(RunPage, { fetcher: fetcher(waiting), poll: false });
    const table = await screen.findByRole('tabpanel');
    await waitFor(() => expect(within(table).getAllByText('Waiting for a free lane').length).toBeGreaterThan(0));
    page.unmount();
    window.location.hash = '#step/2026-12-21_2239/2b-docs.md';
    render(StepPage, { fetcher: fetcher(waiting), poll: false, connect: () => (async function* () {})() });
    expect((await screen.findByText('Waiting for a free lane')).closest('[role=status]')).toHaveAttribute('title', 'It is ready. Prompts at once (Settings, Harness) are all in use.');
  });

  it('counts outcomes and describes attempts without ratios', async () => {
    const mixed = { ...run, steps: [{ ...step, options: { max_retries: 2 } }, { ...step, name: 'done.md', status: 'done' }] };
    window.location.hash = `#run/${run.id}`;
    render(RunPage, { fetcher: fetcher(mixed), poll: false });
    expect(await screen.findByText('1 failed · 1 done')).toBeVisible();
    expect(within(screen.getByRole('table')).getByText('2 (max 3)')).toBeVisible();
  });

  it('explains each missing report in the steps table', async () => {
    const missing = { ...run, steps: [{ ...step, report: '' }, { ...step, name: 'off.md', report: '', options: { skip_report: true } }, { ...step, name: 'error.md', report: 'queued', report_next: '2026-12-27T01:00:00Z' }] };
    window.location.hash = `#run/${run.id}`;
    render(RunPage, { fetcher: fetcher(missing), poll: false });
    const table = await screen.findByRole('table');
    for (const reason of ['Not generated', 'Off for this step', 'Failed · Retry']) expect(within(table).getByRole('link', { name: reason })).toBeVisible();
  });

  it('shows the full failure reason in the run and steps table even after a report error', async () => {
    const reason = 'The harness stopped after a very long error message that does not fit in the flow node.';
    const broken = { ...run, steps: [{ ...step, events: [{ at: step.finished, status: 'failed', note: reason }, { at: step.report_at, status: 'report_error', note: 'model unavailable' }] }] };
    window.location.hash = `#run/${run.id}`;
    render(RunPage, { fetcher: fetcher(broken), poll: false });
    expect(await screen.findByRole('region', { name: 'Failed steps' })).toHaveTextContent(reason);
    expect(within(screen.getByRole('table')).getByText(reason)).toBeVisible();
  });

  it('opens the run summary as a run tab and keeps its step links', async () => {
    window.location.hash = `#run/${run.id}/summary`;
    const done = { ...step, name: '1b-done.md', status: 'done', attempts: 1 };
    render(RunPage, { fetcher: fetcher({ ...run, steps: [step, done] }), poll: false });
    expect(await screen.findByRole('tab', { name: 'Run summary' })).toHaveAttribute('aria-selected', 'true');
    const summary = within(screen.getByRole('tabpanel', { name: 'Run summary' }));
    expect(summary.getAllByRole('link', { name: 'Report' })[0]).toHaveAttribute('href', `#run/${run.id}/${step.name}/report`);
    // A step that failed has no answer to open.
    expect(summary.getByRole('link', { name: 'Answer' })).toHaveAttribute('href', `#step/${run.id}/${done.name}`);
    expect(summary.getByText(/^2 attempts · 1 usage-limit wait ·/)).toBeVisible();
    expect(summary.getByText(/^1 attempt · 1 usage-limit wait ·/)).toBeVisible();
  });

  it('Run switches Steps and Events with End/Home and asks before canceling', async () => {
    const liveRun = { ...run, finished: '', steps: [{ ...step, status: 'running', finished: '' }] };
    window.location.hash = `#run/${run.id}`;
    render(RunPage, { fetcher: fetcher(liveRun), poll: false });
    await waitFor(() => expect(screen.getByRole('heading', { name: run.id })).toBeVisible());
    const steps = screen.getByRole('tab', { name: /Steps/ });
    steps.focus();
    await fireEvent.keyDown(steps, { key: 'End' });
    const summary = screen.getByRole('tab', { name: 'Run summary' });
    expect(summary).toHaveFocus();
    await fireEvent.keyDown(summary, { key: 'Home' });
    expect(steps).toHaveFocus();
    await fireEvent.keyDown(steps, { key: 'ArrowRight' });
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
    const openLogs = await screen.findByRole('link', { name: 'Open in Activity' });
    openLogs.focus();
    await stepView.rerender({ fetcher: fetcher(doneRun), poll: false, connect: () => (async function* () {})() });
    // Open in Activity went into the menu, so the focus goes to the first action that is left.
    const retry = await screen.findByRole('button', { name: 'Retry' });
    await waitFor(() => expect(retry).toHaveFocus());
    await moreActions();
    await userEvent.setup().keyboard('{Escape}');
    expect(screen.getByRole('button', { name: 'More actions' })).toHaveFocus();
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

    await waitFor(() => expect(sent(load)).toHaveLength(3));
    expect(sent(load).map(([input]) => decodeURIComponent(String(input)))).toEqual([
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

    await waitFor(() => expect(sent(load)).toHaveLength(3));
    expect(sent(load).map(([input]) => decodeURIComponent(String(input)))).toEqual([
      expect.stringMatching(/\/2b-child\.md\/cancel$/),
      expect.stringMatching(/\/1b-now-finished\.md\/cancel$/),
      expect.stringMatching(/\/1a-still-running\.md\/cancel$/)
    ]);
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument();
  });

  it('does not reinterpret a Logs route as a run or step while leaving the page', async () => {
    for (const [kind, route, logsRoute] of [
      ['run', `#run/${run.id}`, `#activity/run/${run.id}`],
      ['step', `#step/${run.id}/${step.name}`, `#activity/step/${run.id}/${step.name}`]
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
    ['Viewer', ReportPage, (candidate: typeof run) => `#report/${candidate.id}/${candidate.steps[0].name}`, (candidate: typeof run) => candidate.steps[0].name]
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
  ] as const)('%s coalesces same-route polls while one is running', async (name, component) => {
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
    let resolvePoll!: (response: Response) => void;
    const pending = new Promise<Response>((resolve) => { resolvePoll = resolve; });
    let pollCall = 0;
    const load = vi.fn(() => {
      if (!polling) return Promise.resolve(Response.json({ ...status, runs: [runningRun] }));
      pollCall += 1;
      return pending;
    });
    window.location.hash = name === 'Run'
      ? `#run/${run.id}`
      : name === 'Step' ? `#step/${run.id}/${step.name}` : `#report/${run.id}/${step.name}`;
    const view = name === 'Run'
      ? render(RunPage, { fetcher: load, poll: true })
      : name === 'Step'
        ? render(StepPage, { fetcher: load, poll: true, connect: () => (async function* () {})() })
        : render(component, { fetcher: load, poll: true });
    await screen.findByRole('heading', { name: name === 'Run' ? run.id : step.name });

    polling = true;
    const firstPoll = pollers[0]();
    const secondPoll = pollers[0]();
    await waitFor(() => expect(pollCall).toBe(1));
    resolvePoll(Response.json({ ...status, runs: [doneRun] }));
    await Promise.all([firstPoll, secondPoll]);
    expect(pollCall).toBe(1);
    if (name === 'Viewer') await screen.findByRole('heading', { name: step.name });
    else if (name === 'Step') await screen.findByRole('button', { name: 'Retry' });
    else await waitFor(() => expect(screen.queryByRole('button', { name: 'Cancel' })).not.toBeInTheDocument());
    if (name === 'Viewer') expect(screen.getByRole('heading', { name: step.name })).toBeVisible();
    else expect(screen.queryByRole('button', { name: 'Cancel' })).not.toBeInTheDocument();
    view.unmount();
  });

  it('Runs coalesces same-route polls while one is running', async () => {
    const running = { ...run, finished: '', steps: [{ ...step, status: 'running', finished: '' }] };
    const done = { ...run, steps: [{ ...step, status: 'done' }] };
    const pollers: Array<() => Promise<void>> = [];
    vi.spyOn(window, 'setInterval').mockImplementation((handler) => {
      pollers.push(handler as () => Promise<void>);
      return pollers.length as never;
    });
    let resolvePoll!: (response: Response) => void;
    const pending = new Promise<Response>((resolve) => { resolvePoll = resolve; });
    let polling = false;
    let pollCall = 0;
    const load = vi.fn((input: RequestInfo | URL) => {
      if (String(input).includes('/api/runs?')) return Promise.resolve(Response.json({ items: [running], next_cursor: null }));
      if (!polling) return Promise.resolve(Response.json({ ...status, runs: [running] }));
      pollCall += 1;
      return pending;
    });
    render(RunsPage, { fetcher: load, poll: true });
    await screen.findByRole('table', { name: 'Runs' });

    polling = true;
    const firstPoll = pollers[0]();
    const secondPoll = pollers[0]();
    await waitFor(() => expect(pollCall).toBe(1));
    resolvePoll(Response.json({ ...status, runs: [done] }));
    await Promise.all([firstPoll, secondPoll]);
    await screen.findByRole('img', { name: 'done' });

    expect(screen.getByRole('img', { name: 'done' })).toBeVisible();
  });

  it.each([
    ['Run', RunPage, 'Retry failed'],
    ['Step', StepPage, 'Retry']
  ] as const)('%s always refreshes after an action that overlaps a poll', async (name, component, actionLabel) => {
    const pollers: Array<() => Promise<void>> = [];
    vi.spyOn(window, 'setInterval').mockImplementation((handler) => {
      pollers.push(handler as () => Promise<void>);
      return pollers.length as never;
    });
    let releasePoll!: (response: Response) => void;
    const pendingPoll = new Promise<Response>((resolve) => { releasePoll = resolve; });
    let getCalls = 0;
    let polling = false;
    const load = vi.fn((_input: RequestInfo | URL, init?: RequestInit) => {
      if (init?.method === 'POST') return Promise.resolve(Response.json(run));
      getCalls += 1;
      if (polling && getCalls === 2) return pendingPoll;
      return Promise.resolve(Response.json({ ...status, runs: [run] }));
    });
    window.location.hash = name === 'Run'
      ? `#run/${run.id}`
      : `#step/${run.id}/${step.name}`;
    const view = name === 'Run'
      ? render(RunPage, { fetcher: load, poll: true })
      : render(component, { fetcher: load, poll: true, connect: () => (async function* () {})() });
    await screen.findByRole('button', { name: actionLabel });

    polling = true;
    const poll = pollers[0]();
    await waitFor(() => expect(getCalls).toBe(2));
    const action = userEvent.setup().click(screen.getByRole('button', { name: actionLabel }));
    await waitFor(() => expect(sent(load)).not.toHaveLength(0));
    expect(getCalls).toBe(2);
    releasePoll(Response.json({ ...status, runs: [run] }));
    await Promise.all([poll, action]);
    await waitFor(() => expect(getCalls).toBe(3));
    view.unmount();
  });

  it.each([
    ['Run', RunPage],
    ['Step', StepPage],
    ['Viewer', ReportPage]
  ] as const)('%s lets the first poll join a slower initial load', async (name, component) => {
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
    const poll = pollers[0]();
    expect(load).toHaveBeenCalledOnce();
    finishInitial(Response.json({ ...status, runs: [run] }));
    await Promise.all([initial, poll]);

    await waitFor(() => expect(view.container.querySelector('[data-route]')).toHaveAttribute('aria-busy', 'false'));
    view.unmount();
  });

  it.each([
    [{ state: 'cut', limit_mb: 200 }, 'Stored up to 200 MB of an attempt, cut on '],
    [{ state: 'removed', keep_days: 7 }, 'Removed after 7 days, on ']
  ] as const)('shows the timestamp of %s output in the header', async (output, prefix) => {
    window.location.hash = `#step/${run.id}/${step.name}`;
    const at = '2026-12-22T15:30:00Z';
    const when = instant(at);
    render(StepPage, { fetcher: fetcher({ ...run, steps: [{ ...step, output: { ...output, at } }] }), poll: false, connect: () => (async function* () {})() });
    expect(await screen.findByText(prefix + when)).toBeVisible();
  });

  it('Step exposes views and preserves details once', async () => {
    window.location.hash = `#step/${run.id}/${step.name}`;
    render(StepPage, { fetcher: fetcher(run), poll: false, connect: () => (async function* () {})() });
    await waitFor(() => expect(screen.getByRole('heading', { name: step.name })).toBeVisible());
    expect(screen.getAllByRole('tab').map((tab) => tab.textContent?.trim())).toEqual(expect.arrayContaining(['Output log', 'Answer', 'Report']));
    expect(screen.queryByRole('tab', { name: 'Details' })).toBeNull();
    const details = screen.getByRole('complementary', { name: 'Step details' });
    expect(within(details).getByText('Usage-limit waits')).toBeVisible();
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
    expect((await moreActions()).getByRole('menuitem', { name: 'Run again' })).toHaveAttribute('href', `#prompts/add/history/${run.id}/${step.name}`);
    await userEvent.setup().keyboard('{Escape}');
    await userEvent.setup().click(screen.getByRole('tab', { name: 'Report' }));
    await userEvent.setup().click(screen.getByRole('button', { name: 'Regenerate report' }));
    await waitFor(() => expect(load.mock.calls.some(([input, init]) => init?.method === 'POST' && String(input).endsWith('/report'))).toBe(true));
    await userEvent.setup().click((await moreActions()).getByRole('menuitem', { name: 'Rerun chain from here' }));
    expect(screen.getByRole('alertdialog', { name: 'Rerun chain' })).toBeVisible();
    view.unmount();

    window.location.hash = `#step/${run.id}/${step.name}/rerun`;
    const rerunView = render(StepPage, { fetcher: fetcher(run), poll: false, connect: () => (async function* () {})() });
    await waitFor(() => expect(screen.getByRole('heading', { name: step.name })).toBeVisible());
    expect(screen.getByRole('button', { name: 'Rerun chain from here' })).toBeVisible();
    expect((await moreActions()).getAllByRole('menuitem')[0]).toHaveTextContent('Retry');
    rerunView.unmount();

    window.location.hash = `#step/${run.id}/${step.name}`;
    render(StepPage, { fetcher: fetcher({ ...run, archive: { state: 'removed', at: '2026-12-29T00:00:00Z', keep_days: 7 } }), poll: false, connect: () => (async function* () {})() });
    await waitFor(() => expect(screen.getByRole('heading', { name: step.name })).toBeVisible());
    expect(screen.getByRole('button', { name: 'Retry' })).toBeDisabled();
    const more = await moreActions();
    expect(more.getByRole('menuitem', { name: 'Rerun chain from here' })).toBeDisabled();
    expect(more.getByRole('menuitem', { name: 'Run again' })).toBeDisabled();
    expect(more.getByRole('menuitem', { name: 'Run again' })).toHaveAttribute('title', 'Prompts removed after 7 days.');
    expect(screen.getByText('Prompts removed after 7 days.')).toBeVisible();
    await userEvent.setup().keyboard('{Escape}');
    await userEvent.setup().click(screen.getByRole('tab', { name: 'Report' }));
    expect(screen.getByRole('button', { name: 'Regenerate report' })).toBeEnabled();
  });

  it('Viewer loads reports inside the app and announces an unavailable document', async () => {
    window.location.hash = `#report/${run.id}/${step.name}`;
    const view = render(ReportPage, { fetcher: fetcher(run), poll: false });
    await waitFor(() => expect(screen.getByTitle(`Report for ${step.name}`)).toHaveAttribute('src', expect.stringMatching(/\/responses\/.*\.html$/)));
    await view.rerender({ fetcher: fetcher({ ...run, steps: [{ ...step, report: '' }] }), poll: false });
    await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent('Not generated'));
    expect(screen.getByRole('button', { name: 'Generate report' })).toBeEnabled();
  });

  it('keeps a generated page in a titled frame', async () => {
    window.location.hash = `#page/${run.id}/${step.name}`;
    render(PagePage, { fetcher: fetcher({ ...run, steps: [{ ...step, page: true }] }), poll: false });
    expect(await screen.findByTitle(`Page for ${step.name}`)).toBeVisible();
  });
});
