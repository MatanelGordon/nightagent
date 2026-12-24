export class APIError extends Error {
  readonly status: number;
  readonly response: Response;
  readonly code: string;

  constructor(message: string, response: Response, code = '') {
    super(message);
    this.name = 'APIError';
    this.status = response.status;
    this.response = response;
    this.code = code;
  }
}

export type RequestFailure = { method: string; path: string; status: number; message: string };
export const READ_TIMEOUT = 15_000;
type RequestFailedListener = (failure: RequestFailure) => void;
const requestFailedListeners = new Set<RequestFailedListener>();

export function onRequestFailed(listener: RequestFailedListener): () => void {
  requestFailedListeners.add(listener);
  return () => { requestFailedListeners.delete(listener); };
}

function reportRequestFailed(failure: RequestFailure): void {
  for (const listener of requestFailedListeners) {
    try { listener(failure); }
    catch { /* A diagnostic listener must not change the request result. */ }
  }
}

type Fetcher = (input: RequestInfo | URL, init?: RequestInit) => Promise<Response>;

type BaseOptions = {
  baseURI?: string;
  fetcher?: Fetcher;
  headers?: HeadersInit;
  signal?: AbortSignal;
  timeout?: number;
};

export type ResponseOptions = BaseOptions & RequestInit & {
  ignoreFailure?: (response: Response) => boolean | Promise<boolean>;
};

export type JSONOptions = BaseOptions & {
  method?: string;
  body?: unknown;
  etag?: string;
};

