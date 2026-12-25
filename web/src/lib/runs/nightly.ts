import { nightly as startTime } from '../format';
import { isTime, type StatusResponse } from '../timeline/run-data';

export type Nightly = { ok: boolean; code?: 'no_days' | 'fault'; behind?: string; missed?: { at: string; code: string } };
// What a page knows about the next nightly start. read: the status was read at least once.
export type NextRun = { read: boolean; at: string; timezone: string; nightly?: Nightly };

export const noNextRun: NextRun = { read: false, at: '', timezone: '' };

const noRun: Record<string, string> = {
  no_days: 'No weekday is selected in the schedule.',
  fault: 'NightAgent could not save its state. Restart it; the Logs page has the details.'
};
const missed: Record<string, string> = {
  not_running: 'NightAgent was not running.',
  run_active: 'another run was still going.',
  invalid_prompt: 'a prompt could not run. The Logs page has the details.'
};

export function nextRunOf(status: StatusResponse): NextRun {
  return { read: true, at: isTime(status.next) ? status.next ?? '' : '', timezone: status.timezone ?? '', nightly: status.nightly };
}

export function hasNextRun(next: NextRun): boolean {
  return next.read && next.at !== '';
}

export function noRunReason(next: NextRun): string {
  if (!next.read || hasNextRun(next)) return '';
  return noRun[next.nightly?.code ?? ''] ?? 'No nightly run is scheduled.';
}

export function willRun(next: NextRun): string {
  return hasNextRun(next) ? `Will run ${startTime(next.at, { timeZone: next.timezone })}` : '';
}

export function missedText(next: NextRun): string {
  const last = next.nightly?.missed;
  if (!last) return '';
  return `The run of ${startTime(last.at, { timeZone: next.timezone })} did not start: ${missed[last.code] ?? 'the Logs page has the details.'}`;
}
