import cases from '../../../../testdata/display-format.json';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { bytes, cost, clock, displayZone, duration, elapsed, formatClock, formatInstant, instant, nightly, plural, relative } from './index';

const NativeDateTimeFormat = Intl.DateTimeFormat;
const zoneName = (value: Date) => new NativeDateTimeFormat('en-US', { timeZoneName: 'short' }).formatToParts(value).find(part => part.type === 'timeZoneName')!.value;

function useBrowserLanguage(language: string) {
  vi.spyOn(Intl, 'DateTimeFormat').mockImplementation(class extends NativeDateTimeFormat {
    constructor(locales?: Intl.LocalesArgument, options?: Intl.DateTimeFormatOptions) {
      super(locales ?? language, options);
    }
  });
}

afterEach(() => { vi.restoreAllMocks(); vi.resetModules(); displayZone.set(undefined); });

describe('shared formatting', () => {
  it.each(cases.durations)('formats $ms milliseconds as $want', ({ ms, want }) => {
    expect(duration(ms)).toBe(want);
  });

  it.each(cases.costs)('formats USD $usd as $want', ({ usd, want }) => {
    expect(cost(usd)).toBe(want);
  });

  it('formats byte sizes consistently', () => {
    expect(bytes(512)).toBe('512 B');
    expect(bytes(1536)).toBe('1.5 KB');
    expect(bytes(1048576)).toBe('1.0 MB');
  });

  it('formats elapsed time with the shared duration words', () => {
    expect(elapsed('2026-12-21T22:39:02Z', '', Date.parse('2026-12-21T22:40:14Z'))).toBe('1 m 12 s');
    expect(elapsed()).toBe('—');
  });

  it.each(['en-US', 'de-DE'])('uses one 24-hour, day-first format in a %s browser', async (language) => {
    vi.resetModules();
    useBrowserLanguage(language);
    const { clock, formatClock, formatInstant, instant, nightly } = await import('./index');
    const value = new Date(2026, 11, 24, 16, 2, 5);

    expect(clock(value)).toBe(`16:02 ${zoneName(value)}`);
    expect(clock(value, { seconds: true })).toBe(`16:02:05 ${zoneName(value)}`);
    expect(instant(value)).toBe(`24 Dec 16:02 ${zoneName(value)}`);
    expect(nightly(value)).toBe(`Thu 24 Dec 16:02 ${zoneName(value)}`);
    expect(instant(new Date(2026, 8, 7, 6, 5))).toBe(`7 Sep 06:05 ${zoneName(new Date(2026, 8, 7, 6, 5))}`);
    expect(formatClock(value)).toBe(clock(value));
    expect(formatInstant(value)).toBe(instant(value));
  });

  it.each(['en-US', 'de-DE'])('shows midnight as 00:00 in a %s browser', async (language) => {
    vi.resetModules();
    useBrowserLanguage(language);
    const { clock, instant, nightly } = await import('./index');
    const midnight = new Date(2026, 11, 24, 0, 0, 5);

    expect(clock(midnight)).toBe(`00:00 ${zoneName(midnight)}`);
    expect(clock(midnight, { seconds: true })).toBe(`00:00:05 ${zoneName(midnight)}`);
    expect(instant(midnight)).toBe(`24 Dec 00:00 ${zoneName(midnight)}`);
    expect(nightly(midnight)).toBe(`Thu 24 Dec 00:00 ${zoneName(midnight)}`);
  });

  it('keeps empty and invalid instant values safe', () => {
    expect(nightly()).toBe('');
    expect(instant('not-a-time')).toBe('—');
  });

  it('formats instants in a requested time zone and falls back for an unknown zone', () => {
    const value = '2026-12-28T02:00:00Z';
    const timeZone = 'Asia/Tokyo';

    expect(instant(value, { timeZone })).toBe('28 Dec 11:00 GMT+9');
    expect(nightly(value, { timeZone })).toBe('Mon 28 Dec 11:00 GMT+9');
    expect(instant(value, { timeZone: 'Unknown/Zone' })).toBe(instant(value));
    expect(nightly(value, { timeZone: 'Unknown/Zone' })).toBe(nightly(value));
  });

  it("shows every time in the zone of NightAgent's settings unless a caller names another", () => {
    const value = '2026-12-28T02:00:05Z';
    const browser = instant(value);
    displayZone.set('Asia/Tokyo');

    expect(instant(value)).toBe('28 Dec 11:00 GMT+9');
    expect(clock(value, { seconds: true })).toBe('11:00:05 GMT+9');
    expect(nightly(value)).toBe('Mon 28 Dec 11:00 GMT+9');
    expect(instant(value, { timeZone: 'UTC' })).toBe('28 Dec 02:00 UTC');
    expect(instant(value, { timeZone: '' })).toBe('28 Dec 11:00 GMT+9');
    displayZone.set(undefined);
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

  it('says just now for a time under ten seconds away, also when the clock of the service is ahead', () => {
    const now = Date.parse('2026-12-24T12:00:00Z');
    expect([-9_999, 0, 2_000, 9_999].map((delta) => relative(now + delta, now))).toEqual(Array(4).fill('just now'));
    expect(relative(now - 10_000, now)).toBe('10 seconds ago');
    expect(relative(now + 10_000, now)).toBe('in 10 seconds');
  });

  it('prints at most four digits of a size', () => {
    const mb = 1024 ** 2;
    expect(bytes(999.94 * mb)).toBe('999.9 MB');
    expect(bytes(1000 * mb)).toBe('1000 MB');
    expect(bytes(1023.5 * mb)).toBe('1024 MB');
    expect(bytes(1000 * 1024)).toBe('1000 KB');
  });

  it('counts one thing in the singular and any other number in the plural', () => {
    expect([0, 1, 2].map((count) => plural(count, 'report'))).toEqual(['0 reports', '1 report', '2 reports']);
    expect([1, 2].map((count) => plural(count, 'retry', 'retries'))).toEqual(['1 retry', '2 retries']);
    expect(plural(1234567, 'byte')).toBe('1,234,567 bytes');
  });
});
