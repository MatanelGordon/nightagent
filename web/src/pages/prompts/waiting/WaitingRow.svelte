<script lang="ts">
  import { displayZone, instant, bytes } from '../../../lib/format';
  import type { WaitingItem } from '../../../lib/queue';
  import type { RunState } from '../../../lib/runs/hours';

  export let item: WaitingItem;
  export let state: RunState;
  export let byName: boolean;
  export let busy: boolean;
  export let onedit: () => void;
  export let onrun: () => void;
  export let onschedule: () => void;

  function byNameLabel(name: string) {
    const match = /^0*(\d+)([a-z])[-_]/i.exec(name);
    return match ? `chain ${match[2].toLowerCase()}, step ${Number(match[1])}` : 'name does not select a chain';
  }
</script>

<li class="border-b border-line/60 px-4 py-3 tab:px-6" data-file={item.name}>
  <button type="button" class="block w-full min-w-0 text-left" aria-label={`Edit ${item.name}`} on:click={onedit}><span class="block truncate font-mono text-sm">{item.name}</span><span class:text-bad={item.issue} class="mt-0.5 block truncate text-xs text-muted">{item.issue || item.title || 'No first line'}</span><span class="mt-1 block text-xs text-faint">{bytes(item.bytes)} · {instant(item.modified, { timeZone: $displayZone })}{#if byName}{' · '}{byNameLabel(item.name)}{/if}</span></button>
  <div class="mt-2 flex flex-wrap items-center justify-end gap-2 max-tab:[&_.btn]:min-h-11">
    <span class={`mr-auto text-xs ${state.reason ? 'text-warn' : item.queued ? 'text-ok' : 'text-muted'}`}>{state.text}</span>
    <slot />
    {#if !item.issue}<button type="button" class="btn" disabled={busy} on:click={onrun}>Run now</button>{/if}
    <button type="button" class="btn" on:click={onschedule}>Add to the queue…</button>
  </div>
</li>
