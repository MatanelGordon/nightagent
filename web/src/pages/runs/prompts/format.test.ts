import { describe, expect, it } from 'vitest';
import { relative } from '../../../lib/format';
import { removesIn, triggerDetail } from './format';

describe('formatting of the prompts that ran', () => {
  it('keeps completion relative and names what happens to a copy', () => {
    const finished = '2026-12-22T21:04:00Z';
    const now = Date.parse('2026-12-23T21:04:00Z');

    expect(relative(finished, now)).toBe('1 day ago');
    expect(removesIn('2026-12-29T21:04:00Z', now)).toBe('Deleted in 6 days');
    expect(removesIn('2026-12-24T21:04:00Z', now)).toBe('Deleted in 1 day');
    expect(removesIn('2026-12-23T21:04:00Z', now)).toBe('Deleted today');
  });

  it('keeps empty values explicit', () => {
    expect(relative('')).toBe('');
    expect(removesIn(null)).toBe('');
  });

  it('names the schedule or the prompt that ran again beside the trigger', () => {
    expect(triggerDetail({ rerun_of: null, schedule: 'Nightly audit' })).toBe('Nightly audit');
    expect(triggerDetail({ rerun_of: { run: 'r1', step: 'a.md', edited: true }, schedule: 'Nightly audit' })).toBe('r1/a.md · edited');
    expect(triggerDetail({ rerun_of: null, schedule: '' })).toBe('');
  });
});
