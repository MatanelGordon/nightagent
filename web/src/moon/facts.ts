// What the home says about each page without opening it, from the status the app already reads every 1.5 s.
// The words are the glossary's (Queue, Drafts, Run, Step, Report, Schedule, Activity): see UX-review 4.1.
import { formatClock } from '../lib/format';
import type { StatusResponse } from '../lib/timeline/run-data';
import { isTime } from '../lib/timeline/run-data';
import type { MoonFact, MoonFacts } from './contracts';

const count = (n: number, one: string, many = `${one}s`) => `${n} ${n === 1 ? one : many}`;

export function moonFacts(status: StatusResponse | null): MoonFacts {
  if (!status) return { running: 0, ahead: 0, atRisk: false, online: undefined, pages: {} };
  const open = status.runs.filter((run) => !isTime(run.finished)).flatMap((run) => run.steps);
  const running = open.filter((step) => step.status === 'running').length;
  const ahead = open.filter((step) => step.status === 'queued').length;
  const failed = status.runs.filter((run) => isTime(run.finished)).flatMap((run) => run.steps).filter((step) => step.status === 'failed').length;

  const queue = [running && `${running} running`, ahead && `${ahead} ahead`].filter(Boolean).join(', ');
  const pages: MoonFacts['pages'] = {
    runs: { hint: queue || 'Nothing running', mark: running > 0 ? 'live' : null },
    history: failed > 0 ? { hint: `${count(failed, 'failed step')} need${failed === 1 ? 's' : ''} you`, mark: 'needs' } : { hint: 'Nothing needs you', mark: null }
  };
  const recurring = status.recurring;
  const schedules: MoonFact | null = !recurring ? null
    : recurring.problem_count > 0 ? { hint: `${count(recurring.problem_count, 'schedule')} need${recurring.problem_count === 1 ? 's' : ''} you`, mark: 'needs' }
    : recurring.enabled && recurring.next_at && isTime(recurring.next_at) ? { hint: `Next at ${formatClock(recurring.next_at, { timeZone: status.timezone || undefined, abbreviation: false })}`, mark: null }
    : null;
  if (schedules) pages.schedules = schedules;
  return { running, ahead, atRisk: !!status.data_at_risk, online: status.healthy, pages };
}
