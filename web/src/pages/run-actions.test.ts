import { render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { get } from 'svelte/store';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { dismiss, notices } from '../lib/notices';
import RunPage from './run/RunPage.svelte';
import RunsPage from './runs/RunsPage.svelte';
import StepPage from './step/StepPage.svelte';
import TonightPage from './tonight/TonightPage.svelte';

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
    const tonight = render(TonightPage, { fetcher: pageFetcher(), poll: false });
    await screen.findAllByRole('link', { name: failedStep.name });
    expect(tonight.container.querySelector('[data-run-summary]')).toHaveClass('w-full', 'desk:w-auto', 'desk:flex-1');
    expect(tonight.container.querySelector('[data-run-actions]')).toHaveClass('w-full', 'desk:w-auto');
    tonight.unmount();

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
    const tonight = render(TonightPage, { fetcher: pageFetcher(unavailable, []), poll: false });

    expect(await screen.findByRole('button', { name: 'Run now' })).toBeDisabled();
    const firstTonightLink = screen.getByRole('link', { name: 'Add a prompt' });
    expect(firstTonightLink).toHaveAttribute('href', '#prompts/add');
    expect(firstTonightLink.closest('p')?.textContent).toBe('Nothing is scheduled · Add a prompt');
    tonight.unmount();

    const finishedUnavailable = { ...baseStatus, start: { ok: false, code: 'nothing_scheduled' } };
    const finishedTonight = render(TonightPage, { fetcher: pageFetcher(finishedUnavailable), poll: false });
    expect(await screen.findByRole('button', { name: 'Run now' })).toBeDisabled();
    const finishedTonightLink = screen.getByRole('link', { name: 'Add a prompt' });
    expect(finishedTonightLink).toHaveAttribute('href', '#prompts/add');
    expect(finishedTonightLink.closest('p')?.textContent).toBe('Nothing is scheduled · Add a prompt');
    finishedTonight.unmount();

    render(RunsPage, { fetcher: pageFetcher(unavailable, []), poll: false });
    await waitFor(() => expect(screen.getAllByRole('button', { name: 'Run now' })).toHaveLength(2));
    for (const button of screen.getAllByRole('button', { name: 'Run now' })) expect(button).toBeDisabled();
    const links = screen.getAllByRole('link', { name: 'Add a prompt' });
    expect(links).toHaveLength(2);
    for (const link of links) {
      expect(link).toHaveAttribute('href', '#prompts/add');
      expect(link.closest('p')?.textContent).toBe('Nothing is scheduled · Add a prompt');
    }
  });

  it('separates a failed count from the step count', async () => {
    render(RunsPage, { fetcher: pageFetcher(), poll: false });
    const failed = await screen.findByText('1 failed');
    expect(failed.parentElement?.textContent).toBe('1 step · 1 failed');
  });

  it('treats a missing start state from an older server as available', async () => {
    const tonight = render(TonightPage, { fetcher: pageFetcher({ ...baseStatus, runs: [] }, []), poll: false });
    expect(await screen.findByRole('button', { name: 'Run now' })).toBeEnabled();
    tonight.unmount();

    render(RunsPage, { fetcher: pageFetcher({ ...baseStatus, runs: [] }, []), poll: false });
    await waitFor(() => expect(screen.getAllByRole('button', { name: 'Run now' })).toHaveLength(2));
    for (const button of screen.getAllByRole('button', { name: 'Run now' })) expect(button).toBeEnabled();
  });

  it('shows a reason without a trailing separator when there is no link', async () => {
    const active = { ...baseStatus, runs: [], start: { ok: false, code: 'run_active' } };
    render(TonightPage, { fetcher: pageFetcher(active, []), poll: false });

    const reason = await screen.findByText('A run is in progress');
    expect(reason.textContent).toBe('A run is in progress');
    expect(reason.querySelector('a')).toBeNull();
  });

  it.each([
    ['Tonight', TonightPage],
    ['Runs', RunsPage]
  ] as const)('%s shows a safe start refusal and resolves it after a successful start', async (name, Component) => {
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
    const view = render(Component, { fetcher: api, poll: false } as never);
    const buttons = await screen.findAllByRole('button', { name: 'Run now' });

    await userEvent.setup().click(buttons[0]);
    await waitFor(() => expect(get(notices).find(({ key }) => key === 'start-run')?.text)
      .toBe('Nothing is scheduled. Add a prompt first.'));
    expect(get(notices)[0].text).not.toContain('private server detail');

    refused = false;
    await userEvent.setup().click(buttons[0]);
    await waitFor(() => expect(get(notices).find(({ key }) => key === 'start-run')).toBeUndefined());
    view.unmount();
  });

  it('keeps timing help visible for every in-place retry and rerun path', async () => {
    const tonight = render(TonightPage, { fetcher: pageFetcher(), poll: false });
    await screen.findAllByRole('link', { name: failedStep.name });
    expect(screen.getByText('Runs now, in this run')).toBeVisible();
    tonight.unmount();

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
    expect(screen.getAllByText('Runs now, in this run')).toHaveLength(2);
    await userEvent.setup().click(screen.getByRole('button', { name: 'Rerun chain from here' }));
    expect(screen.getByRole('alertdialog', { name: 'Rerun chain' })).toHaveTextContent('Runs now, in this run');
  });

  it.each([
    ['Run', RunPage, `#run/${finishedRun.id}`, ['Retry failed']],
    ['Step', StepPage, `#step/${finishedRun.id}/${failedStep.name}`, ['Retry', 'Rerun chain from here']],
    ['Step to rerun', StepPage, `#step/${finishedRun.id}/${failedStep.name}/rerun`, ['Retry', 'Rerun chain from here']]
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
      text: 'The step could not be retried. Try again or check the Logs page.',
      detail: 'another run is active'
    });
    await poller?.();
    expect(get(notices).some(({ key }) => key?.startsWith('retry-step:'))).toBe(true);

    retryFails = false;
    await userEvent.setup().click(retry);
    await waitFor(() => expect(get(notices).some(({ key }) => key?.startsWith('retry-step:'))).toBe(false));
  });

  it('shows Step rerun and report refusals as notices with the server reason in detail', async () => {
    const api = vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
      if (init?.method === 'POST') return Promise.resolve(json({ error: 'select a finished step' }, 409));
      return Promise.resolve(json({ ...baseStatus, runs: [finishedRun] }));
    });
    window.location.hash = `#step/${finishedRun.id}/${failedStep.name}`;
    render(StepPage, { fetcher: api, poll: false, connect: silentLog });
    await screen.findByRole('heading', { name: failedStep.name });

    await userEvent.setup().click(screen.getByRole('button', { name: 'Rerun chain from here' }));
    await userEvent.setup().click(within(screen.getByRole('alertdialog', { name: 'Rerun chain' })).getByRole('button', { name: 'Rerun chain' }));
    await waitFor(() => expect(get(notices).some(({ key }) => key?.startsWith('rerun-step:'))).toBe(true));
    expect(screen.queryByText('select a finished step')).not.toBeInTheDocument();
    expect(get(notices).find(({ key }) => key?.startsWith('rerun-step:'))).toMatchObject({ detail: 'select a finished step' });

    await userEvent.setup().click(screen.getByRole('button', { name: 'Generate report' }));
    await waitFor(() => expect(get(notices).find(({ key }) => key?.startsWith('report-step:'))).toMatchObject({
      text: 'The report could not be generated. Try again or check the Logs page.',
      detail: 'select a finished step'
    }));
    expect(screen.queryByText('select a finished step')).not.toBeInTheDocument();
  });

  it.each([
    ['Tonight', TonightPage, 'Retry'],
    ['Runs', RunsPage, 'Run now']
  ] as const)('keeps a %s action error through a successful poll', async (_name, Component, buttonName) => {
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
    render(Component, { fetcher: api, poll: true } as never);
    const button = buttonName === 'Run now'
      ? (await screen.findAllByRole('button', { name: buttonName }))[0]
      : await screen.findByRole('button', { name: buttonName });

    await userEvent.setup().click(button);
    await waitFor(() => expect(get(notices).some(({ tone }) => tone === 'error')).toBe(true));
    const id = get(notices).find(({ tone }) => tone === 'error')?.id;
    await poller?.();
    expect(get(notices).some((notice) => notice.id === id)).toBe(true);
  });
});
