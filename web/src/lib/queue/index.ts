import { APIError, requestJSON } from '../api';
import type {
  QueueAddInput, QueueAddResult, QueueEntry, QueueEntryDetail, QueueImportResult,
  QueueState, WaitingList
} from './types';

export type Fetcher = (input: RequestInfo | URL, init?: RequestInit) => Promise<Response>;

export class QueueClientError extends Error {
  readonly status: number;
  readonly code: string;
  readonly retryable: boolean;
  readonly fields: Record<string, string>;

  constructor(message: string, status: number, code = '', retryable = false, fields: Record<string, string> = {}) {
    super(message);
    this.name = 'QueueClientError';
    this.status = status;
    this.code = code;
    this.retryable = retryable;
    this.fields = fields;
  }
}

async function queueError(error: unknown): Promise<never> {
  if (!(error instanceof APIError)) throw error;
  const body = await error.response.clone().json().catch(() => ({})) as {
    error?: string; code?: string; retryable?: boolean; fields?: Record<string, string>;
  };
  throw new QueueClientError(body.error || error.message, error.status, body.code, !!body.retryable, body.fields);
}

async function call<T>(endpoint: string, options: Parameters<typeof requestJSON<T>>[1] = {}): Promise<T> {
  try { return await requestJSON<T>(endpoint, options); }
  catch (error) { return queueError(error); }
}

function etag(queue: QueueState) { return `"${queue.revision}"`; }

export function getQueue(fetcher?: Fetcher) {
  return call<QueueState>('queue', { fetcher });
}

export function getWaiting(source = '', fetcher?: Fetcher) {
  const suffix = source ? `?source=${encodeURIComponent(source)}` : '';
  return call<WaitingList>(`queue/waiting${suffix}`, { fetcher });
}

export function getQueueEntry(id: string, fetcher?: Fetcher) {
  return call<QueueEntryDetail>(`queue/${encodeURIComponent(id)}`, { fetcher });
}

export function addQueueEntry(input: QueueAddInput, queue: QueueState, dryRun: boolean, fetcher?: Fetcher) {
  return call<QueueAddResult>('queue', {
    method: 'POST', body: { ...input, dry_run: dryRun }, etag: etag(queue), fetcher
  });
}

export function updateQueueEntry(id: string, input: { name?: string; content?: string }, queue: QueueState, fetcher?: Fetcher) {
  return call<QueueEntry>(`queue/${encodeURIComponent(id)}`, {
    method: 'PUT', body: input, etag: etag(queue), fetcher
  });
}

export function deleteQueueEntry(id: string, queue: QueueState, fetcher?: Fetcher) {
  return call<QueueState>(`queue/${encodeURIComponent(id)}`, {
    method: 'DELETE', body: {}, etag: etag(queue), fetcher
  });
}

export function importWaiting(source: string, queue: QueueState, fetcher?: Fetcher) {
  return call<QueueImportResult>('queue/import', {
    method: 'POST', body: { source }, etag: etag(queue), fetcher
  });
}

export type {
  QueueAddInput, QueueAddResult, QueueEntry, QueueEntryDetail, QueueImportResult,
  QueueState, WaitingItem, WaitingList
} from './types';
