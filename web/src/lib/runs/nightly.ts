import { nightly } from '../format';
import type { WaitingItem } from '../queue';
import { isTime, type StatusResponse } from '../timeline/run-data';

export type Nightly = {
  ok: boolean;
  code?: 'no_days' | 'fault';
  // behind is the unfinished run that goes on without the queue.
  behind?: string;
  // missed is the last nightly start that did not happen.
  missed?: { at: string; code: string };
};
// What a page knows about the next nightly start. read: the status was read at least once.
export type NextRun = { read: boolean; at: string; timezone: string; nightly?: Nightly };
// When a prompt runs, in words. Only when no run comes for it there is a reason.
export type RunState = { text: string; reason: string };

export const noNextRun: NextRun = { read: false, at: '', timezone: '' };
export const unreadRun = 'The next run could not be read.';
export const noRunScheduled = 'Waiting: no run scheduled';

const noRunReasons: Record<string, string> = {
  no_days: 'No weekday is selected in the schedule.',
  fault: 'NightAgent could not save its state. Restart it; the Logs page has the details.'
};
const missedReasons: Record<string, string> = {
  not_running: 'NightAgent was not running.',
  run_active: 'another run was still going.',
  invalid_prompt: 'a prompt could not run. The Logs page has the details.'
};

export function nextRunOf(status: StatusResponse): NextRun {
  const at = isTime(status.next) ? status.next ?? '' : '';
  return { read: true, at, timezone: status.timezone ?? '', nightly: status.nightly };
}

const timeOf = (at: string, next: NextRun) => nightly(at, { timeZone: next.timezone });

export const hasNextRun = (next: NextRun): boolean => next.read && next.at !== '';
export const runTime = (next: NextRun): string => timeOf(next.at, next);
export const willRun = (next: NextRun): string => hasNextRun(next) ? `Will run ${runTime(next)}` : '';

export function noRunReason(next: NextRun): string {
  if (!next.read || hasNextRun(next)) return '';
  return noRunReasons[next.nightly?.code ?? ''] ?? 'No nightly run is scheduled.';
}

export const runNowFault = (next: NextRun) => next.nightly?.code === 'fault' ? noRunReasons.fault : '';

export function missedText(next: NextRun): string {
  const missed = next.nightly?.missed;
  if (!missed) return '';
  return `The run of ${timeOf(missed.at, next)} did not start: ${missedReasons[missed.code] ?? 'the Logs page has the details.'}`;
}

// planned is what to say when a run comes.
function runState(next: NextRun, planned: string): RunState {
  const reason = noRunReason(next);
  return { text: !next.read ? unreadRun : reason ? noRunScheduled : planned, reason };
}

export function queuedState(next: NextRun): RunState {
  return runState(next, next.nightly?.behind
    ? `Waits for a run: the next one starts ${runTime(next)}`
    : `Runs at ${runTime(next)} (next run)`);
}

export const blockedFile = 'The name fits, but a start would skip this file for now.';

export function waitingState(item: Pick<WaitingItem, 'queued' | 'runs' | 'blocked'>, next: NextRun): RunState {
  if (item.queued) return { text: 'copy queued', reason: '' };
  if (item.blocked) return { text: blockedFile, reason: '' };
  return item.runs ? runState(next, willRun(next)) : { text: 'Draft', reason: '' };
}
