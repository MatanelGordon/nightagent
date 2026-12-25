import { describe, expect, it } from 'vitest';
import { historyRemovedReason, runTriggerLabel } from './presentation';

describe('run presentation', () => {
  it('calls the immediate trigger Run now', () => {
    expect(runTriggerLabel({ trigger: 'immediate' } as never)).toBe('Run now');
  });

  it('says after how many days the prompts were removed', () => {
    const removed = (keep_days: number) => historyRemovedReason({ archive: { state: 'removed', at: '', keep_days } } as never);
    expect([1, 7].map(removed)).toEqual(['Prompts removed after 1 day.', 'Prompts removed after 7 days.']);
  });
});
