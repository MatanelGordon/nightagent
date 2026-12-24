type TimeValue = string | number | Date | null | undefined;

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

export function instant(value: TimeValue, options: Intl.DateTimeFormatOptions = {}): string {
  const date = dateFor(value);
  if (!date) return '—';
  return new Intl.DateTimeFormat(undefined, {
    day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit', ...options
  }).format(date);
}

export function nightly(value?: TimeValue): string {
  const date = dateFor(value);
  if (!date) return '';
  return new Intl.DateTimeFormat(undefined, {
    weekday: 'short', day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit'
  }).format(date);
}

export const formatClock = clock;
export const formatInstant = instant;
