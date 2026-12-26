import { sourceLabel, storedSource, type QueueEntry } from '../../../lib/queue';
import type { Source } from '../../../lib/sources';

// origin says where a prompt of the chain came from.
export function origin(entry: QueueEntry, all: Source[]) {
  if ((all.length || entry.detached) && entry.from === 'source') return sourceLabel(storedSource(entry.source), all, entry.detached);
  if (entry.from === 'history' && entry.rerun_of) {
    const from = entry.source && (all.length || entry.detached) ? ` · from ${sourceLabel(storedSource(entry.source), all, entry.detached)}` : '';
    return `History · ${entry.rerun_of.run}/${entry.rerun_of.step}${from}`;
  }
  if (entry.from === 'source') return entry.source ? `Source ${entry.source}` : 'Inbox';
  if (entry.from === 'upload') return 'Uploaded';
  if (entry.from === 'upgrade') return 'Imported on upgrade';
  return 'Imported';
}
