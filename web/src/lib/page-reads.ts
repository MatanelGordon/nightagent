import { READ_TIMEOUT, requestJSON } from './api';
import { displayZone } from './format';
import { call as queueCall } from './queue/client';
import type { QueueState } from './queue/types';
import type { Fetcher, RunsResponse, StatusResponse as DefaultStatusResponse } from './timeline/run-data';

const options = (fetcher?: Fetcher) => ({ fetcher, baseURI: window.location.href, timeout: READ_TIMEOUT });

export function readStatus<T = DefaultStatusResponse>(fetcher?: Fetcher, limit: number | null = 20) {
  const endpoint = limit === null ? 'status' : `status?limit=${limit}`;
  return requestJSON<T>(endpoint, options(fetcher)).then((status) => {
    displayZone.set((status as { timezone?: string }).timezone || undefined);
    return status;
  });
}

export function readRuns(cursor = '', fetcher?: Fetcher) {
  const after = cursor ? `&cursor=${encodeURIComponent(cursor)}` : '';
  return requestJSON<RunsResponse>(`runs?limit=50${after}`, options(fetcher));
}

export function readQueue(fetcher?: Fetcher) {
  return queueCall<QueueState>('queue', options(fetcher));
}
