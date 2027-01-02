// What the home says about each page without opening it, from the status the app already reads every 1.5 s.
// The words are the glossary's (Queue, Drafts, Run, Step, Report, Schedule, Activity): see UX-review 4.1.
import { formatClock } from '../lib/format';
import type { Run, StatusResponse } from '../lib/timeline/run-data';
import { isTime } from '../lib/timeline/run-data';
import type { MoonFact, MoonFacts } from './contracts';

const count = (n: number, one: string, many = `${one}s`) => `${n} ${n === 1 ? one : many}`;

// What the Queue lists under "Needs attention" beside failed steps (NeedsAttention.svelte), and in the same runs:
// the one that finished last and every run that has not finished (shownRuns of the chain).
const unsettled = ['waiting_for_budget', 'retrying', 'canceled', 'not_started'];
function historyFact(runs: Run[]): MoonFact {
  const failed = runs.flatMap((run) => run.steps).filter((step) => step.status === 'failed').length;
  if (failed > 0) return { hint: `${count(failed, 'failed step')} need${failed === 1 ? 's' : ''} you`, mark: 'needs' };
  const last = runs.find((run) => isTime(run.finished));
  const others = runs.filter((run) => run === last || !isTime(run.finished)).flatMap((run) => run.steps).filter((step) => unsettled.includes(step.status)).length;
  if (others > 0) return { hint: `${count(others, 'step')} need${others === 1 ? 's' : ''} attention`, mark: 'needs' };
  return { hint: 'Nothing needs you', mark: null };
}

export function moonFacts(status: StatusResponse | null): MoonFacts {
  if (!status) return { running: 0, ahead: 0, atRisk: false, online: undefined, pages: {} };
  const open = status.runs.filter((run) => !isTime(run.finished)).flatMap((run) => run.steps);
  const running = open.filter((step) => step.status === 'running').length;
  const ahead = open.filter((step) => step.status === 'queued').length;

  const queue = [running && `${running} running`, ahead && `${ahead} ahead`].filter(Boolean).join(', ');
  const pages: MoonFacts['pages'] = {
    runs: { hint: queue || 'Nothing running', mark: running > 0 ? 'live' : null },
    history: historyFact(status.runs)
  };
  const recurring = status.recurring;
  const schedules: MoonFact | null = !recurring ? null
    : recurring.problem_count > 0 ? { hint: `${count(recurring.problem_count, 'schedule')} need${recurring.problem_count === 1 ? 's' : ''} you`, mark: 'needs' }
    : recurring.enabled && recurring.next_at && isTime(recurring.next_at) ? { hint: `Next at ${formatClock(recurring.next_at, { timeZone: status.timezone || undefined, abbreviation: false })}`, mark: null }
    : null;
  if (schedules) pages.schedules = schedules;
  return { running, ahead, atRisk: !!status.data_at_risk, online: status.healthy, pages };
}
