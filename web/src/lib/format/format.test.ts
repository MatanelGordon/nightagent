import { describe, expect, it } from 'vitest';
import { clock, duration, elapsed, formatClock, formatInstant, instant, nightly } from './index';

describe('shared formatting', () => {
  it.each([
    [-1, '0 s'],
    [0, '0 s'],
    [4_000, '4 s'],
    [4_800, '4.8 s'],
    [9_940, '9.9 s'],
    [9_960, '10 s'],
    [48_900, '49 s'],
    [59_400, '59 s'],
    [59_600, '1 min'],
    [72_000, '1 min 12 s'],
    [120_000, '2 min'],
    [3_599_400, '59 min 59 s'],
    [3_599_700, '1 h'],
    [3_840_000, '1 h 4 min'],
    [7_180_000, '2 h'],
    [7_200_000, '2 h']
  ])('formats %d milliseconds as %s', (milliseconds, expected) => {
    expect(duration(milliseconds)).toBe(expected);
  });

  it('formats elapsed time with the shared duration words', () => {
    expect(elapsed('2026-12-21T22:39:02Z', '', Date.parse('2026-12-21T22:40:14Z'))).toBe('1 min 12 s');
    expect(elapsed()).toBe('—');
  });

  it('uses locale time formatting without cutting the result', () => {
    const value = '2026-12-21T22:39:02Z';
    expect(clock(value)).toBe(new Intl.DateTimeFormat(undefined, {
      hour: '2-digit', minute: '2-digit'
    }).format(new Date(value)));
    expect(clock(value, { seconds: true })).toBe(new Intl.DateTimeFormat(undefined, {
      hour: '2-digit', minute: '2-digit', second: '2-digit'
    }).format(new Date(value)));
    expect(formatClock(value)).toBe(clock(value));
  });

  it('formats instants and optional nightly times with their full calendar context', () => {
    const value = '2026-12-21T22:39:02Z';
    expect(instant(value)).toBe(new Intl.DateTimeFormat(undefined, {
      day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit'
    }).format(new Date(value)));
    expect(nightly(value)).toBe(new Intl.DateTimeFormat(undefined, {
      weekday: 'short', day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit'
    }).format(new Date(value)));
    expect(formatInstant(value)).toBe(instant(value));
    expect(nightly()).toBe('');
    expect(instant('not-a-time')).toBe('—');
  });
});
