import { describe, expect, it } from 'vitest';
import type { LogRange } from '../engine';
import { rangeFromAddress, sameAddressRange } from './address';

const NOW = Date.parse('2026-12-24T12:00:00Z');
const quarter = (to: number | null): LogRange => ({
  from: (to ?? NOW) - 15 * 60_000, to, app: true, ui: true, allSteps: true, steps: [], preset: 'quarter', zone: 'UTC'
});

describe('Activity address ranges', () => {
  it('keeps the loaded rows of a relative range that was read a moment ago', () => {
    const wanted = rangeFromAddress({ range: 'quarter' }, 'UTC', undefined, NOW) as LogRange;

    expect(sameAddressRange(quarter(NOW - 30_000), wanted)).toBe(true);
  });

  it('reads a relative range again when the loaded rows end long before now', () => {
    const wanted = rangeFromAddress({ range: 'quarter' }, 'UTC', undefined, NOW) as LogRange;

    expect(sameAddressRange(quarter(NOW - 2 * 3_600_000), wanted)).toBe(false);
  });

  it('keeps a week for a visit of two minutes to another page and reads it again after ten', () => {
    const week = (to: number): LogRange => ({ ...quarter(to), from: to - 7 * 86_400_000, preset: 'week' });
    const wanted = rangeFromAddress({ range: 'week' }, 'UTC', undefined, NOW) as LogRange;

    expect(sameAddressRange(week(NOW - 2 * 60_000), wanted)).toBe(true);
    expect(sameAddressRange(week(NOW - 10 * 60_000), wanted)).toBe(false);
  });

  it('keeps a relative range that has no end', () => {
    const wanted = rangeFromAddress({ range: 'quarter' }, 'UTC', undefined, NOW) as LogRange;

    expect(sameAddressRange(quarter(null), wanted)).toBe(true);
  });
});
