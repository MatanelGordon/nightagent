import type { Run, RunStep } from '../../lib/timeline/run-data';

export type HistoryStep = RunStep & {
  after?: string[];
  rerun_of?: { run: string; step: string; edited?: boolean };
};

export type HistoryRun = Run & {
  trigger?: string;
  archive?: { state: string; at: string; keep_days?: number };
  steps: HistoryStep[];
};

export function runAgainHash(run: Pick<Run, 'id'>, steps: Array<Pick<RunStep, 'name'>>) {
  return `#prompts/add/history/${encodeURIComponent(run.id)}/${steps.map((step) => encodeURIComponent(step.name)).join(',')}`;
}

export function historyRemovedReason(run: Run): string {
  const archive = (run as HistoryRun).archive;
  if (archive?.state !== 'removed') return '';
  return `Prompts removed after ${archive.keep_days ?? 0} days.`;
}

export function runTriggerLabel(run: Run): string {
  const current = run as HistoryRun;
  if (current.origin) return current.origin.name || current.origin.schedule_id;
  if (current.trigger === 'manual') return 'Run now';
  if (current.trigger === 'rerun') return 'Rerun';
  if (current.trigger === 'schedule') return 'Nightly';
  if (current.trigger === 'recurring') return 'Recurring';
  return 'Nightly or Run now';
}
