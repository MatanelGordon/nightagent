import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  duration, elapsed, formatClock, formatInstant, getRoutedRun, getRun, graphFor, isTerminal, maxAttempts, runState,
  startRun, stepState, type Run
} from './run-data';

const run: Run = {
  id: 'night', started: '2026-12-21T22:39:02Z', finished: '', stop: '', cutoff: '', paused: false,
  steps: ['done', 'failed', 'not_started', 'not_started'].map((status, index) => ({
    name: `${index + 1}a-step.md`, chain: 'a', slug: `step-${index + 1}`, status,
    attempts: 1, failures: status === 'failed' ? 1 : 0, waits: 0,
    started: '2026-12-21T22:39:02Z', finished: status === 'done' || status === 'failed' ? '2026-12-21T22:40:02Z' : '', next: '', events: []
  }))
};

afterEach(() => vi.useRealTimers());

describe('run graph data', () => {
  it('keeps every edge after a failure blocked and exposes local actions', () => {
    const graph = graphFor(run);
    expect(graph.edges.map((edge) => edge.state)).toEqual(['done', 'blocked', 'blocked']);
    expect(graph.nodes[0]).toMatchObject({ logHref: '#step/night/1a-step.md' });
  });

  it('does not request a detail that cannot exist on an empty service', async () => {
    const fetcher = async () => new Response(JSON.stringify({ runs: [], next: '', timezone: 'UTC', healthy: true }));
    await expect(getRoutedRun('missing', fetcher)).resolves.toBeNull();
  });

  it('limits the routed status read to 15 seconds', async () => {
    vi.useFakeTimers();
    const fetcher = vi.fn((_input: RequestInfo | URL, init?: RequestInit) => new Promise<Response>((_resolve, reject) => {
      init?.signal?.addEventListener('abort', () => reject(init.signal?.reason), { once: true });
    }));
    const reading = getRoutedRun('missing', fetcher);
    const timedOut = expect(reading).rejects.toMatchObject({ name: 'TimeoutError' });

    await vi.advanceTimersByTimeAsync(15_000);

    await timedOut;
  });

  it('limits a run detail read to 15 seconds', async () => {
    vi.useFakeTimers();
    const fetcher = vi.fn((_input: RequestInfo | URL, init?: RequestInit) => new Promise<Response>((_resolve, reject) => {
      init?.signal?.addEventListener('abort', () => reject(init.signal?.reason), { once: true });
    }));
    const reading = getRun('night', fetcher);
    const timedOut = expect(reading).rejects.toMatchObject({ name: 'TimeoutError' });

    await vi.advanceTimersByTimeAsync(15_000);

    await timedOut;
  });

  it('only reports a maximum attempt count when the step exposes its retry override', () => {
    expect(maxAttempts(run.steps[0])).toBeUndefined();
    expect(maxAttempts({ ...run.steps[0], attempts: 2, options: { max_retries: 4 } })).toBe(5);
  });

  it('presents retry backoff as waiting with its next retry countdown', () => {
    const retrying = {
      ...run,
      steps: [{ ...run.steps[0], status: 'retrying', finished: '', next: new Date(Date.now() + 60_000).toISOString() }]
    };

    expect(stepState('retrying')).toBe('waiting');
    expect(runState(retrying)).toBe('waiting');
    expect(graphFor(retrying).nodes[0].summary).toMatch(/^retries in /);
  });

  it('counts a step that went on in the chain as ended, and not as a failure of its run', () => {
    const closed = { ...run, finished: '2026-12-21T22:50:00Z', steps: [run.steps[0], { ...run.steps[2], status: 'moved', attempts: 0 }] };

    expect([stepState('moved'), isTerminal('moved'), runState(closed)]).toEqual(['moved', true, 'done']);
    expect(graphFor(closed).edges.map((edge) => edge.state)).toEqual(['done']);
  });

  it('keeps the shared formatting and start aliases available to existing callers', () => {
    expect(duration(72_000)).toBe('1 min 12 s');
    expect(elapsed('2026-12-21T22:39:02Z', '2026-12-21T22:40:14Z')).toBe('1 min 12 s');
    expect(formatInstant('2026-12-21T22:39:02Z')).not.toBe('—');
    expect(formatClock('2026-12-21T22:39:02Z')).not.toBe('—');
    expect(startRun).toBeTypeOf('function');
  });
});
