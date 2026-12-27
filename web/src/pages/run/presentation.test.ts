import { describe, expect, it } from 'vitest';
import { historyRemovedReason, runTriggerLabel } from './presentation';

describe('run presentation', () => {
  it('names the trigger of a run with the words of the shared list', () => {
    const label = (run: object) => runTriggerLabel(run as never);
    expect([{ trigger: 'immediate' }, { trigger: 'rerun' }, { trigger: 'schedule' }, {}, { trigger: 'recurring' }, { origin: { schedule_id: 'weekly', name: 'Weekly audit' } }].map(label))
      .toEqual(['Run now', 'Rerun', 'Queued', 'Queued', 'Schedule', 'Schedule']);
  });

  it('says after how many days the prompts were removed', () => {
    const removed = (keep_days: number) => historyRemovedReason({ archive: { state: 'removed', at: '', keep_days } } as never);
    expect([1, 7].map(removed)).toEqual(['Prompts removed after 1 day.', 'Prompts removed after 7 days.']);
  });
});
