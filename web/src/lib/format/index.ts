type TimeValue = string | number | Date | null | undefined;
type Zoned = { timeZone?: string };

function dateFor(value: TimeValue): Date | null {
  if (value === null || value === undefined || value === '') return null;
  if (typeof value === 'string' && value.startsWith('0001-')) return null;
  const date = value instanceof Date ? value : new Date(value);
  return Number.isNaN(date.valueOf()) ? null : date;
}

export function duration(milliseconds: number): string {
  const safe = Math.max(0, milliseconds);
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
    return remaining ? `${minutes} min ${remaining} s` : `${minutes} min`;
  }
  const hours = Math.floor(minutes / 60);
  const remaining = minutes % 60;
  return remaining ? `${hours} h ${remaining} min` : `${hours} h`;
}

export function elapsed(start?: string, finish?: string, now = Date.now()): string {
  const started = dateFor(start);
  if (!started || start?.startsWith('0001-')) return '—';
  const finished = dateFor(finish);
  const end = finished && !finish?.startsWith('0001-') ? finished.valueOf() : now;
  return duration(end - started.valueOf());
}

export function clock(value: TimeValue, options: { seconds?: boolean } = {}): string {
  const date = dateFor(value);
  if (!date) return '—';
  return new Intl.DateTimeFormat(undefined, {
    hour: '2-digit', minute: '2-digit', ...(options.seconds ? { second: '2-digit' as const } : {})
  }).format(date);
}

function zoned(date: Date, options: Intl.DateTimeFormatOptions, timeZone?: string): string {
  try {
    return new Intl.DateTimeFormat(undefined, { ...options, timeZone }).format(date);
  } catch {
    return new Intl.DateTimeFormat(undefined, options).format(date);
  }
}

export function instant(value: TimeValue, options: Zoned = {}): string {
  const date = dateFor(value);
  if (!date) return '—';
  return zoned(date, {
    day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit'
  }, options.timeZone);
}

export function nightly(value?: TimeValue, options: Zoned = {}): string {
  const date = dateFor(value);
  if (!date) return '';
  return zoned(date, {
    weekday: 'short', day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit'
  }, options.timeZone);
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
  return new Intl.RelativeTimeFormat(undefined, { numeric: 'always' }).format(Math.round(delta / divisor), unit);
}

export const formatClock = clock;
export const formatInstant = instant;
