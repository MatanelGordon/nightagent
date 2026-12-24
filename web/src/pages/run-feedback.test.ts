import { render, screen, waitFor } from '@testing-library/svelte';
import { get } from 'svelte/store';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { dismiss, notices } from '../lib/notices';
import RunPage from './run/RunPage.svelte';
import RunsPage from './runs/RunsPage.svelte';
import TonightPage from './tonight/TonightPage.svelte';

const zero = '0001-01-01T00:00:00Z';
const step = {
  name: '1a-work.md', chain: 'a', slug: 'work', status: 'failed', attempts: 1, failures: 1, waits: 0,
  started: '2026-12-21T22:39:04Z', finished: '2026-12-21T22:45:52Z', next: zero,
  events: [{ at: '2026-12-21T22:45:52Z', status: 'failed', note: 'Stopped' }], options: {}
};
const run = {
  id: '2026-12-21_2239', started: '2026-12-21T22:39:02Z', finished: '2026-12-21T22:46:00Z',
  stop: zero, cutoff: zero, paused: false, steps: [step]
};
const status = { runs: [run], next: '2026-12-22T22:39:00Z', timezone: 'UTC', healthy: true, start: { ok: true } };
const json = (body: unknown, code = 200) => Response.json(body, { status: code });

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

describe('poll feedback', () => {
  it.each([
    ['Tonight', TonightPage, 'tonight'],
    ['Runs', RunsPage, 'runs'],
    ['Run', RunPage, 'run']
  ] as const)('%s keeps one poll notice outside its content and resolves it after recovery', async (_name, Component, route) => {
    if (route === 'run') window.location.hash = `#run/${run.id}`;
    let result: 'good' | 'bad' = 'good';
    const pollers: Array<() => Promise<void>> = [];
    vi.spyOn(window, 'setInterval').mockImplementation((handler) => {
      pollers.push(handler as () => Promise<void>);
      return pollers.length as never;
    });
    const api = vi.fn((input: RequestInfo | URL) => {
      if (String(input).includes('/api/runs?')) return Promise.resolve(json({ items: [run], next_cursor: null }));
      return Promise.resolve(result === 'bad' ? json({ error: 'The status could not be read.' }, 503) : json(status));
    });
    const view = render(Component, { fetcher: api, poll: true } as never);
    await screen.findByText(run.id);
    const page = view.container.querySelector<HTMLElement>(`[data-route="${route}"]`)!;
    const children = page.childElementCount;

    result = 'bad';
    await pollers[0]();
    await pollers[0]();
    await waitFor(() => expect(get(notices).filter(({ key }) => key === `load:${route}`)).toHaveLength(1));
    expect(page.childElementCount).toBe(children);
    expect(page.querySelector('[role="alert"]')).toBeNull();

    result = 'good';
    await pollers[0]();
    await waitFor(() => expect(get(notices).find(({ key }) => key === `load:${route}`)).toBeUndefined());
  });

  it.each([
    ['Tonight', TonightPage, 'tonight'],
    ['Runs', RunsPage, 'runs']
  ] as const)('%s does not start another poll while one is running', async (_name, Component, route) => {
    const pollers: Array<() => Promise<void>> = [];
    vi.spyOn(window, 'setInterval').mockImplementation((handler) => {
      pollers.push(handler as () => Promise<void>);
      return pollers.length as never;
    });
    let statusCalls = 0;
    let slow = false;
    let release!: (value: Response) => void;
    const pending = new Promise<Response>((resolve) => { release = resolve; });
    const api = vi.fn((input: RequestInfo | URL) => {
      if (String(input).includes('/api/runs?')) return Promise.resolve(json({ items: [run], next_cursor: null }));
      statusCalls += 1;
      return slow ? pending : Promise.resolve(json(status));
    });
    render(Component, { fetcher: api, poll: true } as never);
    await screen.findByText(run.id);
    await waitFor(() => expect(statusCalls).toBe(1));
    await pollers[0]();
    await Promise.resolve();
    const settledCalls = statusCalls;

    slow = true;
    const first = pollers[0]();
    const second = pollers[0]();
    await Promise.resolve();
    const callsWhilePending = statusCalls;
    slow = false;
    release(json(status));
    await Promise.all([first, second]);

    expect(callsWhilePending, route).toBe(settledCalls + 1);
  });
});
