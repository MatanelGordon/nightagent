import { APIError, requestJSON } from '../api';
import type { ModelDraft, ModelList, ModelMutation, ModelTest } from './types';

export type Fetcher = (input: RequestInfo | URL, init?: RequestInit) => Promise<Response>;

export class ModelClientError extends Error {
  readonly status: number;
  readonly code: string;
  readonly fields: Record<string, string>;

  constructor(message: string, status: number, code = '', fields: Record<string, string> = {}) {
    super(message);
    this.name = 'ModelClientError';
    this.status = status;
    this.code = code;
    this.fields = fields;
  }
}

async function modelError(error: unknown): Promise<never> {
  if (!(error instanceof APIError)) throw error;
  const body = await error.response.clone().json().catch(() => ({})) as {
    error?: string; code?: string; fields?: Record<string, string>;
  };
  throw new ModelClientError(body.error || error.message, error.status, body.code, body.fields);
}

async function call<T>(endpoint: string, options: Parameters<typeof requestJSON<T>>[1] = {}): Promise<T> {
  try { return await requestJSON<T>(endpoint, options); }
  catch (error) { return modelError(error); }
}

export function getModels(fetcher?: Fetcher): Promise<ModelList> {
  return call<ModelList>('models', { fetcher });
}

export function testModel(draft: ModelDraft, fetcher?: Fetcher): Promise<ModelTest> {
  return call<ModelTest>('models/test', { method: 'POST', body: draft, fetcher });
}

export function createModel(draft: ModelDraft, etag: string, fetcher?: Fetcher): Promise<ModelMutation> {
  return call<ModelMutation>('models', { method: 'POST', body: draft, etag, fetcher });
}

export function updateModel(draft: ModelDraft, etag: string, fetcher?: Fetcher): Promise<ModelMutation> {
  return call<ModelMutation>(`models/${encodeURIComponent(draft.id)}`, { method: 'PUT', body: draft, etag, fetcher });
}

export function removeModel(id: string, etag: string, fetcher?: Fetcher): Promise<ModelMutation> {
  return call<ModelMutation>(`models/${encodeURIComponent(id)}`, { method: 'DELETE', body: {}, etag, fetcher });
}

export type { Model, ModelDraft, ModelField, ModelKind, ModelList, ModelMove, ModelMutation, ModelTest, ModelUse } from './types';
export { MODEL_SECRET_MASK } from './types';
