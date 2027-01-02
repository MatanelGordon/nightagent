import { APIError, READ_TIMEOUT, requestJSON, requestResponse } from '../../lib/api';
import { actionErrorDetail } from '../../lib/notices';
import { availableZones } from '../../lib/ui/zones';

export type ScheduleIssue = { code?: string; error: string; fields?: Record<string, string> };
export type RunRef = { id: string; step: string; status: string; started?: string; scheduled_for?: string };
export type ScheduleSummary = {
  id: string; name: string; revision: string; enabled: boolean; timezone: string; type: string; summary: string;
  state: string; next_at?: string | null; last_run?: RunRef | null; active_run?: RunRef | null; blocking_run_id?: string; issue?: ScheduleIssue | null;
  schedule?: Rule | null;
  project?: { id: string; name?: string; problem?: string };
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

// listSchedules reads the first page of the schedules; query narrows it down.
export const listSchedules = (query: Record<string, string> = {}) =>
  requestJSON<ScheduleList>(`schedules?${new URLSearchParams({ ...query, limit: '50' })}`);

const PAGE_SIZE = '200';
const RESTARTS = 3;

// One walk over the pages. It stops at a cursor that comes twice, so a server that repeats itself cannot hold it.
async function readPages(query: Record<string, string>): Promise<ScheduleList> {
  let first: ScheduleList | null = null;
  const items = new Map<string, ScheduleSummary>();
  const seen = new Set<string>();
  let cursor = '';
  do {
    const page = await requestJSON<ScheduleList>(`schedules?${new URLSearchParams({ ...query, limit: PAGE_SIZE, ...(cursor ? { cursor } : {}) })}`, { timeout: READ_TIMEOUT });
    first ??= page;
    for (const item of page.items ?? []) {
      // A schedule that started between two pages moved to a later place: the later copy is the newer one.
      items.delete(item.id);
      items.set(item.id, item);
    }
    cursor = page.next_cursor ?? '';
    if (seen.has(cursor)) break;
    seen.add(cursor);
  } while (cursor);
  return { capabilities: first.capabilities, items: [...items.values()] };
}

// listAllSchedules reads all pages, for a list that counts them. When the list changes between two pages
// the server says list_changed, and the reading starts again from the first page.
export async function listAllSchedules(query: Record<string, string> = {}): Promise<ScheduleList> {
  for (let restart = 0; ; restart++) {
    try { return await readPages(query); }
    catch (reason) {
      if (!(reason instanceof APIError && reason.code === 'list_changed') || restart >= RESTARTS) throw reason;
    }
  }
}

// previewDates asks for the next five dates of a rule. Only a script rule sends its script.
export const previewDates = (timezone: string, schedule: Rule, script?: string) =>
  requestJSON<{ occurrences: Array<{ at: string }>; warnings: Array<{ message: string }> }>('schedules/preview', {
    method: 'POST',
    body: { timezone, schedule, ...(schedule.type === 'script' ? { script } : {}), count: 5 }
  });

// zones is the list of the shared time-zone control, the same in Working hours, Schedules and Activity.
export const zones = availableZones;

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

// The wall clock of an instant in a zone, as a datetime-local input takes it. Empty when either is unknown.
export function wallTime(iso: string, timeZone: string): string {
  try {
    const parts = new Intl.DateTimeFormat('en-CA', { timeZone, hourCycle: 'h23', year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit' }).formatToParts(new Date(iso));
    const part = (type: string) => parts.find((item) => item.type === type)?.value ?? '';
    return `${part('year')}-${part('month')}-${part('day')}T${part('hour')}:${part('minute')}`;
  } catch { return ''; }
}

// The instant of a wall clock in a zone, in UTC. Empty when the clock is not a date.
export function instantOf(wall: string, timeZone: string): string {
  if (!/^\d{4}-\d\d-\d\dT\d\d:\d\d/.test(wall)) return '';
  const asUTC = Date.parse(`${wall.slice(0, 16)}:00Z`);
  const offset = (at: number) => Date.parse(`${wallTime(new Date(at).toISOString(), timeZone)}:00Z`) - at;
  // The offset of the first guess is wrong only across a clock change: the second one is of the answer.
  const at = asUTC - offset(asUTC - offset(asUTC));
  return Number.isNaN(at) ? '' : new Date(at).toISOString().replace(/\.\d+Z$/, 'Z');
}
