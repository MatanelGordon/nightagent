import type { requestJSON } from '../api';
import { call, type Fetcher } from './client';
import type {
  QueueAddInput, QueueAddResult, QueueEntry, QueueEntryDetail, QueueImportResult,
  QueueState, WaitingList
} from './types';

// A source can use the service's five-minute maximum; leave time for its answer to reach the page.
const WAITING_READ_TIMEOUT = 315_000;

async function callWithETag<T>(endpoint: string, options: Parameters<typeof requestJSON<T>>[1], fetcher: Fetcher) {
  let etag = '';
  const capture: Fetcher = async (input, init) => {
    const response = await fetcher(input, init);
    etag = response.headers.get('ETag') ?? '';
    return response;
  };
  return { value: await call<T>(endpoint, { ...options, fetcher: capture }), etag };
}

function etag(queue: QueueState | string) { return typeof queue === 'string' ? queue : `"${queue.revision}"`; }

export function getWaiting(source = '', fetcher?: Fetcher) {
  const suffix = source ? `?source=${encodeURIComponent(source)}` : '';
  return call<WaitingList>(`queue/waiting${suffix}`, { fetcher, timeout: WAITING_READ_TIMEOUT });
}

export function getQueueEntry(id: string, fetcher: Fetcher = fetch) {
  return callWithETag<QueueEntryDetail>(`queue/${encodeURIComponent(id)}`, {}, fetcher);
}

export function addQueueEntry(input: QueueAddInput, queue: QueueState, dryRun: boolean, fetcher?: Fetcher) {
  return call<QueueAddResult>('queue', {
    method: 'POST', body: { ...input, dry_run: dryRun }, etag: etag(queue), fetcher
  });
}

export function updateQueueEntry(id: string, input: { name?: string; content?: string }, queue: QueueState | string, fetcher: Fetcher = fetch) {
  return callWithETag<QueueEntry>(`queue/${encodeURIComponent(id)}`, {
    method: 'PUT', body: input, etag: etag(queue)
  }, fetcher);
}

export function deleteQueueEntry(id: string, queue: QueueState | string, fetcher?: Fetcher) {
  return call<QueueState>(`queue/${encodeURIComponent(id)}`, {
    method: 'DELETE', body: {}, etag: etag(queue), fetcher
  });
}

export function importWaiting(source: string, queue: QueueState, fetcher?: Fetcher) {
  return call<QueueImportResult>('queue/import', {
    method: 'POST', body: { source }, etag: etag(queue), fetcher
  });
}

// moveToDrafts takes every prompt out of the queue and keeps each as a draft, all or none.
export function moveToDrafts(queue: QueueState, fetcher?: Fetcher) {
  return call<{ drafts: Array<{ source: string; name: string }>; queue: QueueState }>('queue/drafts', {
    method: 'POST', body: {}, etag: etag(queue), fetcher
  });
}

export type {
  QueueAddInput, QueueAddResult, QueueEntry, QueueEntryDetail, QueueImportResult,
  QueueState, WaitingItem, WaitingList
} from './types';
export { QueueClientError, type Fetcher } from './client';
export * from './sources';
