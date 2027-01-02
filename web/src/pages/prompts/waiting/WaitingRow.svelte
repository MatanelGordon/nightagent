<script lang="ts">
  import { displayZone, instant, bytes } from '../../../lib/format';
  import type { WaitingItem } from '../../../lib/queue';
  import type { RunState } from '../../../lib/runs/hours';

  export let item: WaitingItem;
  export let state: RunState;
  export let byName: boolean;
  export let active = false;
  export let onedit: () => void;

  function byNameLabel(name: string) {
    const match = /^0*(\d+)([a-z])[-_]/i.exec(name);
    return match ? `chain ${match[2].toLowerCase()}, step ${Number(match[1])}` : 'name does not select a chain';
  }
</script>

<!-- The rule under a row is as wide as its text: it starts and ends where the words do. -->
<li class="relative border-l-2 px-4 py-3 after:pointer-events-none after:absolute after:inset-x-4 after:bottom-0 after:border-b after:border-line/60 tab:px-6 tab:after:inset-x-6" class:bg-ink-800={active} class:border-l-accent={active} class:border-l-transparent={!active} data-file={item.name}>
  <button type="button" class="block w-full min-w-0 text-left" aria-label={`Edit ${item.name}`} aria-current={active ? 'page' : undefined} on:click={onedit}><span class="block truncate font-mono text-sm">{item.name}</span><span class:text-bad={item.issue} class="mt-0.5 block truncate text-xs text-muted">{item.issue || item.title || 'No first line'}</span><span class="mt-1 block text-xs text-faint">{bytes(item.bytes)} · {instant(item.modified, { timeZone: $displayZone })}{#if byName}{' · '}{byNameLabel(item.name)}{/if}</span></button>
  <div class="flex flex-wrap items-center justify-end gap-2 [&>*]:mt-2 max-tab:[&_.btn]:min-h-11">
    {#if state.text}<span data-row-state class={`mr-auto text-xs ${state.reason ? 'text-warn' : item.queued ? 'text-ok' : 'text-muted'}`}>{state.text}</span>{/if}
    <slot />
  </div>
</li>
