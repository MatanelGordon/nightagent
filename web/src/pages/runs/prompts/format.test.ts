import { describe, expect, it } from 'vitest';
import { relative } from '../../../lib/format';
import { origin, removesIn } from './format';

describe('prompt history formatting', () => {
  it('keeps completion relative and explains when a copy goes', () => {
    const finished = '2026-12-22T21:04:00Z';
    const removal = '2026-12-29T21:04:00Z';

    expect(relative(finished, Date.parse('2026-12-23T21:04:00Z'))).toBe('1 day ago');
    expect(removesIn(removal, Date.parse('2026-12-23T21:04:00Z'))).toBe('goes in 6 days');
    expect(removesIn('2026-12-23T21:04:00Z', Date.parse('2026-12-23T21:04:00Z'))).toBe('goes today');
  });

  it('keeps empty values explicit', () => {
    expect(relative('')).toBe('');
    expect(removesIn(null)).toBe('');
  });

  it('calls an immediate prompt run Run now', () => {
    expect(origin({ trigger: 'immediate', rerun_of: null, schedule: '' } as never)).toBe('Run now');
  });
});
