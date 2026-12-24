import { afterEach, describe, expect, it, vi } from 'vitest';
import { readQueue, readRuns, readStatus } from './page-reads';

afterEach(() => vi.useRealTimers());

describe('page reads', () => {
  it('limits status, runs, and queue reads to 15 seconds', async () => {
    vi.useFakeTimers();
    const fetcher = vi.fn((_input: RequestInfo | URL, init?: RequestInit) => new Promise<Response>((_resolve, reject) => {
      init?.signal?.addEventListener('abort', () => reject(init.signal?.reason), { once: true });
    }));
    const reads = [readStatus(fetcher), readRuns('', fetcher), readQueue(fetcher)];
    const settled = Promise.allSettled(reads);

    await vi.advanceTimersByTimeAsync(14_999);
    expect(fetcher.mock.calls.every(([, init]) => !init?.signal?.aborted)).toBe(true);
    await vi.advanceTimersByTimeAsync(1);

    expect(await settled).toEqual([
      expect.objectContaining({ status: 'rejected', reason: expect.objectContaining({ name: 'TimeoutError' }) }),
      expect.objectContaining({ status: 'rejected', reason: expect.objectContaining({ name: 'TimeoutError' }) }),
      expect.objectContaining({ status: 'rejected', reason: expect.objectContaining({ name: 'TimeoutError' }) })
    ]);
    expect(fetcher.mock.calls.map(([input]) => new URL(String(input)).pathname)).toEqual([
      '/api/status', '/api/runs', '/api/queue'
    ]);
  });
});
