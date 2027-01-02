import { plural } from '../../../lib/format';
import { scheduleOf } from '../../../lib/runs/trigger';
import type { HistoryEntry } from './api';

const day = 24 * 60 * 60 * 1000;

export function removesIn(value: string | null, now = Date.now()) {
  if (!value) return '';
  const days = Math.max(0, Math.ceil((new Date(value).valueOf() - now) / day));
  return days === 0 ? 'Deleted today' : `Deleted in ${plural(days, 'day')}`;
}

// What the trigger of a prompt needs beside its word: the schedule, or the prompt that ran again.
export function triggerDetail(entry: Pick<HistoryEntry, 'rerun_of' | 'schedule'>) {
  if (entry.rerun_of) return `${entry.rerun_of.run}/${entry.rerun_of.step}${entry.rerun_of.edited ? ' · edited' : ''}`;
  return scheduleOf(entry);
}
