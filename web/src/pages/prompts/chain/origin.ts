import { sourceLabel, storedSource, type QueueEntry } from '../../../lib/queue';
import type { Source } from '../../../lib/sources';

// origin says where a prompt of the chain came from.
export function origin(entry: QueueEntry, all: Source[]) {
  if ((all.length || entry.detached) && entry.from === 'source') return sourceLabel(storedSource(entry.source), all, entry.detached);
  if (entry.from === 'history' && entry.rerun_of) {
    const from = entry.source && (all.length || entry.detached) ? ` · from ${sourceLabel(storedSource(entry.source), all, entry.detached)}` : '';
    return `History · ${entry.rerun_of.run}/${entry.rerun_of.step}${from}`;
  }
  if (entry.from === 'run') return entry.went_on ? `Went on from run ${entry.went_on.run}` : 'Went on from a run';
  if (entry.from === 'source') return entry.source ? `Source ${entry.source}` : 'Inbox';
  if (entry.from === 'upload') return 'Uploaded';
  if (entry.from === 'upgrade') return 'Imported on upgrade';
  return 'Imported';
}

// originChip is the origin only where a person needs to tell it apart on the chain: History, a run the prompt
// went on from, and its source where there are several. An uploaded prompt has none, and neither has one from the
// Inbox while that is the only source.
export function originChip(entry: QueueEntry, all: Source[]) {
  if (entry.from === 'run') return 'Went on';
  const apart = entry.from === 'history' || entry.from === 'source' && (all.length > 0 || !!entry.detached);
  return apart ? origin(entry, all) : undefined;
}
