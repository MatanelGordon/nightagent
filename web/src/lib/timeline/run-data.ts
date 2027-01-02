import { APIError, READ_TIMEOUT, requestJSON } from '../api';
import { duration, elapsed, formatClock, formatInstant } from '../format';
import type { ChainEdge, ChainLane, ChainNode, FlowState, StepBehind, WaitsFor } from '../flow/types';
import { readStatus } from '../page-reads';
import { reportHash } from '../router';
import { startNow, type StartState } from '../runs';
import type { Hours, Nightly } from '../runs/hours';

export { duration, elapsed, formatClock, formatInstant } from '../format';

export type Fetcher = (input: RequestInfo | URL, init?: RequestInit) => Promise<Response>;

export type RunEvent = { at: string; status: string; note?: string };
export type OutputState = { state: 'cut' | 'removed'; at: string; limit_mb?: number; keep_days?: number };
// The project as the step recorded it, so the name stays readable after the project is gone. name and path are ""
// when the project was not known. problem says why it could not be used when it was last looked up. inode is only
// for the service: a big one is not exact in JavaScript. workdir is the folder in the project that the step works in,
// when it is not the folder of the project itself. Both are missing until the folder was looked at.
export type StepProject = {
  id: string;
  name: string;
  machine: string;
  path: string;
  inode?: number;
  workdir?: string;
  problem?: string;
};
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
  // output_line: one sentence that NightAgent wrote about the new files of the step. Shown as text.
  output_line?: string;
  options?: { max_retries?: number; skip_report?: boolean; model?: string };
  // after_steps: the steps of earlier runs it waited for while it was a prompt of the chain.
  after_steps?: { run: string; step: string }[];
  // requires_success: it ran only if the step before it succeeded. A run from before this setting has no value,
  // and that reads as true.
  requires_success?: boolean;
  // waits_for: lane, the step is ready and waits only for a free lane, on a queued step; folder, its output folder
  // does not answer, on a running one.
  // project: another step holds its folder, and behind is that step.
  waits_for?: WaitsFor;
  behind?: StepBehind;
  project?: StepProject;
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
  next?: string;
  timezone: string;
  healthy: boolean;
  // The Data folder is outside the container's volume.
  data_at_risk?: boolean;
  start?: StartState;
  nightly?: Nightly;
  hours?: Hours;
  schedule?: { start?: string; stop_after?: string; days?: string[]; windows?: string[] };
  recurring?: RecurringOverview;
};

export type RunsResponse = { items: Run[]; next_cursor: string | null };

export const isTime = (value?: string | null) => !!value && !value.startsWith('0001-') && !Number.isNaN(new Date(value).valueOf());
export const isTerminal = (status: string) => ['done', 'failed', 'skipped', 'not_started', 'moved', 'canceled'].includes(status);

export function stepState(status: string): FlowState {
  if (status === 'waiting_for_budget' || status === 'waiting' || status === 'retrying') return 'waiting';
  if (status === 'not_started') return 'skipped';
  if (status === 'running' || status === 'queued' || status === 'done' || status === 'failed' || status === 'skipped' || status === 'moved' || status === 'canceled') return status;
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

export function runTrigger(run: Run): string {
  return run.origin?.name || run.origin?.schedule_id || 'nightly';
}

export function maxAttempts(step: RunStep): number | undefined {
  const retries = step.options?.max_retries;
  return retries === undefined ? undefined : Math.max(step.attempts, retries + 1);
}

// laneSummary is the line of a chain of a run. A chain "stopped" only when the failure held it: a later step was
// skipped, or no later step ran or can still run. A chain that went on after a failed step shows its count.
export function laneSummary(steps: RunStep[]): string {
  const at = steps.findIndex((step) => step.status === 'failed');
  const later = at < 0 ? [] : steps.slice(at + 1);
  const held = (step: RunStep) => ['skipped', 'not_started', 'canceled'].includes(step.status);
  if (at >= 0 && (later.some((step) => step.status === 'skipped') || later.every(held))) return `stopped after ${steps[at].name} failed`;
  return `${steps.filter((step) => step.status === 'done').length} of ${steps.length} done`;
}

export function graphFor(run: Run): { nodes: ChainNode[]; edges: ChainEdge[]; lanes: ChainLane[] } {
  const laneNames = [...new Set(run.steps.map((step) => step.chain || 'default'))];
  const lanes = laneNames.map((lane, order) => {
    const steps = run.steps.filter((step) => (step.chain || 'default') === lane);
    return { id: lane, label: `Chain ${lane}`, order, summary: laneSummary(steps) };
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
        reportHref: step.report === 'ready' ? reportHash(run.id, step.name) : undefined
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
export const getRun = (id: string, fetcher?: Fetcher) => requestJSON<Run>(`runs/${encodeURIComponent(id)}`, { ...options(fetcher), timeout: READ_TIMEOUT });
export async function getRoutedRun(id: string, fetcher?: Fetcher): Promise<Run | null> {
  const status = await readStatus(fetcher);
  const live = status.runs.find((run) => run.id === id);
  if (live || status.runs.length === 0) return live ?? null;
  return getRun(id, fetcher);
}
export const startRun = startNow;
export const controlRun = (run: string, action: 'pause' | 'resume', fetcher?: Fetcher) => requestJSON<Run>(`runs/${encodeURIComponent(run)}/${action}`, { ...options(fetcher), method: 'POST', body: {} });
export const controlStep = (run: string, step: string, action: 'cancel' | 'retry' | 'rerun' | 'report', fetcher?: Fetcher) => requestJSON<Run>(`runs/${encodeURIComponent(run)}/${encodeURIComponent(step)}/${action}`, { ...options(fetcher), method: 'POST', body: {} });

// cancelRun stops every step of a run that has not finished, the last one first. A step that finished meanwhile
// is no problem.
export async function cancelRun(run: Run, fetcher?: Fetcher) {
  for (const step of run.steps.filter((item) => !isTerminal(item.status)).reverse()) {
    try { await controlStep(run.id, step.name, 'cancel', fetcher); }
    catch (caught) {
      if (caught instanceof APIError && caught.status === 409 && /already finished/i.test(caught.message)) continue;
      throw caught;
    }
  }
}
