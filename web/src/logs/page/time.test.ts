import { afterEach, describe, expect, it, vi } from 'vitest';

const NativeDateTimeFormat = Intl.DateTimeFormat;

function useBrowserLanguage(language: string) {
  vi.spyOn(Intl, 'DateTimeFormat').mockImplementation(class extends NativeDateTimeFormat {
    constructor(locales?: Intl.LocalesArgument, options?: Intl.DateTimeFormatOptions) {
      super(locales ?? language, options);
    }
  });
}

afterEach(() => { vi.restoreAllMocks(); vi.resetModules(); });

describe('Logs time formatting', () => {
  it.each(['en-US', 'de-DE'])('keeps day-first 24-hour text and milliseconds in a %s browser', async (language) => {
    vi.resetModules();
    useBrowserLanguage(language);
    const { clockTime, shortTime, wallOf } = await import('./time');
    const value = '2026-12-24T16:03:38.893Z';

    expect(shortTime(value, 'UTC')).toBe('24 Dec 16:03 UTC');
    expect(shortTime(value, 'UTC', true)).toBe('24 Dec 16:03:38 UTC');
    expect(clockTime(value, 'UTC')).toBe('16:03:38');
    expect(clockTime(value, 'UTC', true)).toBe('16:03:38.893');
    expect(clockTime(new Date(value), 'UTC', true)).toBe('16:03:38.893');
    expect(wallOf('2026-09-07T06:05:00Z', 'UTC')).toBe('2026-09-07T06:05');
  });

  it.each(['en-US', 'de-DE'])('shows midnight as 00:00 in a %s browser', async (language) => {
    vi.resetModules();
    useBrowserLanguage(language);
    const { clockTime, partsOf, shortTime } = await import('./time');
    const value = '2026-12-24T00:00:05.007Z';

    expect(shortTime(value, 'UTC', true)).toBe('24 Dec 00:00:05 UTC');
    expect(clockTime(value, 'UTC', true)).toBe('00:00:05.007');
    expect(partsOf(value, 'UTC').hour).toBe('00');
  });
});

describe('timeOfWall', () => {
  it.each([
    ['an ordinary time', 'Europe/Berlin', '2026-12-24T17:03', '2026-12-24T16:03:00Z'],
    ['an ordinary time', 'America/New_York', '2026-07-04T08:00', '2026-07-04T12:00:00Z'],
    ['an ordinary time', 'UTC', '2026-09-07T06:05', '2026-09-07T06:05:00Z'],
    ['the first of two times the clock shows', 'Europe/Berlin', '2026-10-25T02:30', '2026-10-25T00:30:00Z'],
    ['the first of two times the clock shows', 'America/New_York', '2026-11-01T01:30', '2026-11-01T05:30:00Z'],
    ['the hour after a skipped time', 'Europe/Berlin', '2026-03-29T02:30', '2026-03-29T01:30:00Z'],
    ['the hour after a skipped time', 'America/New_York', '2026-03-08T02:30', '2026-03-08T07:30:00Z'],
    ['the time before the clocks go back', 'Europe/Berlin', '2026-10-25T01:59', '2026-10-24T23:59:00Z'],
    ['the time after the repeated hour', 'Europe/Berlin', '2026-10-25T03:00', '2026-10-25T02:00:00Z'],
    ['the time after the skipped hour', 'America/New_York', '2026-03-08T03:00', '2026-03-08T07:00:00Z']
  ])('reads %s in %s: %s', async (_name, zone, wall, expected) => {
    const { timeOfWall } = await import('./time');
    expect(new Date(timeOfWall(wall, zone)).toISOString()).toBe(new Date(expected).toISOString());
  });

  it('answers no time for text that is not a clock time', async () => {
    const { timeOfWall } = await import('./time');
    expect(timeOfWall('yesterday', 'UTC')).toBeNaN();
  });
});
