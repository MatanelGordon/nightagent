import { APIError, requestJSON } from '../api';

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

export async function call<T>(endpoint: string, options: Parameters<typeof requestJSON<T>>[1] = {}): Promise<T> {
  try { return await requestJSON<T>(endpoint, options); }
  catch (error) { return queueError(error); }
}
