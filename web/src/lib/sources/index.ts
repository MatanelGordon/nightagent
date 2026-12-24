import { APIError, requestJSON } from '../api';
import type {
  Publish, RemoveSourceChoice, SourceDraft, SourceList, SourceMutation, SourceTest
} from './types';

export type Fetcher = (input: RequestInfo | URL, init?: RequestInit) => Promise<Response>;

export class SourceClientError extends Error {
  readonly status: number;
  readonly code: string;
  readonly fields: Record<string, string>;
  readonly queueRevision: string;

  constructor(message: string, status: number, code = '', fields: Record<string, string> = {}, queueRevision = '') {
    super(message);
    this.name = 'SourceClientError';
    this.status = status;
    this.code = code;
    this.fields = fields;
    this.queueRevision = queueRevision;
  }
}

async function sourceError(error: unknown): Promise<never> {
  if (!(error instanceof APIError)) throw error;
  const body = await error.response.clone().json().catch(() => ({})) as {
    error?: string; code?: string; fields?: Record<string, string>; queue_revision?: string;
  };
  throw new SourceClientError(
    body.error || error.message, error.status, body.code, body.fields, body.queue_revision
  );
}

async function call<T>(endpoint: string, options: Parameters<typeof requestJSON<T>>[1] = {}): Promise<T> {
  try { return await requestJSON<T>(endpoint, options); }
  catch (error) { return sourceError(error); }
}

export function getSources(fetcher?: Fetcher): Promise<SourceList> {
  return call<SourceList>('sources', { fetcher });
}

export function testSource(draft: SourceDraft, fetcher?: Fetcher): Promise<SourceTest> {
  return call<SourceTest>('sources/test', { method: 'POST', body: draft, fetcher });
}

export function createSource(draft: SourceDraft, etag: string, fetcher?: Fetcher): Promise<SourceMutation> {
  return call<SourceMutation>('sources', { method: 'POST', body: draft, etag, fetcher });
}

export function updateSource(draft: SourceDraft, etag: string, fetcher?: Fetcher): Promise<SourceMutation> {
  return call<SourceMutation>(`sources/${encodeURIComponent(draft.id)}`, {
    method: 'PUT', body: draft, etag, fetcher
  });
}

export function reorderSources(ids: string[], etag: string, fetcher?: Fetcher): Promise<SourceMutation> {
  return call<SourceMutation>('sources/reorder', { method: 'POST', body: { ids }, etag, fetcher });
}

export function removeSource(id: string, etag: string, choice?: RemoveSourceChoice, fetcher?: Fetcher): Promise<SourceMutation> {
  return call<SourceMutation>(`sources/${encodeURIComponent(id)}`, {
    method: 'DELETE', body: choice ?? {}, etag, fetcher
  });
}

export function copyNow(run: string, step: string, fetcher?: Fetcher): Promise<{ publish: Publish }> {
  return call<{ publish: Publish }>(
    `runs/${encodeURIComponent(run)}/${encodeURIComponent(step)}/copy`,
    { method: 'POST', body: {}, fetcher }
  );
}

export type {
  Publish, RemoveSourceChoice, Source, SourceCheck, SourceDraft, SourceField, SourceHealth,
  SourceKind, SourceList, SourceMutation, SourceStart, SourceStatus, SourceTest
} from './types';
export { SOURCE_SECRET_MASK } from './types';
