import { describe, expect, it } from 'vitest';
import type { LogRange } from '../engine';
import { rangeFromAddress, renewedRange, sameAddressRange, staleAfterAway } from './address';

const NOW = Date.parse('2026-12-24T12:00:00Z');
const quarter = (to: number | null): LogRange => ({
  from: (to ?? NOW) - 15 * 60_000, to, app: true, ui: true, allSteps: true, steps: [], preset: 'quarter', zone: 'UTC'
});

const week = (to: number | null): LogRange => ({ ...quarter(to), from: (to ?? NOW) - 7 * 86_400_000, preset: 'week' });

describe('Activity address ranges', () => {
  it('takes a relative range for the same address whatever its moments', () => {
    const wanted = rangeFromAddress({ range: 'quarter' }, 'UTC', undefined, NOW) as LogRange;

    expect(sameAddressRange(quarter(NOW - 30_000), wanted)).toBe(true);
    expect(sameAddressRange(quarter(NOW - 2 * 3_600_000), wanted)).toBe(true);
    expect(sameAddressRange(quarter(null), wanted)).toBe(true);
    expect(sameAddressRange({ ...quarter(NOW), ui: false }, wanted)).toBe(false);
    expect(sameAddressRange(week(NOW), wanted)).toBe(false);
  });

  it('takes a custom range for the same address only with the same moments', () => {
    const custom = (from: number, to: number | null): LogRange => ({ ...quarter(to), from, preset: 'custom' });

    expect(sameAddressRange(custom(NOW - 1000, NOW), custom(NOW - 1000, NOW))).toBe(true);
    expect(sameAddressRange(custom(NOW - 1000, NOW), custom(NOW - 1000, null))).toBe(false);
    expect(sameAddressRange(custom(NOW - 2000, NOW), custom(NOW - 1000, NOW))).toBe(false);
  });
});

describe('Rows of a relative range after time away', () => {
  it('keeps them for a short time away and reads them again after a long one', () => {
    expect(staleAfterAway(quarter(NOW - 30_000), NOW - 30_000, NOW)).toBe(false);
    expect(staleAfterAway(quarter(NOW - 2 * 3_600_000), NOW - 2 * 3_600_000, NOW)).toBe(true);
  });

  it('allows a tenth of the range, at least one minute and at most five', () => {
    expect(staleAfterAway(quarter(NOW), NOW - 90_000, NOW)).toBe(false);
    expect(staleAfterAway(quarter(NOW), NOW - 91_000, NOW)).toBe(true);
    expect(staleAfterAway(week(NOW), NOW - 5 * 60_000, NOW)).toBe(false);
    expect(staleAfterAway(week(NOW), NOW - 5 * 60_000 - 1, NOW)).toBe(true);
  });

  it('measures the time away, not the age of the rows: a short visit after a long read keeps them', () => {
    expect(staleAfterAway(quarter(NOW - 2 * 3_600_000), NOW - 10_000, NOW)).toBe(false);
  });

  it('reads a range that was followed again like any other: it has no end, but the page was left', () => {
    expect(staleAfterAway(quarter(null), NOW - 2 * 3_600_000, NOW)).toBe(true);
    expect(staleAfterAway(quarter(null), NOW - 30_000, NOW)).toBe(false);
  });

  it('keeps the rows when the page was not left, for a custom range and for a range with step sessions', () => {
    expect(staleAfterAway(quarter(NOW - 2 * 3_600_000), undefined, NOW)).toBe(false);
    expect(staleAfterAway({ ...quarter(NOW), preset: 'custom' }, NOW - 2 * 3_600_000, NOW)).toBe(false);
    expect(staleAfterAway({ ...quarter(NOW), preset: 'run' }, NOW - 2 * 3_600_000, NOW)).toBe(false);
    expect(staleAfterAway({ ...quarter(NOW), steps: ['r1/test.md'] }, NOW - 2 * 3_600_000, NOW)).toBe(false);
    expect(staleAfterAway(null, NOW - 2 * 3_600_000, NOW)).toBe(false);
  });

  it('renews a relative range to end now with the same sources', () => {
    expect(renewedRange({ ...quarter(null), ui: false }, NOW)).toEqual({ ...quarter(NOW), ui: false });
  });
});
