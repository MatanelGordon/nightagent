import type { HistoryEntry } from './api';
import { relative as sharedRelative } from '../../../lib/format';

const day = 24 * 60 * 60 * 1000;

export function relative(value: string, now = Date.now()) {
  if (!value) return 'Not finished';
  return sharedRelative(value, now);
}

export function removesIn(value: string | null, now = Date.now()) {
  if (!value) return '';
  const days = Math.max(0, Math.ceil((new Date(value).valueOf() - now) / day));
  return days === 0 ? 'goes today' : `goes in ${days} ${days === 1 ? 'day' : 'days'}`;
}

export function bytes(value: number) {
  if (value < 1024) return `${value} B`;
  if (value < 1024 * 1024) return `${(value / 1024).toFixed(value < 10 * 1024 ? 1 : 0)} KB`;
  if (value < 1024 ** 3) return `${(value / 1024 ** 2).toFixed(1)} MB`;
  return `${(value / 1024 ** 3).toFixed(value < 10 * 1024 ** 3 ? 1 : 0)} GB`;
}

export function origin(entry: HistoryEntry) {
  if (entry.rerun_of) return `Rerun of ${entry.rerun_of.run}/${entry.rerun_of.step}${entry.rerun_of.edited ? ' · edited' : ''}`;
  if (entry.schedule) return entry.schedule;
  if (entry.trigger === 'manual') return 'Run now';
  if (entry.trigger === 'immediate') return 'Run immediately';
  if (entry.trigger === 'recurring') return 'Recurring prompt';
  if (entry.trigger === 'rerun') return 'Run again';
  return 'Nightly';
}

