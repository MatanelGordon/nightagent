import { apiURL } from '../api';

export type UILogEntry = {
  event: 'ui.error' | 'ui.request_failed' | 'ui.notice';
  message: string;
  detail?: string;
  method?: string;
  path?: string;
  status?: number;
};

export type RequestFailure = { method: string; path: string; status: number; message: string };
export type OnRequestFailed = (listener: (failure: RequestFailure) => void) => () => void;

type SentEntry = UILogEntry & { page: string };

const MAX_WAITING = 200;
const MAX_BATCH = 20;
const MAX_BODY = 64 * 1024;
const MAX_KEEPALIVE = 64 * 1024;
const FLUSH_AFTER = 2000;
const DEDUPE_FOR = 10_000;

let waiting: SentEntry[] = [];
let recent = new Map<string, number>();
let timer: ReturnType<typeof setTimeout> | undefined;
let installed = false;
let active = 0;

function cut(value: string | undefined, length: number): string | undefined {
  if (value === undefined) return undefined;
  return [...value].slice(0, length).join('');
}

function page(): string {
  return cut(window.location.hash.split('?')[0], 200) ?? '';
}

function pathOnly(path: string): string {
  return path.split(/[?#]/, 1)[0];
}

function ownRequest(path: string): boolean {
  return /(?:^|\/)logs\/ui$/.test(pathOnly(path).replace(/\/$/, ''));
}

function normalized(entry: UILogEntry): SentEntry {
  const clean: SentEntry = {
    event: entry.event,
    message: cut(entry.message, 500) ?? '',
    page: page()
  };
  if (entry.detail !== undefined) clean.detail = cut(entry.detail, 2000);
  if (entry.method !== undefined) clean.method = cut(entry.method, 10);
  if (entry.path !== undefined) clean.path = cut(pathOnly(entry.path), 300);
  if (entry.status !== undefined) clean.status = entry.status;
  return clean;
}

function schedule(): void {
  if (timer !== undefined || waiting.length === 0) return;
  timer = setTimeout(() => {
    timer = undefined;
    void flush();
  }, FLUSH_AFTER);
}

function takeBatch(maxBytes = MAX_BODY): { entries: SentEntry[]; body: string; bytes: number } | undefined {
  let count = Math.min(MAX_BATCH, waiting.length);
  while (count > 0) {
    const body = JSON.stringify({ entries: waiting.slice(0, count) });
    const bytes = new TextEncoder().encode(body).byteLength;
    if (bytes <= maxBytes) return { entries: waiting.splice(0, count), body, bytes };
    count--;
  }
  return undefined;
}

async function flush(keepalive = false): Promise<void> {
  if (timer !== undefined) {
    clearTimeout(timer);
    timer = undefined;
  }
  if (waiting.length === 0) return;
  if (active > 0 && !keepalive) {
    schedule();
    return;
  }
  const batch = takeBatch();
  if (!batch) {
    waiting = [];
    return;
  }
  active++;
  try {
    await fetch(apiURL('logs/ui'), {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: batch.body,
      keepalive
    });
  } catch {
    // UI logging must never cause another visible or logged failure.
  } finally {
    active--;
  }
  if (waiting.length > 0) schedule();
}

function flushPagehide(): void {
  if (timer !== undefined) {
    clearTimeout(timer);
    timer = undefined;
  }
  let bytes = 0;
  while (waiting.length > 0) {
    const batch = takeBatch(MAX_KEEPALIVE - bytes - 1);
    if (!batch) break;
    bytes += batch.bytes;
    active++;
    void fetch(apiURL('logs/ui'), {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: batch.body,
      keepalive: true
    }).catch(() => {
      // UI logging must never cause another visible or logged failure.
    }).finally(() => { active--; });
  }
  waiting = [];
}

export function logUI(entry: UILogEntry): void {
  const clean = normalized(entry);
  const key = JSON.stringify(clean);
  const now = Date.now();
  for (const [seen, at] of recent) {
    if (now-at > DEDUPE_FOR) recent.delete(seen);
  }
  const seen = recent.get(key);
  if (seen !== undefined && now-seen <= DEDUPE_FOR) return;
  recent.set(key, now);
  if (waiting.length >= MAX_WAITING) return;
  waiting.push(clean);
  if (waiting.length >= MAX_BATCH) void flush();
  else schedule();
}

const errorNames = new Set(['Error', 'TypeError', 'ReferenceError', 'RangeError', 'SyntaxError']);

function errorPlace(error: Error, event?: ErrorEvent): string {
  const locations = event?.filename && event.lineno ? [`${event.filename}:${event.lineno}:${event.colno || 0}`] : [];
  locations.push(...String(error.stack || '').split('\n').slice(1));
  for (const line of locations) {
    const match = line.match(/((?:https?:\/\/|file:\/\/|\/)[^\s)]+):(\d+):(\d+)\)?$/);
    if (!match) continue;
    let path = match[1];
    let sameOrigin = false;
    try {
      const location = new URL(path, window.location.href);
      sameOrigin = location.origin === window.location.origin;
      path = location.pathname;
    } catch { path = path.split(/[?#]/, 1)[0]; }
    if (/\/(?:node_modules|vendor)\//.test(path) || !sameOrigin && !path.includes('/src/')) continue;
    const file = path.split('/').filter(Boolean).at(-1);
    if (file) return `${file}:${match[2]}:${match[3]}`;
  }
  return '';
}

function browserDiagnostic(error: Error): string {
  const message = String(error.message || '');
  if (!message) return '';
  if (error.name === 'TypeError') {
    const propertyFailure = message.match(/^Cannot (?:read|set) propert(?:y|ies) of (?:undefined|null)/);
    if (propertyFailure) return propertyFailure[0] + '.';
    if (/ is not a function$/.test(message)) return 'A value is not a function.';
  }
  if (error.name === 'ReferenceError' && / is not defined$/.test(message)) return 'A name is not defined.';
  if (error.name === 'RangeError' && /^(?:Maximum call stack size exceeded|Invalid array length|Invalid typed array length)$/.test(message)) return message + '.';
  return '';
}

function safeErrorMessage(value: unknown, event?: ErrorEvent): string {
  if (!(value instanceof Error)) return event ? 'Error in the page' : 'Unhandled rejection in the page';
  const name = errorNames.has(value.name) ? value.name : 'Error';
  const place = errorPlace(value, event);
  const diagnostic = ['TypeError', 'ReferenceError', 'RangeError'].includes(name) ? browserDiagnostic(value) : '';
  return `${name}${place ? ` at ${place}` : ' in the page'}${diagnostic ? `: ${diagnostic}` : ''}`;
}

export function installUILog(onFailed?: OnRequestFailed): () => void {
  if (installed) return () => {};
  installed = true;
  const onError = (event: ErrorEvent) => logUI({ event: 'ui.error', message: safeErrorMessage(event.error, event) });
  const onRejection = (event: PromiseRejectionEvent) => logUI({ event: 'ui.error', message: safeErrorMessage(event.reason) });
  const onPageHide = flushPagehide;
  window.addEventListener('error', onError);
  window.addEventListener('unhandledrejection', onRejection);
  window.addEventListener('pagehide', onPageHide);
  const stopFailed = onFailed?.((failure) => {
    if (ownRequest(failure.path)) return;
    logUI({
      event: 'ui.request_failed',
      message: failure.message,
      method: failure.method,
      path: failure.path,
      status: failure.status
    });
  });
  return () => {
    window.removeEventListener('error', onError);
    window.removeEventListener('unhandledrejection', onRejection);
    window.removeEventListener('pagehide', onPageHide);
    stopFailed?.();
    if (timer !== undefined) clearTimeout(timer);
    timer = undefined;
    waiting = [];
    recent = new Map();
    installed = false;
  };
}
