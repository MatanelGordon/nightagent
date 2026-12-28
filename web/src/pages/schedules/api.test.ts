import { afterEach, describe, expect, it, vi } from 'vitest';
import { onRequestFailed } from '../../lib/api';
import { readSchedule } from './api';

describe('schedule API', () => {
  afterEach(() => { vi.useRealTimers(); vi.unstubAllGlobals(); });

  it('reports a definition read time limit as a failure', async () => {
    vi.useFakeTimers();
    const failed = vi.fn();
    const unsubscribe = onRequestFailed(failed);
    const fetcher = vi.fn((_input: RequestInfo | URL, init?: RequestInit) => new Promise<Response>((_resolve, reject) => {
      init?.signal?.addEventListener('abort', () => reject(init.signal?.reason), { once: true });
    }));
    vi.stubGlobal('fetch', fetcher);
    const reading = readSchedule('build-check');
    const timedOut = expect(reading).rejects.toThrow('NightAgent did not answer in time. Check the connection and try again.');

    await vi.advanceTimersByTimeAsync(10_000);

    await timedOut;
    expect(failed).toHaveBeenCalledOnce();
    expect(failed).toHaveBeenCalledWith({
      method: 'GET', path: '/api/schedules/build-check', status: 0,
      message: 'NightAgent did not answer in time. Check the connection and try again.'
    });
    unsubscribe();
  });

  it('reports a failed definition read once and preserves its ETag on success', async () => {
    const failed = vi.fn();
    const unsubscribe = onRequestFailed(failed);
    const fetcher = vi.fn()
      .mockResolvedValueOnce(Response.json({ error: 'The schedule is unavailable.' }, { status: 503 }))
      .mockResolvedValueOnce(Response.json({ id: 'build-check', prompt: '# Check' }, { headers: { ETag: '"two"' } }));
    vi.stubGlobal('fetch', fetcher);

    await expect(readSchedule('build-check')).rejects.toThrow('The schedule is unavailable.');
    expect(failed).toHaveBeenCalledOnce();
    expect(failed).toHaveBeenCalledWith({
      method: 'GET', path: '/api/schedules/build-check', status: 503, message: 'The schedule is unavailable.'
    });
    await expect(readSchedule('build-check')).resolves.toMatchObject({
      definition: { id: 'build-check', prompt: '# Check' }, etag: '"two"'
    });
    expect(failed).toHaveBeenCalledOnce();
    unsubscribe();
  });
});

describe('the first run of an interval', () => {
  it('is shown and read in the zone of the schedule', async () => {
    const { instantOf, wallTime } = await import('./api');
    expect(wallTime('2026-12-26T15:57:17Z', 'Asia/Jerusalem')).toBe('2026-12-26T17:57');
    expect(instantOf('2026-12-26T17:57', 'Asia/Jerusalem')).toBe('2026-12-26T15:57:00Z');
    expect(instantOf('2026-07-01T09:00', 'America/New_York')).toBe('2026-07-01T13:00:00Z');
    expect(instantOf('2026-07-01T09:00', 'UTC')).toBe('2026-07-01T09:00:00Z');
    expect(instantOf('', 'UTC')).toBe('');
    expect(wallTime('2026-12-26T15:57:17Z', 'No/Zone')).toBe('');
  });
});
