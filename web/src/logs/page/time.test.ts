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
