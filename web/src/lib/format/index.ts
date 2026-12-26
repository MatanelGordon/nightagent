import { get, writable } from 'svelte/store';

export const displayZone = writable<string | undefined>(undefined);

type TimeValue = string | number | Date | null | undefined;
type Zoned = { timeZone?: string };
type DateTimeParts = Record<string, string>;

const DATE_TIME_OPTIONS: Intl.DateTimeFormatOptions = {
  weekday: 'short', year: 'numeric', month: 'short', day: '2-digit',
  hour: '2-digit', minute: '2-digit', second: '2-digit', hourCycle: 'h23', timeZoneName: 'short'
};
const MONTH_NUMBER: Record<string, string> = {
  Jan: '01', Feb: '02', Mar: '03', Apr: '04', May: '05', Jun: '06',
  Jul: '07', Aug: '08', Sep: '09', Oct: '10', Nov: '11', Dec: '12'
};
const DATE_TIME_FORMATS = new Map<string, Intl.DateTimeFormat>();
const INVALID_TIME_ZONES = new Set<string>();
let serviceTimeZone = '';

// Every time is shown in the zone of NightAgent's settings, as its reports show it. The status brings the zone
// (see readStatus); until then, and when a caller names no other zone, the browser's zone is used.
export function useTimeZone(zone: string | undefined) {
  serviceTimeZone = zone ?? '';
}

function dateFor(value: TimeValue): Date | null {
  if (value === null || value === undefined || value === '') return null;
  if (typeof value === 'string' && value.startsWith('0001-')) return null;
  const date = value instanceof Date ? value : new Date(value);
  return Number.isNaN(date.valueOf()) ? null : date;
}

export function duration(milliseconds: number): string {
  const safe = Math.max(0, milliseconds);
  const whole = Math.round(safe);
  if (whole > 0 && whole < 1000) return `${whole} ms`;
  const precision = safe < 10_000 ? 100 : safe < 3_600_000 ? 1000 : 60_000;
  const rounded = Math.round(safe / precision) * precision;
  if (rounded < 10_000) {
    const seconds = rounded / 1000;
    return `${Number.isInteger(seconds) ? seconds.toFixed(0) : seconds.toFixed(1)} s`;
  }
  const seconds = Math.floor(rounded / 1000);
  if (seconds < 60) return `${seconds} s`;
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) {
    const remaining = seconds % 60;
    return remaining ? `${minutes} m ${remaining} s` : `${minutes} m`;
  }
  const hours = Math.floor(minutes / 60);
  const remaining = minutes % 60;
  return remaining ? `${hours} h ${String(remaining).padStart(2, '0')} m` : `${hours} h`;
}

export function elapsed(start?: string, finish?: string, now = Date.now()): string {
  const started = dateFor(start);
  if (!started || start?.startsWith('0001-')) return '—';
  const finished = dateFor(finish);
  const end = finished && !finish?.startsWith('0001-') ? finished.valueOf() : now;
  return duration(end - started.valueOf());
}

export function clock(value: TimeValue, options: Zoned & { seconds?: boolean; milliseconds?: boolean; abbreviation?: boolean } = {}): string {
  const parts = dateTimeParts(value, options);
  if (!parts) return '—';
  return `${parts.hour}:${parts.minute}${options.seconds || options.milliseconds ? `:${parts.second}` : ''}${options.milliseconds ? `.${String(dateFor(value)!.getMilliseconds()).padStart(3, '0')}` : ''}${options.abbreviation === false ? '' : ` ${parts.timeZoneName}`}`;
}

function browserFormatter(): Intl.DateTimeFormat {
  const key = `browser:${new Date(0).toString()}`;
  let formatter = DATE_TIME_FORMATS.get(key);
  if (!formatter) {
    formatter = new Intl.DateTimeFormat('en-US', DATE_TIME_OPTIONS);
    DATE_TIME_FORMATS.set(key, formatter);
  }
  return formatter;
}

function formatterFor(named?: string): Intl.DateTimeFormat {
  const timeZone = named || serviceTimeZone;
  if (!timeZone || INVALID_TIME_ZONES.has(timeZone)) return browserFormatter();
  const key = `zone:${timeZone}`;
  const cached = DATE_TIME_FORMATS.get(key);
  if (cached) return cached;
  try {
    const formatter = new Intl.DateTimeFormat('en-US', { ...DATE_TIME_OPTIONS, timeZone });
    DATE_TIME_FORMATS.set(key, formatter);
    return formatter;
  } catch {
    INVALID_TIME_ZONES.add(timeZone);
    return browserFormatter();
  }
}

function partsFor(date: Date, timeZone?: string): DateTimeParts {
  const parts = Object.fromEntries(formatterFor(timeZone)
    .formatToParts(date).map(({ type, value }) => [type, value]));
  return { ...parts, monthName: parts.month, month: MONTH_NUMBER[parts.month] };
}

export function dateTimeParts(value: TimeValue, options: Zoned = {}): DateTimeParts | null {
  const date = dateFor(value);
  return date ? partsFor(date, options.timeZone || get(displayZone)) : null;
}

export function instant(value: TimeValue, options: Zoned & { seconds?: boolean; milliseconds?: boolean } = {}): string {
  const parts = dateTimeParts(value, options);
  return parts ? `${Number(parts.day)} ${parts.monthName} ${clock(value, options)}` : '—';
}

export function nightly(value?: TimeValue, options: Zoned = {}): string {
  const parts = dateTimeParts(value, options);
  return parts ? `${parts.weekday} ${instant(value, options)}` : '';
}

// near is a time close to now: the clock on the same day, with the day on another.
export function near(value?: TimeValue, options: Zoned = {}, now: TimeValue = Date.now()): string {
  const parts = dateTimeParts(value, options);
  const today = dateTimeParts(now, options);
  if (!parts) return '';
  const sameDay = today && ['day', 'month', 'year'].every((part) => parts[part] === today[part]);
  return sameDay ? clock(value, options) : nightly(value, options);
}

export function relative(value: TimeValue, now = Date.now()): string {
  const date = dateFor(value);
  if (!date) return '';
  const delta = date.valueOf() - now;
  const absolute = Math.abs(delta);
  const [divisor, unit] = absolute >= 86_400_000
    ? [86_400_000, 'day' as const]
    : absolute >= 3_600_000
      ? [3_600_000, 'hour' as const]
      : absolute >= 60_000
        ? [60_000, 'minute' as const]
        : [1000, 'second' as const];
  return new Intl.RelativeTimeFormat('en', { numeric: 'always' }).format(Math.round(delta / divisor), unit);
}

export function plural(count: number, one: string, many = `${one}s`): string {
  return `${count.toLocaleString('en-US')} ${count === 1 ? one : many}`;
}

export const formatClock = clock;
export const formatInstant = instant;

export function cost(usd: number): string {
  if (usd === 0) return '0';
  return new Intl.NumberFormat('en-US', { maximumSignificantDigits: 4, useGrouping: false }).format(usd);
}

export function bytes(value: number): string {
  if (value < 1024) return `${value} B`;
  if (value < 1024 ** 2) return `${(value / 1024).toFixed(value < 10 * 1024 ? 1 : 0)} KB`;
  if (value < 1024 ** 3) return `${(value / 1024 ** 2).toFixed(1)} MB`;
  return `${(value / 1024 ** 3).toFixed(value < 10 * 1024 ** 3 ? 1 : 0)} GB`;
}
