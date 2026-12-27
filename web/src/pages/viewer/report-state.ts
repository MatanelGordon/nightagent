import { isTerminal, isTime, type RunStep } from '../../lib/timeline/run-data';

export function reportState(step: RunStep) {
  if (step.report === 'ready') return 'Report';
  if (step.report === 'queued' && isTime(step.report_next)) return 'Failed · Retry';
  if (['queued', 'generating'].includes(step.report ?? '')) return 'Generating';
  if (!isTerminal(step.status)) return 'Step unfinished';
  if (step.options?.skip_report) return 'Off for this step';
  if (!step.attempts) return 'Step did not run';
  return 'Not generated';
}
