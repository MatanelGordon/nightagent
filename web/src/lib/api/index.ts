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

function watchBody(response: Response, failed: () => void): Response {
  if (!response.body) return response;
  const reader = response.body.getReader();
  const body = new ReadableStream<Uint8Array>({
    async pull(controller) {
      try {
        const { done, value } = await reader.read();
        if (done) controller.close();
        else controller.enqueue(value);
      } catch (error) {
        failed();
        controller.error(error);
      }
    },
    cancel(reason) { return reader.cancel(reason); }
  });
  return new Response(body, { status: response.status, statusText: response.statusText, headers: response.headers });
}

export async function requestResponse(endpoint: string, options: ResponseOptions = {}): Promise<Response> {
  const { baseURI, fetcher = fetch, ignoreFailure, ...init } = options;
  const url = apiURL(endpoint, baseURI);
  const method = (init.method || 'GET').toUpperCase();
  const path = new URL(url).pathname;
  let response: Response;
  try {
    response = await fetcher(url, init);
  } catch (error) {
    const aborted = init.signal?.aborted || (
      typeof error === 'object' && error !== null && 'name' in error && error.name === 'AbortError'
    );
    if (!aborted && !isUILogPath(path)) {
      reportRequestFailed({
        method, path, status: 0,
        message: 'The request did not reach NightAgent. Check the connection and try again.'
      });
    }
    throw error;
  }
  if (!response.ok && !isUILogPath(path) && !await ignoreFailure?.(response.clone())) {
    const error = await errorFor(response);
    if (!init.signal?.aborted) reportRequestFailed({ method, path, status: response.status, message: error.message });
  }
  if (!response.ok || isUILogPath(path)) return response;
  return watchBody(response, () => {
    if (!init.signal?.aborted) reportRequestFailed({
      method, path, status: 0, message: 'The response stopped before it finished. Check the connection and try again.'
    });
  });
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
