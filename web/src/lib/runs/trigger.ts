// What started a run: one set of words for both tables of Runs, the run page and a prompt's details.
// Where a prompt came from (the Inbox, a share) is not part of it.
export type Trigger = 'Queued' | 'Run now' | 'Rerun' | 'Schedule';

type Started = { trigger?: string; schedule?: string; origin?: unknown; rerun_of?: unknown };

export function triggerOf(started: Started): Trigger {
  if (started.rerun_of) return 'Rerun';
  if (started.origin || started.schedule || started.trigger === 'recurring') return 'Schedule';
  if (started.trigger === 'rerun') return 'Rerun';
  if (started.trigger === 'manual' || started.trigger === 'immediate') return 'Run now';
  // The queue started it when the working hours opened; runs from before the trigger was recorded count as that.
  return 'Queued';
}
