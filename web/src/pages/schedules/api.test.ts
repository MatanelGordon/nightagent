import { afterEach, describe, expect, it, vi } from 'vitest';
import { onRequestFailed } from '../../lib/api';
import { listAllSchedules, previewDates, readSchedule } from './api';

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

const capabilities = { enabled: true, scripts_enabled: true, service_timezone: 'UTC', default_time: '09:00', scan_issues: [] };
const item = (n: number) => ({ id: `s${n}`, name: `S ${n}`, revision: 'r', enabled: true, timezone: 'UTC', type: 'daily', summary: '', state: 'scheduled' });
const page = (from: number, to: number, next = '') => Response.json({ capabilities, items: Array.from({ length: to - from }, (_, i) => item(from + i)), next_cursor: next });

describe('listAllSchedules', () => {
  afterEach(() => vi.unstubAllGlobals());

  it('reads every page and keeps the capabilities of the first', async () => {
    const fetcher = vi.fn()
      .mockResolvedValueOnce(page(0, 200, 'c1'))
      .mockResolvedValueOnce(Response.json({ capabilities: { ...capabilities, enabled: false }, items: [item(200)], next_cursor: '' }));
    vi.stubGlobal('fetch', fetcher);
    const list = await listAllSchedules({ q: 'x' });
    expect(list.items).toHaveLength(201);
    expect(list.capabilities.enabled).toBe(true);
    const urls = fetcher.mock.calls.map(([url]) => new URL(String(url), 'http://x').searchParams);
    expect(urls[0].get('limit')).toBe('200');
    expect(urls[0].get('q')).toBe('x');
    expect(urls[0].get('cursor')).toBeNull();
    expect(urls[1].get('cursor')).toBe('c1');
  });

  it('starts over when the list changed, at most three times', async () => {
    const changed = () => Response.json({ error: 'The list changed.', code: 'list_changed' }, { status: 409 });
    const fetcher = vi.fn()
      .mockResolvedValueOnce(page(0, 1, 'c1')).mockResolvedValueOnce(changed())
      .mockResolvedValueOnce(page(0, 2));
    vi.stubGlobal('fetch', fetcher);
    expect((await listAllSchedules()).items).toHaveLength(2);
    expect(fetcher).toHaveBeenCalledTimes(3);

    const always = vi.fn(async () => changed());
    vi.stubGlobal('fetch', always);
    await expect(listAllSchedules()).rejects.toThrow('The list changed.');
    expect(always).toHaveBeenCalledTimes(4);
  });

  it('stops when a cursor comes twice', async () => {
    const fetcher = vi.fn(async () => page(0, 1, 'same'));
    vi.stubGlobal('fetch', fetcher);
    const list = await listAllSchedules();
    expect(list.items).toHaveLength(1);
    expect(fetcher).toHaveBeenCalledTimes(2);
  });

  it('keeps one copy, the later one, of a schedule that moved to a later page while the list was read', async () => {
    const answer = (ids: string[], name: string, next_cursor: string) => Response.json({ items: ids.map((id) => ({ id, name })), capabilities: {}, next_cursor });
    vi.stubGlobal('fetch', vi.fn().mockResolvedValueOnce(answer(['moves', 'a'], 'old', 'c1')).mockResolvedValueOnce(answer(['b', 'moves'], 'new', '')));
    expect((await listAllSchedules()).items.map(({ id, name }) => `${id} ${name}`)).toEqual(['a old', 'b new', 'moves new']);
  });
});

describe('previewDates', () => {
  afterEach(() => vi.unstubAllGlobals());

  it('sends the zone and the rule, and the script only for a script', async () => {
    const fetcher = vi.fn(async () => Response.json({ occurrences: [{ at: 'a' }], warnings: [] }));
    vi.stubGlobal('fetch', fetcher);
    await previewDates('Asia/Tokyo', { type: 'script' }, 'print()');
    const body = () => JSON.parse(String((fetcher.mock.calls.at(-1) as unknown as [string, RequestInit])[1].body));
    expect(body()).toEqual({ timezone: 'Asia/Tokyo', schedule: { type: 'script' }, script: 'print()', count: 5 });
    await previewDates('Asia/Tokyo', { type: 'daily', at: '09:00' }, 'print()');
    expect(body()).toEqual({ timezone: 'Asia/Tokyo', schedule: { type: 'daily', at: '09:00' }, count: 5 });
  });
});
