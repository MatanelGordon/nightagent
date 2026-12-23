import { describe, expect, it, vi } from 'vitest';
import { APIError, apiURL, requestJSON, streamNDJSON, streamSSE } from './index';

const stream = (...parts: string[]) => new ReadableStream<Uint8Array>({
  start(controller) {
    const encoder = new TextEncoder();
    for (const part of parts) controller.enqueue(encoder.encode(part));
    controller.close();
  }
});

describe('API client', () => {
  it('keeps API requests relative to the current base path', () => {
    expect(apiURL('status', 'https://example.com/night/#logs')).toBe('https://example.com/night/api/status');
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
      expect(error).toMatchObject({ name: 'APIError', status: 412, message: 'schedule changed' });
    }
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
