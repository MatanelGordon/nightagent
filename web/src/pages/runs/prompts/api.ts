import { APIError, requestJSON } from '../../../lib/api';
import type { StepProject } from '../../../lib/timeline/run-data';

export type HistoryEntry = {
  run: string;
  step: string;
  chain: string;
  slug: string;
  trigger: string;
  schedule: string;
  source: string;
  rerun_of: { run: string; step: string; edited?: boolean } | null;
  status: string;
  attempts: number;
  started: string;
  finished: string;
  run_finished: string;
  prompt: 'kept' | 'missing';
  removes_at: string | null;
  title: string;
  bytes: number;
  report: string;
  page: boolean;
  output: unknown;
  links: { answer?: string; report?: string; page?: string };
  files?: { count: number; bytes: number; digest: string };
  project?: StepProject;
};

export type HistoryDetail = HistoryEntry & {
  content: string | null;
  utf8: boolean;
  too_large: boolean;
  digest: string;
  options: Record<string, unknown>;
  issue: string;
};

export type HistoryList = {
  items: HistoryEntry[];
  next_cursor?: string;
  keep_days: number;
  kept_since: string;
  retention_issue?: string;
};

export type HistoryRef = { run: string; step: string; name?: string; source?: string };
// content replaces the kept text; without it the exact copy goes back.
export type EnqueueRef = HistoryRef & { content?: string };
export type EnqueuedItem = Required<HistoryRef> & { renamed: boolean; edited: boolean };
export type EnqueueFailure = HistoryRef & { index: number; code: string; error: string; fields?: Record<string, string> };
export type EnqueueResult = { items: EnqueuedItem[]; failed: EnqueueFailure | null };
export type HistoryProblem = { message: string; code: string; status: number; fields: Record<string, string> };

export function historyKey(ref: Pick<HistoryRef, 'run' | 'step'>) {
  return `${ref.run}\n${ref.step}`;
}

export function historyPath(ref: Pick<HistoryRef, 'run' | 'step'>, suffix = '') {
  const base = `history/${encodeURIComponent(ref.run)}/${encodeURIComponent(ref.step)}`;
  return suffix ? `${base}/${suffix}` : base;
}

export async function listHistory(input: { q: string; status: string; run?: string; cursor?: string }): Promise<HistoryList> {
  const query = new URLSearchParams({ limit: '50' });
  if (input.run) query.set('run', input.run);
  if (input.q) query.set('q', input.q);
  if (input.status) query.set('status', input.status);
  if (input.cursor) query.set('cursor', input.cursor);
  return requestJSON<HistoryList>(`history?${query}`);
}

export function readHistory(ref: HistoryRef) {
  return requestJSON<HistoryDetail>(historyPath(ref));
}

// Kept prompts go back as drafts: nothing runs them until a person chooses when.
export function enqueueHistory(items: EnqueueRef[], onConflict: 'fail' | 'rename') {
  return requestJSON<EnqueueResult>('history/enqueue', { method: 'POST', body: { items, on_conflict: onConflict, draft: true } });
}

export function historyNeedsName(code: string) {
  return ['name_taken', 'no_free_name', 'invalid_name', 'name_required'].includes(code);
}

export function historyRetryRefs(refs: HistoryRef[], name = '', source?: string): HistoryRef[] {
  return refs.map((ref, index) => ({
    run: ref.run,
    step: ref.step,
    ...(source !== undefined ? { source } : {}),
    ...(name && index === 0 ? { name } : {})
  }));
}

export async function historyProblem(reason: unknown): Promise<HistoryProblem> {
  if (reason instanceof APIError) {
    const body = await reason.response.clone().json().catch(() => ({})) as { error?: string; code?: string; fields?: Record<string, string> };
    return { message: body.error || reason.message, code: body.code || '', status: reason.status, fields: body.fields || {} };
  }
  return { message: reason instanceof Error ? reason.message : String(reason), code: '', status: 0, fields: {} };
}
