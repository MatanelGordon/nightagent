import { requestJSON } from '../api';
import type { ChainEdge, ChainLane, ChainNode, FlowState } from '../flow/types';

export type Fetcher = (input: RequestInfo | URL, init?: RequestInit) => Promise<Response>;

export type RunEvent = { at: string; status: string; note?: string };
export type OutputState = { state: 'cut' | 'removed'; at: string; limit_mb?: number; keep_days?: number };
export type RunStep = {
  name: string;
  chain: string;
  slug: string;
  status: string;
  session?: string;
  harness?: string;
  attempts: number;
  failures: number;
  waits: number;
  started: string;
  finished: string;
  next: string;
  events: RunEvent[];
  branch?: string;
  commits?: string;
  diff?: string;
  report?: string;
  report_at?: string;
  report_next?: string;
  page?: boolean;
  output?: OutputState;
  options?: { max_retries?: number; skip_report?: boolean; model?: string };
};

export type RunOrigin = {
  kind: string;
  schedule_id: string;
  name: string;
  scheduled_for: string;
  summary: string;
};

export type Run = {
  id: string;
  started: string;
  finished: string;
  stop: string;
  cutoff: string;
  paused: boolean;
  steps: RunStep[];
  origin?: RunOrigin;
};

export type RecurringOverview = {
  enabled: boolean;
  next_at: string | null;
  waiting_count: number;
  problem_count: number;
  pending_inbox_at?: string | null;
  issue?: { message?: string; error?: string } | null;
};

export type StatusResponse = {
  runs: Run[];
  next: string;
  timezone: string;
  healthy: boolean;
  schedule?: { start?: string; stop_after?: string; days?: string[] };
  recurring?: RecurringOverview;
};

export type RunsResponse = { items: Run[]; next_cursor: string | null };

export const isTime = (value?: string | null) => !!value && !value.startsWith('0001-') && !Number.isNaN(new Date(value).valueOf());
export const isTerminal = (status: string) => ['done', 'failed', 'skipped', 'not_started', 'canceled'].includes(status);

export function stepState(status: string): FlowState {
  if (status === 'waiting_for_budget' || status === 'waiting' || status === 'retrying') return 'waiting';
  if (status === 'not_started') return 'skipped';
  if (status === 'running' || status === 'queued' || status === 'done' || status === 'failed' || status === 'skipped' || status === 'canceled') return status;
  return 'queued';
}

export function runState(run: Run): FlowState {
  if (!isTime(run.finished)) {
    if (run.steps.some((step) => step.status === 'running')) return 'running';
    if (run.steps.some((step) => step.status === 'waiting_for_budget' || step.status === 'retrying')) return 'waiting';
    return 'queued';
  }
  if (run.steps.some((step) => step.status === 'failed')) return 'failed';
  if (run.steps.every((step) => step.status === 'canceled')) return 'canceled';
  return 'done';
}

