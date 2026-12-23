import type { HistoryEntry } from './api';

const day = 24 * 60 * 60 * 1000;

export function relative(value: string, now = Date.now()) {
  if (!value) return 'Not finished';
  const delta = new Date(value).valueOf() - now;
  const amount = Math.round(delta / day);
  if (Math.abs(amount) >= 1) return new Intl.RelativeTimeFormat(undefined, { numeric: 'auto' }).format(amount, 'day');
  const hours = Math.round(delta / (60 * 60 * 1000));
  if (Math.abs(hours) >= 1) return new Intl.RelativeTimeFormat(undefined, { numeric: 'auto' }).format(hours, 'hour');
  return new Intl.RelativeTimeFormat(undefined, { numeric: 'auto' }).format(Math.round(delta / 60_000), 'minute');
}

export function removesIn(value: string | null, now = Date.now()) {
  if (!value) return '';
  const days = Math.max(0, Math.ceil((new Date(value).valueOf() - now) / day));
  return days === 0 ? 'goes today' : `goes in ${days} d`;
}

export function bytes(value: number) {
  if (value < 1024) return `${value} B`;
  if (value < 1024 * 1024) return `${(value / 1024).toFixed(value < 10 * 1024 ? 1 : 0)} KB`;
  return `${(value / (1024 * 1024)).toFixed(1)} MB`;
}

export function origin(entry: HistoryEntry) {
  if (entry.rerun_of) return `Rerun of ${entry.rerun_of.run}/${entry.rerun_of.step}${entry.rerun_of.edited ? ' · edited' : ''}`;
  if (entry.schedule) return entry.schedule;
  if (entry.trigger === 'manual') return 'Run now';
  if (entry.trigger === 'recurring') return 'Recurring prompt';
  if (entry.trigger === 'rerun') return 'Run again';
  return 'Nightly';
}

