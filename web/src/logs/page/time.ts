import type { TimeValue } from '../engine';
import { clock, dateTimeParts, instant } from '../../lib/format';

const DAY = 86_400_000;

export function partsOf(value: TimeValue, zone: string): Record<string, string> {
  return dateTimeParts(value, { timeZone: zone }) ?? {};
}

export function wallOf(value: TimeValue, zone: string): string {
  if (value === null || value === undefined || value === '') return '';
  const part = partsOf(value, zone);
  return `${part.year}-${part.month}-${part.day}T${part.hour}:${part.minute}`;
}

export function timeOfWall(text: string, zone: string): number {
  const match = /^(\d{4})-(\d\d)-(\d\d)T(\d\d):(\d\d)(?::(\d\d))?$/.exec(text);
  if (!match) return Number.NaN;
  const utc = Date.UTC(+match[1], +match[2] - 1, +match[3], +match[4], +match[5], +(match[6] || 0));
  const offset = (at: number) => {
    const part = partsOf(at, zone);
    return Date.UTC(+part.year, +part.month - 1, +part.day, +part.hour, +part.minute, +part.second) - Math.floor(at / 1000) * 1000;
  };
  // The zone's offsets a day before and a day after give every instant this clock time can be.
  const candidates = [...new Set([offset(utc - DAY), offset(utc + DAY)])].map((shift) => utc - shift);
  const shown = candidates.filter((at) => utc - at === offset(at));
  // A time the clock shows twice is the first one, as the server and the schedule read it.
  // A time the clock skips is read with the offset of before the change: 02:30 becomes 03:30.
  return shown.length ? Math.min(...shown) : Math.max(...candidates);
}

export function shortTime(value: TimeValue, zone: string, seconds = false): string {
  return instant(value, { timeZone: zone, seconds });
}

export function clockTime(value: TimeValue, zone: string, milliseconds = false): string {
  return clock(value, { timeZone: zone, seconds: true, milliseconds, abbreviation: false });
}

export function availableZones(): string[] {
  const supported = (Intl as typeof Intl & { supportedValuesOf?: (key: 'timeZone') => string[] }).supportedValuesOf?.('timeZone') ?? [];
  return [...new Set(['UTC', Intl.DateTimeFormat().resolvedOptions().timeZone, ...supported])].filter(Boolean).sort();
}
