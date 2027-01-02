import type { requestJSON } from '../api';
import { call, type Fetcher } from './client';
import type {
  QueueAddInput, QueueAddResult, QueueDraftsResult, QueueEntry, QueueEntryDetail, QueueImportResult,
  QueueState, StepRef
} from './types';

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

export function getQueueEntry(id: string, fetcher: Fetcher = fetch) {
  return callWithETag<QueueEntryDetail>(`queue/${encodeURIComponent(id)}`, {}, fetcher);
}

export function addQueueEntry(input: QueueAddInput, queue: QueueState, dryRun: boolean, fetcher?: Fetcher) {
  return call<QueueAddResult>('queue', {
    method: 'POST', body: { ...input, require_run: true, dry_run: dryRun }, etag: etag(queue), fetcher
  });
}

export function updateQueueEntry(id: string, input: { name?: string; content?: string }, queue: QueueState | string, fetcher: Fetcher = fetch) {
  return callWithETag<QueueEntry>(`queue/${encodeURIComponent(id)}`, {
    method: 'PUT', body: input, etag: etag(queue)
  }, fetcher);
}

// relinkQueueEntry changes the steps of runs that a prompt waits for.
export function relinkQueueEntry(id: string, steps: StepRef[], queue: QueueState | string, fetcher?: Fetcher) {
  return call<QueueEntry>(`queue/${encodeURIComponent(id)}`, { method: 'PUT', body: { after_steps: steps }, etag: etag(queue), fetcher });
}

// setRequiresSuccess says whether a prompt runs only if every step it waits for succeeded.
export function setRequiresSuccess(id: string, value: boolean, queue: QueueState | string, fetcher?: Fetcher) {
  return call<QueueEntry>(`queue/${encodeURIComponent(id)}`, { method: 'PUT', body: { requires_success: value }, etag: etag(queue), fetcher });
}

export function deleteQueueEntry(id: string, queue: QueueState | string, fetcher?: Fetcher) {
  return call<QueueState>(`queue/${encodeURIComponent(id)}`, {
    method: 'DELETE', body: {}, etag: etag(queue), fetcher
  });
}

export function importWaiting(source: string, queue: QueueState, fetcher?: Fetcher) {
  return call<QueueImportResult>('queue/import', {
    method: 'POST', body: { source, require_run: true }, etag: etag(queue), fetcher
  });
}

// moveToDrafts takes every prompt out of the queue, all or none.
export function moveToDrafts(queue: QueueState, fetcher?: Fetcher) {
  return call<QueueDraftsResult>('queue/drafts', { method: 'POST', body: {}, etag: etag(queue), fetcher });
}

export type {
  ProjectChoice, QueueAddInput, QueueAddResult, QueueEntry, QueueEntryDetail, QueueImportResult,
  QueueState, QueueStep, StepRef, WaitingItem, WaitingList, When
} from './types';
export { stepKey } from './types';
export { QueueClientError, type Fetcher } from './client';
export * from './sources';