export function duration(milliseconds: number): string {
  const seconds = Math.max(0, Math.floor(milliseconds / 1000));
  if (seconds < 60) return `${seconds}s`;
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes}m ${seconds % 60}s`;
  return `${Math.floor(minutes / 60)}h ${minutes % 60}m`;
}

export function elapsed(start?: string, finish?: string, now = Date.now()): string {
  if (!isTime(start)) return '—';
  const end = isTime(finish) ? new Date(finish as string).valueOf() : now;
  return duration(end - new Date(start as string).valueOf());
}

export function waitMilliseconds(step: RunStep, now = Date.now()): number {
  let total = 0;
  for (let index = 0; index < (step.events ?? []).length; index += 1) {
    if (step.events[index].status !== 'waiting_for_budget') continue;
    const start = new Date(step.events[index].at).valueOf();
    const next = step.events[index + 1]?.at;
    total += (isTime(next) ? new Date(next).valueOf() : now) - start;
  }
  return Math.max(0, total);
}

export function formatInstant(value?: string | null, options: Intl.DateTimeFormatOptions = {}): string {
  if (!isTime(value)) return '—';
  return new Intl.DateTimeFormat(undefined, { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit', ...options }).format(new Date(value as string));
}

export function formatClock(value?: string | null): string {
  if (!isTime(value)) return '—';
  return new Intl.DateTimeFormat(undefined, { hour: '2-digit', minute: '2-digit', second: '2-digit' }).format(new Date(value as string));
}

export function runTrigger(run: Run): string {
  return run.origin?.name || run.origin?.schedule_id || 'nightly';
}

export function maxAttempts(step: RunStep): number | undefined {
  const retries = step.options?.max_retries;
  return retries === undefined ? undefined : Math.max(step.attempts, retries + 1);
}

export function graphFor(run: Run): { nodes: ChainNode[]; edges: ChainEdge[]; lanes: ChainLane[] } {
  const laneNames = [...new Set(run.steps.map((step) => step.chain || 'default'))];
  const lanes = laneNames.map((lane, order) => {
    const steps = run.steps.filter((step) => (step.chain || 'default') === lane);
    const done = steps.filter((step) => step.status === 'done').length;
    const failed = steps.find((step) => step.status === 'failed');
    return { id: lane, label: `Chain ${lane}`, order, summary: failed ? `stopped after ${failed.name} failed` : `${done} of ${steps.length} done` };
  });
  const nodes: ChainNode[] = [];
  const edges: ChainEdge[] = [];
  for (const lane of lanes) {
    const steps = run.steps.filter((step) => (step.chain || 'default') === lane.id);
    let blocked = false;
    steps.forEach((step, order) => {
      const state = stepState(step.status);
      nodes.push({
        id: step.name,
        lane: lane.id,
        order,
        label: step.name,
        state,
        summary: state === 'waiting' && isTime(step.next) ? `retries in ${duration(new Date(step.next).valueOf() - Date.now())}` : step.events?.at(-1)?.note || (step.report === 'ready' ? 'report ready' : undefined),
        attempts: step.attempts,
        maxAttempts: maxAttempts(step),
        duration: elapsed(step.started, step.finished),
        wait: step.waits ? duration(waitMilliseconds(step)) : undefined,
        href: `#step/${encodeURIComponent(run.id)}/${encodeURIComponent(step.name)}`,
        logHref: `#step/${encodeURIComponent(run.id)}/${encodeURIComponent(step.name)}`,
        reportHref: step.report === 'ready' ? `#report/${encodeURIComponent(run.id)}/${encodeURIComponent(step.name)}` : undefined
      });
      if (order > 0) {
        const previous = steps[order - 1];
        blocked ||= previous.status === 'failed';
        edges.push({
          id: `${previous.name}-${step.name}`,
          source: previous.name,
          target: step.name,
          state: blocked ? 'blocked' : step.status === 'running' ? 'running' : previous.status === 'done' ? 'done' : 'queued',
          label: blocked ? 'blocked' : undefined
        });
      }
    });
  }
  return { nodes, edges, lanes };
}

export function hashParts(): string[] {
  try { return window.location.hash.replace(/^#\/?/, '').split('/').map(decodeURIComponent); }
  catch { return []; }
}

export function documentURL(path: string, baseURI = window.location.href): string {
  const base = new URL(baseURI);
  base.hash = '';
  base.search = '';
  const directory = base.pathname.endsWith('/') ? base : new URL('.', base);
  return new URL(path.replace(/^\//, ''), directory).toString();
}

export const stem = (name: string) => name.replace(/\.[^.]*$/, '');

const options = (fetcher?: Fetcher) => ({ fetcher, baseURI: window.location.href });
export const getStatus = (fetcher?: Fetcher) => requestJSON<StatusResponse>('status?limit=20', options(fetcher));
export const getRuns = (cursor = '', fetcher?: Fetcher) => requestJSON<RunsResponse>(`runs?limit=50${cursor ? `&cursor=${encodeURIComponent(cursor)}` : ''}`, options(fetcher));
export const getRun = (id: string, fetcher?: Fetcher) => requestJSON<Run>(`runs/${encodeURIComponent(id)}`, options(fetcher));
export async function getRoutedRun(id: string, fetcher?: Fetcher): Promise<Run | null> {
  const status = await getStatus(fetcher);
  const live = status.runs.find((run) => run.id === id);
  if (live || status.runs.length === 0) return live ?? null;
  return getRun(id, fetcher);
}
export const startRun = (fetcher?: Fetcher) => requestJSON<Run>('runs', { ...options(fetcher), method: 'POST', body: {} });
export const controlRun = (run: string, action: 'pause' | 'resume', fetcher?: Fetcher) => requestJSON<Run>(`runs/${encodeURIComponent(run)}/${action}`, { ...options(fetcher), method: 'POST', body: {} });
export const controlStep = (run: string, step: string, action: 'cancel' | 'retry' | 'rerun' | 'report', fetcher?: Fetcher) => requestJSON<Run>(`runs/${encodeURIComponent(run)}/${encodeURIComponent(step)}/${action}`, { ...options(fetcher), method: 'POST', body: {} });
