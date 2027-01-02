import { afterEach, describe, expect, it, vi } from 'vitest';
import { displayZone, instant } from './format';
import { readQueue, readRuns, readStatus } from './page-reads';
import { QueueClientError } from './queue';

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

  it('shows times in the zone that the status names', async () => {
    const fetcher = vi.fn(async () => Response.json({ runs: [], timezone: 'Asia/Tokyo', healthy: true }));
    try {
      await readStatus(fetcher);
      expect(instant('2026-12-28T02:00:00Z')).toBe('28 Dec 11:00 GMT+9');
    } finally { displayZone.set(undefined); }
  });

  it('keeps queue error details for page-specific recovery', async () => {
    const fetcher = vi.fn(async () => new Response(JSON.stringify({
      error: 'The queue could not be read.', code: 'queue_unavailable', retryable: true
    }), { status: 503, headers: { 'Content-Type': 'application/json' } }));

    await expect(readQueue(fetcher)).rejects.toMatchObject<Partial<QueueClientError>>({
      name: 'QueueClientError', message: 'The queue could not be read.', status: 503,
      code: 'queue_unavailable', retryable: true
    });
  });
});
