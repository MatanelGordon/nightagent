import { afterEach, describe, expect, it, vi } from 'vitest';
import { addQueueEntry, deleteQueueEntry, getWaiting, moveToDrafts, QueueClientError, relistSource, setRequiresSuccess, updateQueueEntry } from './index';
import type { QueueState } from './types';

const queue: QueueState = { revision: 'aaaaaaaaaaaaaaaa', chains: [], entries: [], by_name: { source: '', waiting: 0 }, issue: null };

afterEach(() => vi.useRealTimers());

describe('queue client', () => {
  it.each([
    ['a waiting list', getWaiting, ''],
    ['a source refresh', relistSource, 'lab']
  ] as const)('lets %s use the full five-minute service limit, then times out', async (_label, read, source) => {
    vi.useFakeTimers();
    const fetcher = vi.fn((_input: RequestInfo | URL, init?: RequestInit) => new Promise<Response>((_resolve, reject) => {
      init?.signal?.addEventListener('abort', () => reject(init.signal?.reason), { once: true });
    }));
    const reading = read(source, fetcher);
    const timedOut = expect(reading).rejects.toMatchObject({ name: 'TimeoutError' });

    await vi.advanceTimersByTimeAsync(300_000);
    expect(fetcher.mock.calls[0][1]?.signal?.aborted).toBe(false);
    await vi.advanceTimersByTimeAsync(15_000);

    await timedOut;
  });

  it('uses the displayed queue revision for every mutation and supports dry runs', async () => {
    const fetcher = vi.fn(async (_input: RequestInfo | URL, _init?: RequestInit) => new Response(JSON.stringify({ queue }), { status: 200, headers: { 'Content-Type': 'application/json' } }));
    await addQueueEntry({ name: 'one.md', content: 'One', new_chain: true }, queue, true, fetcher);
    await updateQueueEntry('one', { name: 'renamed.md' }, queue, fetcher);
    await deleteQueueEntry('one', queue, fetcher);
    await moveToDrafts(queue, fetcher);
    for (const [, init] of fetcher.mock.calls) expect(new Headers(init?.headers).get('If-Match')).toBe('"aaaaaaaaaaaaaaaa"');
    expect(JSON.parse(String(fetcher.mock.calls[0][1]?.body))).toMatchObject({ dry_run: true, new_chain: true });
    const [moved, init] = fetcher.mock.calls[3];
    expect([init?.method, new URL(String(moved)).pathname, init?.body]).toEqual(['POST', '/api/queue/drafts', '{}']);
  });

  it('setRequiresSuccess sends If-Match and the one field', async () => {
    const fetcher = vi.fn(async (_input: RequestInfo | URL, _init?: RequestInit) => new Response(JSON.stringify({ id: 'one', requires_success: true }), { status: 200, headers: { 'Content-Type': 'application/json' } }));
    await expect(setRequiresSuccess('one', true, queue, fetcher)).resolves.toMatchObject({ requires_success: true });
    const [address, init] = fetcher.mock.calls[0];
    expect([init?.method, new URL(String(address)).pathname, init?.body]).toEqual(['PUT', '/api/queue/one', '{"requires_success":true}']);
    expect(new Headers(init?.headers).get('If-Match')).toBe('"aaaaaaaaaaaaaaaa"');
  });

  it('keeps stable queue error codes, fields, and retryability', async () => {
    const fetcher = vi.fn(async (_input: RequestInfo | URL, _init?: RequestInit) => new Response(JSON.stringify({ error: 'Another prompt in the queue has this name.', code: 'name_taken', retryable: false, fields: { name: 'taken' } }), {
      status: 409, headers: { 'Content-Type': 'application/json' }
    }));
    await expect(addQueueEntry({ name: 'one.md', content: 'One', new_chain: true }, queue, true, fetcher)).rejects.toMatchObject<Partial<QueueClientError>>({
      name: 'QueueClientError', status: 409, code: 'name_taken', retryable: false, fields: { name: 'taken' }
    });
  });
});
