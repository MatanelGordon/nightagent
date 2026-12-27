import { plural } from '../../lib/format';
import type { Publish } from '../../lib/sources';
import type { Run, RunStep } from '../../lib/timeline/run-data';

export type HistoryStep = RunStep & {
  after?: string[];
  // source is absent for a prompt of the inbox and for an upload.
  source?: string;
  file?: string;
  detached?: boolean;
  publish?: Publish;
  rerun_of?: { run: string; step: string; edited?: boolean };
};

export type HistoryRun = Run & {
  trigger?: string;
  archive?: { state: string; at: string; keep_days?: number };
  steps: HistoryStep[];
};

export const inPlaceTiming = 'Runs now, in this run';
export const chooseRunTiming = 'Choose when it runs';

export function runAgainHash(run: Pick<Run, 'id'>, steps: Array<Pick<RunStep, 'name'>>) {
  const names = steps.map((step) => step.name);
  const route = names.some((name) => name.includes(',')) ? 'history-list' : 'history';
  const selected = route === 'history-list' ? encodeURIComponent(JSON.stringify(names)) : names.map(encodeURIComponent).join(',');
  return `#prompts/add/${route}/${encodeURIComponent(run.id)}/${selected}`;
}

export function historyRemovedReason(run: Run): string {
  const archive = (run as HistoryRun).archive;
  if (archive?.state !== 'removed') return '';
  return `Prompts removed after ${plural(archive.keep_days ?? 0, 'day')}.`;
}

export function runTriggerLabel(run: Run): string {
  const current = run as HistoryRun;
  if (current.origin) return current.origin.name || current.origin.schedule_id;
  if (current.trigger === 'manual' || current.trigger === 'immediate') return 'Run now';
  if (current.trigger === 'rerun') return 'Rerun';
  if (current.trigger === 'schedule') return 'Chain';
  if (current.trigger === 'recurring') return 'Recurring';
  return 'Chain or Run now';
}

export function failureReason(step: RunStep): string {
  return step.status === 'failed' ? [...step.events].reverse().find((event) => event.status === 'failed')?.note || 'Step failed' : '';
}
