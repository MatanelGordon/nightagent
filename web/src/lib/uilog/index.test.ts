import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { onRequestFailed, requestJSON } from '../api';
import { installUILog, logUI } from './index';

describe('UI log', () => {
  let fetcher: ReturnType<typeof vi.fn>;
  let uninstall: (() => void) | undefined;

  beforeEach(() => {
    vi.useFakeTimers();
    fetcher = vi.fn().mockResolvedValue(new Response(null, { status: 204 }));
    vi.stubGlobal('fetch', fetcher);
    window.location.hash = '#runs';
    uninstall = installUILog(onRequestFailed);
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

  it('reports a failed API request once with only the allowed fields', async () => {
    const requestFetcher = vi.fn().mockResolvedValue(new Response(
      JSON.stringify({
        error: 'The private prompt could not run.', code: 'invalid_prompt',
        fields: { prompt: 'The private prompt could not run.' }
      }),
      { status: 500, headers: { 'Content-Type': 'application/json' } }
    ));

    await expect(requestJSON('runs?prompt=private-answer', {
      method: 'POST', body: { prompt: 'private prompt', answer: 'private answer', token: 'private token' },
      fetcher: requestFetcher
    })).rejects.toThrow('The private prompt could not run.');
    await vi.advanceTimersByTimeAsync(2000);
    expect(fetcher).toHaveBeenCalledTimes(1);
    expect(sent().entries).toEqual([{
      event: 'ui.request_failed', message: 'The request was refused: invalid_prompt (prompt).', method: 'POST', path: '/api/runs', status: 500, page: '#runs'
    }]);
    expect(JSON.stringify(sent())).not.toMatch(/private|answer|token|form/i);
  });

  it('records a successful non-JSON answer once without its contents', async () => {
    const requestFetcher = vi.fn().mockResolvedValue(new Response('private proxy page', { status: 200 }));

    await expect(requestJSON('status?token=private', { fetcher: requestFetcher }))
      .rejects.toThrow('NightAgent returned an answer the page could not read. Try again.');
    await vi.advanceTimersByTimeAsync(2000);
    expect(sent().entries).toEqual([{
      event: 'ui.request_failed', message: 'NightAgent returned an answer the page could not read. Try again.',
      method: 'GET', path: '/api/status', status: 200, page: '#runs'
    }]);
    expect(JSON.stringify(sent())).not.toMatch(/private|proxy|token/);
  });

  it('does not log a failed request to the UI log endpoint', async () => {
    const requestFetcher = vi.fn().mockRejectedValue(new Error('offline'));

    await expect(requestJSON('logs/ui?again=1', {
      method: 'POST', body: { entries: [] }, fetcher: requestFetcher
    })).rejects.toThrow('offline');
    await vi.advanceTimersByTimeAsync(3000);
    expect(fetcher).not.toHaveBeenCalled();
  });

  it('captures uncaught errors and safe unhandled rejections without page values', async () => {
    const field = document.createElement('textarea');
    field.value = 'private form value';
    document.body.append(field);
    const uncaught = new Error('private form value');
    uncaught.stack = 'Error: private form value\n    at submit (https://example.com/src/forms.ts?session=private:42:7)';
    window.dispatchEvent(new ErrorEvent('error', { error: uncaught, message: uncaught.message }));
    const rejection = new Event('unhandledrejection') as PromiseRejectionEvent;
    const rejected = new Error('private prompt text');
    rejected.stack = 'Error: private prompt text\n    at ask (https://example.com/src/ask.ts?answer=private:18:2)';
    Object.defineProperty(rejection, 'reason', { value: rejected });
    window.dispatchEvent(rejection);
    await vi.advanceTimersByTimeAsync(2000);
    expect(sent().entries).toEqual([
      { event: 'ui.error', message: 'Error at forms.ts:42:7', page: '#runs' },
      { event: 'ui.error', message: 'Error at ask.ts:18:2', page: '#runs' }
    ]);
    expect(JSON.stringify(sent())).not.toMatch(/private|session|answer|prompt|form value/i);
    field.remove();
  });

  it.each([TypeError, ReferenceError, RangeError])('drops a %s diagnostic that contains a page value', async (Kind) => {
    const field = document.createElement('input');
    field.value = 'private field value';
    document.body.append(field);
    const error = new Kind(`Browser failed near ${field.value}`);
    error.stack = `${error.name}: ${error.message}\n    at update (https://example.com/src/page.ts?token=private:27:4)`;
    window.dispatchEvent(new ErrorEvent('error', { error, message: error.message }));
    await vi.advanceTimersByTimeAsync(2000);
    expect(sent().entries[0]).toEqual({ event: 'ui.error', message: `${error.name} at page.ts:27:4`, page: '#runs' });
    expect(JSON.stringify(sent())).not.toContain(field.value);
    field.remove();
  });

  it('uses the event file, line, and column when the error has no usable stack', async () => {
    const error = new Error('private form value');
    error.stack = '';
    window.dispatchEvent(new ErrorEvent('error', {
      error, message: error.message, filename: `${window.location.origin}/assets/page.js?token=private`, lineno: 12, colno: 34
    }));
    await vi.advanceTimersByTimeAsync(2000);
    expect(sent().entries[0]).toEqual({ event: 'ui.error', message: 'Error at page.js:12:34', page: '#runs' });
    expect(JSON.stringify(sent())).not.toMatch(/private|token/);
  });

  it.each([
    [new TypeError("Cannot read properties of undefined (reading 'first line\nprivate field value')"), 'Cannot read properties of undefined.'],
    [new TypeError('Cannot read properties of null for private field value'), 'Cannot read properties of null.'],
    [new TypeError('private field value is not a function'), 'A value is not a function.'],
    [new ReferenceError('private field value is not defined'), 'A name is not defined.']
  ])('keeps only the fixed part of an allowlisted browser diagnostic', async (error, diagnostic) => {
    const field = document.createElement('input');
    field.value = 'private field value';
    document.body.append(field);
    error.stack = `${error.name}: ${error.message}\n    at update (https://example.com/src/page.ts:27:4)`;
    window.dispatchEvent(new ErrorEvent('error', { error, message: error.message }));
    await vi.advanceTimersByTimeAsync(2000);
    expect(sent().entries[0]).toEqual({ event: 'ui.error', message: `${error.name} at page.ts:27:4: ${diagnostic}`, page: '#runs' });
    expect(JSON.stringify(sent())).not.toContain(field.value);
    field.remove();
  });

  it('flushes queued entries on pagehide', async () => {
    logUI({ event: 'ui.notice', message: 'leaving' });
    window.dispatchEvent(new PageTransitionEvent('pagehide'));
    await Promise.resolve();
    expect(fetcher).toHaveBeenCalledTimes(1);
    expect(fetcher.mock.calls[0][1]).toMatchObject({ method: 'POST', keepalive: true });
  });

  it('flushes every queued entry on pagehide without repeating the in-flight batch', async () => {
    let release!: (response: Response) => void;
    fetcher.mockImplementationOnce(() => new Promise<Response>((resolve) => { release = resolve; }));
    for (let index = 0; index < 75; index += 1) logUI({ event: 'ui.notice', message: `leaving ${index}` });
    expect(fetcher).toHaveBeenCalledTimes(1);

    window.dispatchEvent(new PageTransitionEvent('pagehide'));

    expect(fetcher).toHaveBeenCalledTimes(4);
    const batches = fetcher.mock.calls.map((call) => ({
      entries: (JSON.parse(String(call[1]?.body)) as { entries: Record<string, unknown>[] }).entries,
      keepalive: call[1]?.keepalive
    }));
    expect(batches.map(({ entries }) => entries.length)).toEqual([20, 20, 20, 15]);
    expect(batches.slice(1).every(({ keepalive }) => keepalive === true)).toBe(true);
    expect(batches.flatMap(({ entries }) => entries).map((entry) => entry.message)).toEqual(
      Array.from({ length: 75 }, (_, index) => `leaving ${index}`)
    );
    release(new Response(null, { status: 204 }));
    await Promise.resolve();
  });

  it('keeps pagehide requests under the shared keepalive budget and sends the oldest entries first', () => {
    fetcher.mockImplementationOnce(() => new Promise<Response>(() => undefined));
    for (let index = 0; index < 240; index += 1) {
      logUI({ event: 'ui.error', message: `wide ${index}`, detail: 'x'.repeat(1000) });
    }
    expect(fetcher).toHaveBeenCalledTimes(1);

    window.dispatchEvent(new PageTransitionEvent('pagehide'));

    const keepalive = fetcher.mock.calls.slice(1);
    const bodies = keepalive.map((call) => String(call[1]?.body));
    const messages = bodies.flatMap((body) =>
      (JSON.parse(body) as { entries: Record<string, unknown>[] }).entries.map((entry) => entry.message)
    );
    expect(keepalive.length).toBeLessThan(30);
    expect(keepalive.length).toBeGreaterThan(1);
    expect(keepalive.every((call) => call[1]?.keepalive === true)).toBe(true);
    expect(keepalive.every((call) =>
      (JSON.parse(String(call[1]?.body)) as { entries: Record<string, unknown>[] }).entries.length <= 20
    )).toBe(true);
    expect(bodies.reduce((bytes, body) => bytes + new TextEncoder().encode(body).byteLength, 0)).toBeLessThan(64 * 1024);
    expect(messages).toEqual(Array.from({ length: messages.length }, (_, index) => `wide ${index + 20}`));
    expect(messages.length).toBeGreaterThan(20);
    expect(messages.length).toBeLessThan(200);
  });
});
