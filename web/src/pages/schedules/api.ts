import { requestJSON, requestResponse } from '../../lib/api';
import { actionErrorDetail } from '../../lib/notices';

export type ScheduleIssue = { code?: string; error: string; fields?: Record<string, string> };
export type RunRef = { id: string; step: string; status: string; started?: string; scheduled_for?: string };
export type ScheduleSummary = {
  id: string; name: string; revision: string; enabled: boolean; timezone: string; type: string; summary: string;
  state: string; next_at?: string | null; last_run?: RunRef | null; active_run?: RunRef | null; blocking_run_id?: string; issue?: ScheduleIssue | null;
};
export type Capabilities = {
  enabled: boolean; scripts_enabled: boolean; service_timezone: string; default_time: string;
  scan_issues: Array<{ entry: string; issue: ScheduleIssue }>; issue?: ScheduleIssue | null;
};
export type ScheduleList = { items: ScheduleSummary[]; capabilities: Capabilities; next_cursor?: string };
export type Rule = { type: string; at?: string; days?: string[]; expression?: string; every?: string; anchor?: string };
export type ScheduleDefinition = {
  id: string; prompt: string; script?: string; raw_settings?: string; protected?: string;
  settings?: { version: number; name: string; enabled: boolean; timezone: string; schedule: Rule };
  issues?: ScheduleIssue[];
};
export type ScheduleHistory = RunRef & { revision: string; timezone: string; summary: string; finished?: string; attempts: number; report: string };

// listSchedules reads the first page of the recurring prompts; query narrows it down.
export const listSchedules = (query: Record<string, string> = {}) =>
  requestJSON<ScheduleList>(`schedules?${new URLSearchParams({ ...query, limit: '50' })}`);

export const zones = () => ['UTC', ...(Intl.supportedValuesOf?.('timeZone') ?? [])];

export function uiState(value: string): 'running' | 'queued' | 'waiting' | 'done' | 'failed' | 'skipped' | 'canceled' {
  if (['running', 'queued', 'waiting', 'done', 'failed', 'skipped', 'canceled'].includes(value)) return value as ReturnType<typeof uiState>;
  if (value === 'retrying' || value === 'paused') return 'waiting';
  if (value === 'invalid' || value === 'blocked') return 'failed';
  if (value === 'disabled' || value === 'suspended') return 'canceled';
  return 'queued';
}

export function scheduleIDFromHash() {
  const parts = window.location.hash.replace(/^#/, '').split('/');
  try { return decodeURIComponent(parts[1] ?? ''); } catch { return ''; }
}

export async function readSchedule(id: string): Promise<{ definition: ScheduleDefinition; etag: string }> {
  const response = await requestResponse(`schedules/${encodeURIComponent(id)}`, { timeout: 10_000 });
  if (!response.ok) {
    const body = await response.json().catch(() => ({})) as { error?: string };
    throw new Error(body.error || `${response.status} ${response.statusText}`);
  }
  return { definition: await response.json() as ScheduleDefinition, etag: response.headers.get('ETag') ?? '' };
}

export async function saveDefinition(definition: ScheduleDefinition, etag = '') {
  const endpoint = etag ? `schedules/${encodeURIComponent(definition.id)}` : 'schedules';
  return requestJSON(endpoint, { method: etag ? 'PUT' : 'POST', body: definition, etag });
}

// Why Enable or Disable did not work, for the question that asked.
export const toggleProblem = (reason: unknown) =>
  `The schedule could not be changed. ${actionErrorDetail(reason) ?? 'Try again or check the Activity page.'}`;
