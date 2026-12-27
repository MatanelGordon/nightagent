import { describe, expect, it } from 'vitest';
import { triggerOf } from './trigger';

describe('what started a run', () => {
  it.each([
    [{ trigger: 'schedule' }, 'Queued'],
    [{}, 'Queued'],
    [{ trigger: 'manual' }, 'Run now'],
    [{ trigger: 'immediate' }, 'Run now'],
    [{ trigger: 'rerun' }, 'Rerun'],
    [{ trigger: 'schedule', schedule: 'Nightly audit', rerun_of: { run: 'r1', step: 'a.md' } }, 'Rerun'],
    [{ trigger: 'recurring' }, 'Schedule'],
    [{ trigger: 'schedule', schedule: 'Nightly audit' }, 'Schedule'],
    [{ origin: { schedule_id: 'weekly' } }, 'Schedule']
  ])('%j is %s', (started, word) => {
    expect(triggerOf(started)).toBe(word);
  });
});
