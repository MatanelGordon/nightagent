<script lang="ts">
  import { answerPlace, sourceLabel, storedSource, type QueueEntry } from '../../../lib/queue';
  import type { StartState } from '../../../lib/runs';
  import type { RunState } from '../../../lib/runs/nightly';
  import { openRun } from '../../../lib/runs/open';
  import RunNow from '../../../lib/runs/RunNow.svelte';
  import type { Source } from '../../../lib/sources';
  import { origin } from './origin';
  import RunStateText from './RunStateText.svelte';

  export let entry: QueueEntry;
  export let sources: Source[];
  export let state: RunState;
  export let start: StartState | undefined;
  // queued is how many prompts Run now starts: it always takes the whole queue.
  export let queued: number;
  export let onopen: () => void;
</script>

<li class="panel min-w-0 p-3">
  <div class="flex items-center gap-2"><span class="font-mono text-[11px] text-faint">{entry.label}</span><span class="min-w-0 flex-1 truncate font-mono text-[13px]">{entry.name}</span>{#if (entry.after?.length ?? 0) > 1}<span class="text-[11px] text-accent">join</span>{/if}</div>
  <p class="mt-1 truncate text-[12px] text-muted">{entry.title || 'No first line'}</p>
  <p class="mt-1 text-[12px] text-muted"><RunStateText {state} /></p>
  {#if state.reason}<div class="mt-2 flex flex-wrap items-center gap-2 max-tab:[&_.btn]:min-h-11"><RunNow state={start} variant="outline" name={queued > 1 ? `Run now: starts all ${queued} queued prompts` : ''} onstarted={openRun} /><a class="btn" href="#settings">Open schedule</a></div>{/if}
  <div class="mt-2 flex items-center justify-between gap-2"><span class="min-w-0 break-words text-[11px] text-faint">{origin(entry, sources)}{#if sources.length || entry.detached}{#if entry.from === 'history' && entry.source}<span> · from {sourceLabel(storedSource(entry.source), sources, entry.detached)}</span>{/if}<span class="block">{answerPlace(storedSource(entry.source), sources, entry.detached)}</span>{/if}</span><button type="button" class="btn-quiet" aria-label={`Details ${entry.label} ${entry.name}`} on:click={onopen}>Details</button></div>
</li>
