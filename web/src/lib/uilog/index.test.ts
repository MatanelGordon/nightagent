import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { installUILog, logUI } from './index';

type Failed = { method: string; path: string; status: number; message: string; [key: string]: unknown };

describe('UI log', () => {
  let fetcher: ReturnType<typeof vi.fn>;
  let uninstall: (() => void) | undefined;
  let reportFailed: ((failed: Failed) => void) | undefined;

  beforeEach(() => {
    vi.useFakeTimers();
    fetcher = vi.fn().mockResolvedValue(new Response(null, { status: 204 }));
    vi.stubGlobal('fetch', fetcher);
    window.location.hash = '#runs';
    uninstall = installUILog((listener) => {
      reportFailed = listener;
      return () => { reportFailed = undefined; };
    });
  });

  afterEach(() => {
    uninstall?.();
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  const sent = () => JSON.parse(String(fetcher.mock.calls[0]?.[1]?.body)) as { entries: Record<string, unknown>[] };

  it('batches entries two seconds after the first and flushes at 20', async () => {
    logUI({ event: 'ui.notice', message: 'one' });
    logUI({ event: 'ui.error', message: 'two' });
    await vi.advanceTimersByTimeAsync(1999);
    expect(fetcher).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(1);
    expect(sent().entries).toEqual([
      { event: 'ui.notice', message: 'one', page: '#runs' },
      { event: 'ui.error', message: 'two', page: '#runs' }
    ]);

    fetcher.mockClear();
    for (let index = 0; index < 20; index += 1) logUI({ event: 'ui.notice', message: `notice ${index}` });
    await vi.runAllTimersAsync();
    expect(fetcher).toHaveBeenCalledTimes(1);
    expect(sent().entries).toHaveLength(20);
  });

  it('deduplicates identical entries for ten seconds', async () => {
    logUI({ event: 'ui.notice', message: 'same', detail: 'detail' });
    logUI({ event: 'ui.notice', message: 'same', detail: 'detail' });
    await vi.advanceTimersByTimeAsync(2000);
    expect(sent().entries).toHaveLength(1);
    fetcher.mockClear();
    await vi.advanceTimersByTimeAsync(8001);
    logUI({ event: 'ui.notice', message: 'same', detail: 'detail' });
    await vi.advanceTimersByTimeAsync(2000);
    expect(fetcher).toHaveBeenCalledTimes(1);
  });

  it('keeps at most 200 entries behind an in-flight batch', async () => {
    let release: ((response: Response) => void) | undefined;
    fetcher.mockImplementationOnce(() => new Promise<Response>((resolve) => { release = resolve; }));
    for (let index = 0; index < 270; index += 1) logUI({ event: 'ui.notice', message: `burst ${index}` });
    expect(fetcher).toHaveBeenCalledTimes(1);
    release?.(new Response(null, { status: 204 }));
    await vi.runAllTimersAsync();
    const entries = fetcher.mock.calls.flatMap((call) =>
      (JSON.parse(String(call[1]?.body)) as { entries: Record<string, unknown>[] }).entries
    );
    expect(entries).toHaveLength(220);
  });

  it('keeps every encoded batch within the server body limit', async () => {
    for (let index = 0; index < 20; index += 1) {
      logUI({ event: 'ui.notice', message: `wide ${index}`, detail: '🙂'.repeat(2000) });
    }
    await vi.runAllTimersAsync();
    expect(fetcher.mock.calls.length).toBeGreaterThan(1);
    for (const call of fetcher.mock.calls) {
      expect(new TextEncoder().encode(String(call[1]?.body)).byteLength).toBeLessThanOrEqual(64 * 1024);
    }
  });

  it('reports only the allowed API failure fields and strips the query', async () => {
    reportFailed?.({
      method: 'POST', path: '/api/runs?prompt=private-answer', status: 500, message: 'The run failed.',
      body: { prompt: 'private prompt', answer: 'private answer', token: 'private token' },
      form: 'private form value'
    });
    await vi.advanceTimersByTimeAsync(2000);
    expect(sent().entries).toEqual([{
      event: 'ui.request_failed', message: 'The run failed.', method: 'POST', path: '/api/runs', status: 500, page: '#runs'
    }]);
    expect(JSON.stringify(sent())).not.toMatch(/private|prompt|answer|token|form/i);
  });

  it('does not log a failure of its own request', async () => {
    fetcher.mockRejectedValueOnce(new Error('offline'));
    logUI({ event: 'ui.notice', message: 'one' });
    await vi.advanceTimersByTimeAsync(2000);
    reportFailed?.({ method: 'POST', path: '/api/logs/ui?again=1', status: 0, message: 'offline' });
    await vi.advanceTimersByTimeAsync(3000);
    expect(fetcher).toHaveBeenCalledTimes(1);
  });

  it('captures uncaught errors and safe unhandled rejections', async () => {
    window.dispatchEvent(new ErrorEvent('error', { message: 'uncaught failed' }));
    const rejection = new Event('unhandledrejection') as PromiseRejectionEvent;
    Object.defineProperty(rejection, 'reason', { value: { prompt: 'private prompt' } });
    window.dispatchEvent(rejection);
    await vi.advanceTimersByTimeAsync(2000);
    expect(sent().entries).toEqual([
      { event: 'ui.error', message: 'uncaught failed', page: '#runs' },
      { event: 'ui.error', message: 'An unhandled promise was rejected.', page: '#runs' }
    ]);
    expect(JSON.stringify(sent())).not.toContain('private prompt');
  });

  it('flushes queued entries on pagehide', async () => {
    logUI({ event: 'ui.notice', message: 'leaving' });
    window.dispatchEvent(new PageTransitionEvent('pagehide'));
    await Promise.resolve();
    expect(fetcher).toHaveBeenCalledTimes(1);
    expect(fetcher.mock.calls[0][1]).toMatchObject({ method: 'POST', keepalive: true });
  });
});
