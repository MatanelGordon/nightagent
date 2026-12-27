import { render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { get } from 'svelte/store';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { dismiss, notices } from '../lib/notices';
import RunPage from './run/RunPage.svelte';
import RunsPage from './runs/RunsPage.svelte';
import StepPage from './step/StepPage.svelte';
import { moreActions } from './step/test-actions';

const zero = '0001-01-01T00:00:00Z';
const failedStep = {
  name: '1a-work.md', chain: 'a', slug: 'work', status: 'failed', attempts: 1, failures: 1, waits: 0,
  started: '2026-12-21T22:39:04Z', finished: '2026-12-21T22:45:52Z', next: zero,
  events: [{ at: '2026-12-21T22:45:52Z', status: 'failed', note: 'Stopped' }], options: {}
};
const finishedRun = {
  id: '2026-12-21_2239', started: '2026-12-21T22:39:02Z', finished: '2026-12-21T22:46:00Z',
  stop: zero, cutoff: zero, paused: false, steps: [failedStep]
};
const baseStatus = { runs: [finishedRun], next: '2026-12-22T22:39:00Z', timezone: 'UTC', healthy: true };
const json = (body: unknown, status = 200) => Response.json(body, { status });
const silentLog = () => (async function* () {})();

function pageFetcher(status = baseStatus, runs = [finishedRun]) {
  return vi.fn((input: RequestInfo | URL) => Promise.resolve(
    String(input).includes('/api/runs?') ? json({ items: runs, next_cursor: null }) : json(status)
  ));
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

describe('run action feedback', () => {
  it('keeps run summaries full width above their actions through tablet layouts', async () => {
    const runs = render(RunsPage, { fetcher: pageFetcher(), poll: false });
    await screen.findByRole('table', { name: 'Runs, newest first' });
    expect(runs.container.querySelector('[data-run-summary]')).toHaveClass('w-full', 'desk:w-auto', 'desk:flex-1');
    expect(runs.container.querySelector('[data-run-actions]')).toHaveClass('w-full', 'desk:w-auto');
    runs.unmount();

    window.location.hash = `#run/${finishedRun.id}`;
    const run = render(RunPage, { fetcher: pageFetcher(), poll: false });
    await screen.findByRole('heading', { name: finishedRun.id });
    expect(run.container.querySelector('[data-run-summary]')).toHaveClass('w-full', 'desk:w-auto', 'desk:flex-1');
    expect(run.container.querySelector('[data-run-actions]')).toHaveClass('w-full', 'desk:w-auto');
    run.unmount();

    window.location.hash = `#step/${finishedRun.id}/${failedStep.name}`;
    const step = render(StepPage, { fetcher: pageFetcher(), poll: false, connect: silentLog });
    await screen.findByRole('heading', { name: failedStep.name });
    expect(step.container.querySelector('[data-run-actions]')).toHaveClass('w-full', 'desk:w-auto');
  });

  it('disables every Run now button with the first status reason and prompt link', async () => {
    const unavailable = { ...baseStatus, runs: [], start: { ok: false, code: 'nothing_scheduled' } };
    render(RunsPage, { fetcher: pageFetcher(unavailable, []), poll: false });
    await waitFor(() => expect(screen.getAllByRole('button', { name: 'Run now' })).toHaveLength(2));
    for (const button of screen.getAllByRole('button', { name: 'Run now' })) expect(button).toBeDisabled();
    const links = screen.getAllByRole('link', { name: 'Add a prompt' });
    expect(links).toHaveLength(2);
    for (const link of links) {
      expect(link).toHaveAttribute('href', '#prompts/add');
      expect(link.closest('p')?.textContent).toBe('The queue is empty · Add a prompt');
    }
  });

  it('separates a failed count from the step count', async () => {
    render(RunsPage, { fetcher: pageFetcher(), poll: false });
    const failed = await screen.findByText('1 failed');
    expect(failed.parentElement?.textContent).toBe('1 step · 1 failed');
  });

  it('treats a missing start state from an older server as available', async () => {
    render(RunsPage, { fetcher: pageFetcher({ ...baseStatus, runs: [] }, []), poll: false });
    await waitFor(() => expect(screen.getAllByRole('button', { name: 'Run now' })).toHaveLength(2));
    for (const button of screen.getAllByRole('button', { name: 'Run now' })) expect(button).toBeEnabled();
  });

  it('shows a reason without a trailing separator when there is no link', async () => {
    const active = { ...baseStatus, runs: [], start: { ok: false, code: 'run_active' } };
    render(RunsPage, { fetcher: pageFetcher(active, []), poll: false });

    const [reason] = await screen.findAllByText('A run is in progress');
    expect(reason.textContent).toBe('A run is in progress');
    expect(reason.querySelector('a')).toBeNull();
  });

  it('Runs shows a safe start refusal and resolves it after a successful start', async () => {
    let refused = true;
    const api = vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
      if (init?.method === 'POST') {
        return Promise.resolve(refused
          ? json({ error: 'private server detail', code: 'nothing_scheduled', retryable: false }, 409)
          : json(finishedRun, 201));
      }
      if (String(input).includes('/api/runs?')) return Promise.resolve(json({ items: [], next_cursor: null }));
      return Promise.resolve(json({ ...baseStatus, runs: [], start: { ok: true } }));
    });
    const view = render(RunsPage, { fetcher: api, poll: false });
    const buttons = await screen.findAllByRole('button', { name: 'Run now' });

    await userEvent.setup().click(buttons[0]);
    await waitFor(() => expect(get(notices).find(({ key }) => key === 'start-run')?.text)
      .toBe('The queue is empty. Add a prompt first.'));
    expect(get(notices)[0].text).not.toContain('private server detail');

    refused = false;
    await userEvent.setup().click(buttons[0]);
    await waitFor(() => expect(get(notices).find(({ key }) => key === 'start-run')).toBeUndefined());
    view.unmount();
  });

  it('tells the timing of every in-place retry and rerun path', async () => {
    window.location.hash = `#run/${finishedRun.id}`;
    const run = render(RunPage, { fetcher: pageFetcher(), poll: false });
    await screen.findByRole('heading', { name: finishedRun.id });
    expect(screen.getByRole('button', { name: 'Retry failed' })).toBeVisible();
    expect(screen.getByText('Runs now, in this run')).toBeVisible();
    expect(screen.getByText('Choose when it runs')).toBeVisible();
    run.unmount();

    window.location.hash = `#step/${finishedRun.id}/${failedStep.name}`;
    render(StepPage, { fetcher: pageFetcher(), poll: false, connect: silentLog });
    await screen.findByRole('heading', { name: failedStep.name });
    expect(screen.getByRole('button', { name: 'Retry' })).toHaveAccessibleDescription('Runs now, in this run');
    expect(screen.queryByText('Runs now, in this run')).toBeNull();
    await userEvent.setup().click((await moreActions()).getByRole('menuitem', { name: 'Rerun chain from here' }));
    expect(screen.getByRole('alertdialog', { name: 'Rerun chain' })).toHaveTextContent('Runs now, in this run');
  });

  it.each([
    ['Run', RunPage, `#run/${finishedRun.id}`, ['Retry failed']]
  ] as const)('%s keeps its buttons on one line and starts each explanation at the edge of its button', async (_name, Component, hash, labels) => {
    window.location.hash = hash;
    const { container } = render(Component, { fetcher: pageFetcher(), poll: false } as never);
    await screen.findByRole('button', { name: labels[0] });

    expect(container.querySelector('[data-run-actions]')).toHaveClass('items-start');
    const explanations = screen.getAllByText('Runs now, in this run');
    expect(explanations.map((text) => text.previousElementSibling?.textContent?.trim())).toEqual(labels);
    for (const text of explanations) {
      expect(text.parentElement).toHaveClass('flex-col', 'items-start');
      expect(text.className).not.toMatch(/\b[pm][xl]-/);
    }
  });

  it('keeps a Run action notice through a good refresh and resolves it when retry succeeds', async () => {
    let retryFails = true;
    let poller: (() => Promise<void>) | undefined;
    vi.spyOn(window, 'setInterval').mockImplementation((handler) => {
      poller = handler as () => Promise<void>;
      return 1 as never;
    });
    const api = vi.fn((_input: RequestInfo | URL, init?: RequestInit) => Promise.resolve(
      init?.method === 'POST' && retryFails
        ? json({ error: 'another run is active' }, 409)
        : json({ ...baseStatus, runs: [finishedRun] })
    ));
    window.location.hash = `#run/${finishedRun.id}`;
    render(RunPage, { fetcher: api, poll: true });
    const retry = await screen.findByRole('button', { name: 'Retry failed' });

    await userEvent.setup().click(retry);
    await waitFor(() => expect(get(notices).some(({ key }) => key?.startsWith('retry-step:'))).toBe(true));
    expect(get(notices)[0]).toMatchObject({
      text: 'The step could not be retried. Try again or check the Activity page.',
      detail: 'another run is active'
    });
    await poller?.();
    expect(get(notices).some(({ key }) => key?.startsWith('retry-step:'))).toBe(true);

    retryFails = false;
    await userEvent.setup().click(retry);
    await waitFor(() => expect(get(notices).some(({ key }) => key?.startsWith('retry-step:'))).toBe(false));
  });

  it('shows a Step rerun refusal inside the question and a report refusal as a notice, with the server reason', async () => {
    const api = vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
      if (init?.method === 'POST') return Promise.resolve(json({ error: 'select a finished step' }, 409));
      return Promise.resolve(json({ ...baseStatus, runs: [finishedRun] }));
    });
    window.location.hash = `#step/${finishedRun.id}/${failedStep.name}`;
    render(StepPage, { fetcher: api, poll: false, connect: silentLog });
    await screen.findByRole('heading', { name: failedStep.name });

    await userEvent.setup().click((await moreActions()).getByRole('menuitem', { name: 'Rerun chain from here' }));
    await userEvent.setup().click(within(screen.getByRole('alertdialog', { name: 'Rerun chain' })).getByRole('button', { name: 'Rerun chain' }));
    const question = within(screen.getByRole('alertdialog', { name: 'Rerun chain' }));
    expect(await question.findByRole('alert')).toHaveTextContent('select a finished step');
    expect(get(notices).some(({ key }) => key?.startsWith('rerun-step:'))).toBe(false);
    await userEvent.setup().click(question.getByRole('button', { name: 'Go back' }));

    await userEvent.setup().click(screen.getByRole('tab', { name: 'Report' }));
    await userEvent.setup().click(screen.getByRole('button', { name: 'Generate report' }));
    await waitFor(() => expect(get(notices).find(({ key }) => key?.startsWith('report-step:'))).toMatchObject({
      text: 'The report could not be generated. Try again or check the Activity page.',
      detail: 'select a finished step'
    }));
    expect(screen.queryByText('select a finished step')).not.toBeInTheDocument();
  });

  it('keeps a Runs action error through a successful poll', async () => {
    let poller: (() => Promise<void>) | undefined;
    vi.spyOn(window, 'setInterval').mockImplementation((handler) => {
      poller = handler as () => Promise<void>;
      return 1 as never;
    });
    const api = vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
      if (init?.method === 'POST') return Promise.resolve(json({ error: 'The saved prompt is unavailable.' }, 409));
      if (String(input).includes('/api/runs?')) return Promise.resolve(json({ items: [finishedRun], next_cursor: null }));
      return Promise.resolve(json(baseStatus));
    });
    render(RunsPage, { fetcher: api, poll: true });
    const [button] = await screen.findAllByRole('button', { name: 'Run now' });

    await userEvent.setup().click(button);
    await waitFor(() => expect(get(notices).some(({ tone }) => tone === 'error')).toBe(true));
    const id = get(notices).find(({ tone }) => tone === 'error')?.id;
    await poller?.();
    expect(get(notices).some((notice) => notice.id === id)).toBe(true);
  });
});
