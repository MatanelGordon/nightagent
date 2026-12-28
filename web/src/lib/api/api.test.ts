import { afterEach, describe, expect, it, vi } from 'vitest';
import { APIError, apiURL, onRequestFailed, requestJSON, requestResponse, streamNDJSON, streamSSE } from './index';

const stream = (...parts: string[]) => new ReadableStream<Uint8Array>({
  start(controller) {
    const encoder = new TextEncoder();
    for (const part of parts) controller.enqueue(encoder.encode(part));
    controller.close();
  }
});

afterEach(() => vi.useRealTimers());

describe('API client', () => {
  it('keeps API requests relative to the current base path', () => {
    expect(apiURL('status', 'https://example.com/night/#activity')).toBe('https://example.com/night/api/status');
    expect(apiURL('/api/runs', 'https://example.com/#tonight')).toBe('https://example.com/api/runs');
  });

  it('sends JSON and If-Match on a non-GET request', async () => {
    const fetcher = vi.fn(async (_input: RequestInfo | URL, _init?: RequestInit) => new Response(JSON.stringify({ ok: true }), {
      status: 200, headers: { 'Content-Type': 'application/json' }
    }));
    await expect(requestJSON<{ ok: boolean }>('schedules/build-check', {
      method: 'PUT', body: { enabled: true }, etag: '"one"', fetcher, baseURI: 'https://example.com/night/'
    })).resolves.toEqual({ ok: true });
    const [, options] = fetcher.mock.calls[0];
    expect(options).toMatchObject({ method: 'PUT', body: '{"enabled":true}' });
    expect(new Headers(options?.headers).get('Content-Type')).toBe('application/json');
    expect(new Headers(options?.headers).get('If-Match')).toBe('"one"');
  });

  it('sends JSON content type on a bodyless DELETE request', async () => {
    const fetcher = vi.fn(async (_input: RequestInfo | URL, _init?: RequestInit) => new Response(null, { status: 204 }));
    await requestJSON('queue/waiting-prompt', {
      method: 'DELETE', fetcher, baseURI: 'https://example.com/night/'
    });
    const [, options] = fetcher.mock.calls[0];
    expect(new Headers(options?.headers).get('Content-Type')).toBe('application/json');
    expect(options?.body).toBeUndefined();
  });

  it('turns an error response into a useful APIError', async () => {
    const fetcher = vi.fn(async (_input: RequestInfo | URL, _init?: RequestInit) => new Response('{"error":"schedule changed"}', {
      status: 412, headers: { 'Content-Type': 'application/json' }
    }));
    try {
      await requestJSON('schedules/build-check', { fetcher });
      throw new Error('request unexpectedly succeeded');
    } catch (error) {
      expect(error).toBeInstanceOf(APIError);
      expect(error).toMatchObject({ name: 'APIError', status: 412, code: '', message: 'schedule changed' });
    }
  });

  it('keeps form values out of failure records while preserving the page error', async () => {
    const listener = vi.fn();
    const unsubscribe = onRequestFailed(listener);
    const fetcher = vi.fn(async () => Response.json({
      error: 'The expression "private value" is invalid.',
      code: 'invalid_settings',
      fields: { 'chains.pattern': 'The expression "private value" is invalid.' }
    }, { status: 422 }));

    await expect(requestJSON('settings', {
      method: 'PUT', body: { chains: { pattern: 'private value' } }, fetcher,
      baseURI: 'https://example.com/night/'
    })).rejects.toMatchObject({ message: 'The expression "private value" is invalid.', code: 'invalid_settings' });
    expect(listener).toHaveBeenCalledWith({
      method: 'PUT', path: '/night/api/settings', status: 422,
      message: 'The request was refused: invalid_settings (chains.pattern).'
    });
    expect(JSON.stringify(listener.mock.calls)).not.toContain('private value');
    unsubscribe();
  });

  it.each([
    ['no body', undefined],
    ['an empty object', {}],
    ['only dry_run', { dry_run: true }]
  ])('keeps the server reason for a failed request with %s', async (_name, body) => {
    const listener = vi.fn();
    const unsubscribe = onRequestFailed(listener);
    const fetcher = vi.fn(async () => Response.json({ error: 'Nothing changed.', code: 'unchanged' }, { status: 409 }));

    await expect(requestJSON('settings', { method: 'POST', body, fetcher })).rejects.toThrow('Nothing changed.');
    expect(listener).toHaveBeenCalledWith(expect.objectContaining({ message: 'Nothing changed.' }));
    unsubscribe();
  });

  it('reports a successful answer that is not JSON once and throws a useful error', async () => {
    const listener = vi.fn();
    const unsubscribe = onRequestFailed(listener);
    const fetcher = vi.fn(async () => new Response('<html>private upstream text</html>', { status: 200 }));

    await expect(requestJSON('status?detail=private', {
      fetcher, baseURI: 'https://example.com/night/'
    })).rejects.toThrow('NightAgent returned an answer the page could not read. Try again.');
    expect(listener).toHaveBeenCalledOnce();
    expect(listener).toHaveBeenCalledWith({
      method: 'GET', path: '/night/api/status', status: 200,
      message: 'NightAgent returned an answer the page could not read. Try again.'
    });
    expect(JSON.stringify(listener.mock.calls)).not.toMatch(/private|upstream|html/i);
    unsubscribe();
  });

  it('reports each response and connection failure once without query text', async () => {
    const listener = vi.fn();
    const unsubscribe = onRequestFailed(listener);
    const refused = vi.fn(async () => new Response('{"error":"service unavailable","code":"start_busy"}', {
      status: 503, headers: { 'Content-Type': 'application/json' }
    }));
    await expect(requestJSON('status?limit=20', {
      method: 'POST', fetcher: refused, baseURI: 'https://example.com/night/'
    })).rejects.toMatchObject({ code: 'start_busy' });
    expect(listener).toHaveBeenLastCalledWith({
      method: 'POST', path: '/night/api/status', status: 503, message: 'service unavailable'
    });

    const disconnected = vi.fn(async () => { throw new TypeError('private network detail'); });
    await expect(requestJSON('runs?limit=50', {
      fetcher: disconnected, baseURI: 'https://example.com/night/'
    })).rejects.toThrow('private network detail');
    expect(listener).toHaveBeenLastCalledWith({
      method: 'GET', path: '/night/api/runs', status: 0,
      message: 'The request did not reach NightAgent. Check the connection and try again.'
    });
    expect(listener).toHaveBeenCalledTimes(2);
    unsubscribe();
  });

  it('reports its time limit once as a connection failure', async () => {
    vi.useFakeTimers();
    const listener = vi.fn();
    const unsubscribe = onRequestFailed(listener);
    const fetcher = vi.fn((_input: RequestInfo | URL, init?: RequestInit) => new Promise<Response>((_resolve, reject) => {
      init?.signal?.addEventListener('abort', () => reject(init.signal?.reason), { once: true });
    }));
    const reading = requestJSON('status', {
      fetcher, timeout: 15_000, baseURI: 'https://example.com/night/'
    });
    const timedOut = expect(reading).rejects.toThrow('NightAgent did not answer in time. Check the connection and try again.');

    await vi.advanceTimersByTimeAsync(14_999);
    expect(listener).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(1);

    await timedOut;
    expect(listener).toHaveBeenCalledOnce();
    expect(listener).toHaveBeenCalledWith({
      method: 'GET', path: '/night/api/status', status: 0,
      message: 'NightAgent did not answer in time. Check the connection and try again.'
    });
    unsubscribe();
  });

  it('combines its time limit with a caller signal and keeps caller aborts quiet', async () => {
    vi.useFakeTimers();
    const listener = vi.fn();
    const unsubscribe = onRequestFailed(listener);
    const controller = new AbortController();
    const fetcher = vi.fn((_input: RequestInfo | URL, init?: RequestInit) => new Promise<Response>((_resolve, reject) => {
      init?.signal?.addEventListener('abort', () => reject(init.signal?.reason), { once: true });
    }));
    const reading = requestJSON('status', { fetcher, signal: controller.signal, timeout: 15_000 });

    controller.abort(new DOMException('Aborted', 'AbortError'));

    await expect(reading).rejects.toMatchObject({ name: 'AbortError' });
    expect(listener).not.toHaveBeenCalled();
    expect(fetcher.mock.calls[0][1]?.signal).not.toBe(controller.signal);
    unsubscribe();
  });

  it('returns failed responses to response-aware callers and keeps the UI log endpoint quiet', async () => {
    const listener = vi.fn();
    const unsubscribe = onRequestFailed(listener);
    const failed = vi.fn(async () => new Response('{"error":"The range is unavailable."}', {
      status: 503, headers: { 'Content-Type': 'application/json', ETag: '"range"' }
    }));
    const response = await requestResponse('logs/range?from=private', {
      fetcher: failed, baseURI: 'https://example.com/night/'
    });
    expect(response.status).toBe(503);
    expect(response.headers.get('ETag')).toBe('"range"');
    expect(listener).toHaveBeenCalledOnce();
    expect(listener).toHaveBeenCalledWith({
      method: 'GET', path: '/night/api/logs/range', status: 503, message: 'The range is unavailable.'
    });

    listener.mockClear();
    await expect(requestResponse('logs/ui?again=1', {
      method: 'POST', fetcher: vi.fn(async () => { throw new TypeError('offline'); }), baseURI: 'https://example.com/night/'
    })).rejects.toThrow('offline');
    expect(listener).not.toHaveBeenCalled();
    unsubscribe();
  });

  it('reports a failed response only once when its body breaks while being read', async () => {
    const listener = vi.fn();
    const unsubscribe = onRequestFailed(listener);
    const broken = new ReadableStream<Uint8Array>({
      start(controller) {
        controller.enqueue(new TextEncoder().encode('{"error":"unavailable"'));
        controller.error(new TypeError('connection closed'));
      }
    });
    const response = await requestResponse('runs', {
      fetcher: vi.fn(async () => new Response(broken, { status: 500 })),
      baseURI: 'https://example.com/night/'
    });

    await expect(response.text()).rejects.toThrow('connection closed');
    expect(listener).toHaveBeenCalledOnce();
    expect(listener).toHaveBeenCalledWith({
      method: 'GET', path: '/night/api/runs', status: 500, message: '500'
    });
    unsubscribe();
  });

  it('parses NDJSON across network chunk boundaries', async () => {
    const fetcher = vi.fn(async (_input: RequestInfo | URL, _init?: RequestInit) => new Response(stream('{"id":1}\n{"id"', ':2}\n')));
    const rows: Array<{ id: number }> = [];
    for await (const row of streamNDJSON<{ id: number }>('logs', { fetcher })) rows.push(row);
    expect(rows).toEqual([{ id: 1 }, { id: 2 }]);
  });

  it('parses SSE fields and resumes with Last-Event-ID', async () => {
    const fetcher = vi.fn(async (_input: RequestInfo | URL, _init?: RequestInit) => new Response(stream(
      'id: 7\nevent: line\ndata: first\n', 'data: second\n\n'
    ), { headers: { 'Content-Type': 'text/event-stream' } }));
    const events = [];
    for await (const event of streamSSE('log/run/step/stream', { fetcher, lastEventID: '6' })) events.push(event);
    expect(events).toEqual([{ id: '7', event: 'line', data: 'first\nsecond' }]);
    expect(new Headers(fetcher.mock.calls[0][1]?.headers).get('Last-Event-ID')).toBe('6');
  });
});