export function apiURL(endpoint: string, baseURI: string = window.location.href): string {
  const base = new URL(baseURI);
  base.hash = '';
  base.search = '';
  const directory = base.pathname.endsWith('/') ? base : new URL('.', base);
  const path = endpoint.replace(/^\//, '').replace(/^api\//, '');
  return new URL(`api/${path}`, directory).toString();
}

async function errorFor(response: Response): Promise<APIError> {
  let message = `${response.status} ${response.statusText}`.trim();
  let code = '';
  try {
    const body = await response.clone().json() as { error?: string; message?: string; code?: string };
    message = body.error || body.message || message;
    code = body.code || '';
  } catch {
    const text = await response.clone().text().catch(() => '');
    if (text.trim()) message = text.trim();
  }
  return new APIError(message, response, code);
}

const isUILogPath = (path: string) => /(?:^|\/)logs\/ui\/?$/.test(path);

const timeoutMessage = 'NightAgent did not answer in time. Check the connection and try again.';

type SignalScope = {
  signal?: AbortSignal;
  timedOut: () => boolean;
  timeoutError: Error;
  finish: () => void;
};

function limitedSignal(signal?: AbortSignal, timeout?: number): SignalScope {
  const timeoutError = new Error(timeoutMessage);
  timeoutError.name = 'TimeoutError';
  if (timeout === undefined) return { signal, timedOut: () => false, timeoutError, finish: () => {} };

  const controller = new AbortController();
  let expired = false;
  const callerAbort = () => controller.abort(signal?.reason);
  if (signal?.aborted) callerAbort();
  else signal?.addEventListener('abort', callerAbort, { once: true });
  const timer = setTimeout(() => {
    expired = true;
    controller.abort(timeoutError);
  }, timeout);
  return {
    signal: controller.signal,
    timedOut: () => expired,
    timeoutError,
    finish: () => {
      clearTimeout(timer);
      signal?.removeEventListener('abort', callerAbort);
    }
  };
}

function watchBody(response: Response, failed: (error: unknown) => unknown, finished: () => void): Response {
  if (!response.body) {
    finished();
    return response;
  }
  const reader = response.body.getReader();
  const body = new ReadableStream<Uint8Array>({
    async pull(controller) {
      try {
        const { done, value } = await reader.read();
        if (done) {
          finished();
          controller.close();
        }
        else controller.enqueue(value);
      } catch (error) {
        finished();
        controller.error(failed(error));
      }
    },
    cancel(reason) {
      finished();
      return reader.cancel(reason);
    }
  });
  return new Response(body, { status: response.status, statusText: response.statusText, headers: response.headers });
}

export async function requestResponse(endpoint: string, options: ResponseOptions = {}): Promise<Response> {
  const { baseURI, fetcher = fetch, ignoreFailure, signal, timeout, ...providedInit } = options;
  const url = apiURL(endpoint, baseURI);
  const method = (providedInit.method || 'GET').toUpperCase();
  const path = new URL(url).pathname;
  const scope = limitedSignal(signal, timeout);
  const init = { ...providedInit, signal: scope.signal };
  let failureReported = false;
  const reportFailure = (message: string) => {
    if (failureReported || isUILogPath(path)) return;
    failureReported = true;
    reportRequestFailed({ method, path, status: 0, message });
  };
  let response: Response;
  try {
    response = await fetcher(url, init);
  } catch (error) {
    scope.finish();
    if (scope.timedOut()) {
      reportFailure(timeoutMessage);
      throw scope.timeoutError;
    }
    const aborted = signal?.aborted || (
      typeof error === 'object' && error !== null && 'name' in error && error.name === 'AbortError'
    );
    if (!aborted) reportFailure('The request did not reach NightAgent. Check the connection and try again.');
    throw error;
  }
  if (!response.ok && !isUILogPath(path) && !await ignoreFailure?.(response.clone())) {
    const error = await errorFor(response);
    if (!init.signal?.aborted) reportRequestFailed({ method, path, status: response.status, message: error.message });
  }
  return watchBody(response, (error) => {
    if (scope.timedOut()) {
      reportFailure(timeoutMessage);
      return scope.timeoutError;
    }
    const aborted = signal?.aborted || (
      typeof error === 'object' && error !== null && 'name' in error && error.name === 'AbortError'
    );
    if (!aborted) reportFailure('The response stopped before it finished. Check the connection and try again.');
    return error;
  }, scope.finish);
}

async function request(endpoint: string, options: ResponseOptions): Promise<Response> {
  const response = await requestResponse(endpoint, options);
  if (!response.ok) throw await errorFor(response);
  return response;
}

export async function requestJSON<T>(endpoint: string, options: JSONOptions = {}): Promise<T> {
  const { body, etag, headers: provided, method = 'GET', ...rest } = options;
  const headers = new Headers(provided);
  let encoded: BodyInit | undefined;
  if (method.toUpperCase() !== 'GET') headers.set('Content-Type', 'application/json');
  if (body !== undefined) {
    encoded = JSON.stringify(body);
  }
  if (etag) headers.set('If-Match', etag);
  const response = await request(endpoint, { ...rest, method, headers, body: encoded });
  if (response.status === 204) return undefined as T;
  return response.json() as Promise<T>;
}

async function* textLines(body: ReadableStream<Uint8Array> | null): AsyncGenerator<string> {
  if (!body) throw new Error('response has no body');
  const reader = body.getReader();
  const decoder = new TextDecoder();
  let pending = '';
  while (true) {
    const { done, value } = await reader.read();
    pending += decoder.decode(value, { stream: !done });
    const lines = pending.split(/\r?\n/);
    pending = lines.pop() ?? '';
    for (const line of lines) yield line;
    if (done) break;
  }
  if (pending) yield pending;
}

export async function* streamNDJSON<T>(endpoint: string, options: BaseOptions = {}): AsyncGenerator<T> {
  const response = await request(endpoint, options);
  for await (const line of textLines(response.body)) {
    if (line.trim()) yield JSON.parse(line) as T;
  }
}

export type SSEEvent = { id: string; event: string; data: string };
export type SSEOptions = BaseOptions & { lastEventID?: string };

export async function* streamSSE(endpoint: string, options: SSEOptions = {}): AsyncGenerator<SSEEvent> {
  const { lastEventID, headers: provided, ...rest } = options;
  const headers = new Headers(provided);
  headers.set('Accept', 'text/event-stream');
  if (lastEventID) headers.set('Last-Event-ID', lastEventID);
  const response = await request(endpoint, { ...rest, headers });
  let id = '';
  let event = 'message';
  let data: string[] = [];
  for await (const line of textLines(response.body)) {
    if (line === '') {
      if (data.length) yield { id, event, data: data.join('\n') };
      event = 'message';
      data = [];
      continue;
    }
    if (line.startsWith(':')) continue;
    const colon = line.indexOf(':');
    const field = colon < 0 ? line : line.slice(0, colon);
    const value = colon < 0 ? '' : line.slice(colon + 1).replace(/^ /, '');
    if (field === 'id') id = value;
    else if (field === 'event') event = value;
    else if (field === 'data') data.push(value);
  }
  if (data.length) yield { id, event, data: data.join('\n') };
}
