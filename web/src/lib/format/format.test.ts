import { afterEach, describe, expect, it, vi } from 'vitest';
import { clock, duration, elapsed, formatClock, formatInstant, instant, nightly, plural, relative, useTimeZone } from './index';

const NativeDateTimeFormat = Intl.DateTimeFormat;

function useBrowserLanguage(language: string) {
  vi.spyOn(Intl, 'DateTimeFormat').mockImplementation(class extends NativeDateTimeFormat {
    constructor(locales?: Intl.LocalesArgument, options?: Intl.DateTimeFormatOptions) {
      super(locales ?? language, options);
    }
  });
}

afterEach(() => { vi.restoreAllMocks(); vi.resetModules(); useTimeZone(''); });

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

  it.each(['en-US', 'de-DE'])('uses one 24-hour, day-first format in a %s browser', async (language) => {
    vi.resetModules();
    useBrowserLanguage(language);
    const { clock, formatClock, formatInstant, instant, nightly } = await import('./index');
    const value = new Date(2026, 11, 24, 16, 2, 5);

    expect(clock(value)).toBe('16:02');
    expect(clock(value, { seconds: true })).toBe('16:02:05');
    expect(instant(value)).toBe('24 Dec 16:02');
    expect(nightly(value)).toBe('Thu 24 Dec 16:02');
    expect(instant(new Date(2026, 8, 7, 6, 5))).toBe('7 Sep 06:05');
    expect(formatClock(value)).toBe(clock(value));
    expect(formatInstant(value)).toBe(instant(value));
  });

  it.each(['en-US', 'de-DE'])('shows midnight as 00:00 in a %s browser', async (language) => {
    vi.resetModules();
    useBrowserLanguage(language);
    const { clock, instant, nightly } = await import('./index');
    const midnight = new Date(2026, 11, 24, 0, 0, 5);

    expect(clock(midnight)).toBe('00:00');
    expect(clock(midnight, { seconds: true })).toBe('00:00:05');
    expect(instant(midnight)).toBe('24 Dec 00:00');
    expect(nightly(midnight)).toBe('Thu 24 Dec 00:00');
  });

  it('keeps empty and invalid instant values safe', () => {
    expect(nightly()).toBe('');
    expect(instant('not-a-time')).toBe('—');
  });

  it('formats instants in a requested time zone and falls back for an unknown zone', () => {
    const value = '2026-12-28T02:00:00Z';
    const timeZone = 'Asia/Tokyo';

    expect(instant(value, { timeZone })).toBe('28 Dec 11:00');
    expect(nightly(value, { timeZone })).toBe('Mon 28 Dec 11:00');
    expect(instant(value, { timeZone: 'Unknown/Zone' })).toBe(instant(value));
    expect(nightly(value, { timeZone: 'Unknown/Zone' })).toBe(nightly(value));
  });

  it("shows every time in the zone of NightAgent's settings unless a caller names another", () => {
    const value = '2026-12-28T02:00:05Z';
    const browser = instant(value);
    useTimeZone('Asia/Tokyo');

    expect(instant(value)).toBe('28 Dec 11:00');
    expect(clock(value, { seconds: true })).toBe('11:00:05');
    expect(nightly(value)).toBe('Mon 28 Dec 11:00');
    expect(instant(value, { timeZone: 'UTC' })).toBe('28 Dec 02:00');
    expect(instant(value, { timeZone: '' })).toBe('28 Dec 11:00');
    useTimeZone(undefined);
    expect(instant(value)).toBe(browser);
  });

  it('builds one formatter for 1,000 values in one zone', async () => {
    vi.resetModules();
    const format = vi.spyOn(Intl, 'DateTimeFormat');
    const { dateTimeParts } = await import('./index');

    for (let value = 0; value < 1_000; value++) dateTimeParts(value, { timeZone: 'UTC' });

    expect(format).toHaveBeenCalledOnce();
  });

  it('reuses the browser-zone formatter until the browser zone changes', async () => {
    vi.resetModules();
    const format = vi.spyOn(Intl, 'DateTimeFormat');
    const localZone = vi.spyOn(Date.prototype, 'toString').mockReturnValue('browser-zone-one');
    const { dateTimeParts } = await import('./index');

    dateTimeParts(0);
    dateTimeParts(1);
    localZone.mockReturnValue('browser-zone-two');
    dateTimeParts(2);

    expect(format).toHaveBeenCalledTimes(2);
  });

  it('remembers the browser fallback for an invalid zone', async () => {
    vi.resetModules();
    const format = vi.spyOn(Intl, 'DateTimeFormat');
    const { dateTimeParts } = await import('./index');

    for (let value = 0; value < 1_000; value++) dateTimeParts(value, { timeZone: 'Unknown/Zone' });

    expect(format).toHaveBeenCalledTimes(2);
  });

  it('describes past and future times relative to a fixed instant', () => {
    const now = Date.parse('2026-12-24T12:00:00Z');

    expect(relative('2026-12-21T12:00:00Z', now)).toBe('3 days ago');
    expect(relative('2026-12-24T17:00:00Z', now)).toBe('in 5 hours');
    expect(relative('', now)).toBe('');
  });

  it('counts one thing in the singular and any other number in the plural', () => {
    expect([0, 1, 2].map((count) => plural(count, 'report'))).toEqual(['0 reports', '1 report', '2 reports']);
    expect([1, 2].map((count) => plural(count, 'retry', 'retries'))).toEqual(['1 retry', '2 retries']);
    expect(plural(1234567, 'byte')).toBe('1,234,567 bytes');
  });
});
