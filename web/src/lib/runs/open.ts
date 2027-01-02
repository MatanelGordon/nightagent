import { notify } from '../notices';
import { navigateHash } from '../router';

// openRun goes to a run that was just started, and says so when that run waits for another one.
export function openRun(run: { id: string; behind?: string }) {
  if (run.behind) notify({ tone: 'info', text: `This run starts after ${run.behind} finishes.`, key: `run-behind:${run.id}` });
  navigateHash(`#run/${encodeURIComponent(run.id)}`);
}
