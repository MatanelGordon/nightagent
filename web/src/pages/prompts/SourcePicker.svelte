<script lang="ts">
  import { canonicalSource, sourceLabel, usableSources } from '../../lib/queue';
  import type { Source } from '../../lib/sources';

  export let sources: Source[];
  // value: the source shown; '' is the share.
  export let value = '';
  // shownCount: how many files the list on screen has, which can be newer than the status.
  export let shownCount: number | undefined = undefined;
  export let onpick: (id: string) => void = () => undefined;
</script>

<div class="flex min-w-0 flex-wrap gap-1.5" role="group" aria-label="Source">
  {#each usableSources(sources) as source (source.id)}
    {@const id = canonicalSource(source.id, sources)}
    {@const count = (id === value ? shownCount : undefined) ?? source.status.waiting}
    <button type="button" class="chip max-w-full" aria-pressed={id === value} on:click={() => { if (id !== value) onpick(id); }}>
      <span class="min-w-0 truncate">{sourceLabel(id, sources)}</span>
      {#if source.status.health === 'down'}<i class="dot bg-bad" aria-hidden="true"></i><span class="sr-only">down</span>
      {:else}
        {#if count !== undefined}<span class="font-mono text-[11px] text-faint">{count}</span>{/if}
        {#if source.status.health === 'slow'}<i class="dot bg-warn" aria-hidden="true"></i><span class="sr-only">slow</span>{/if}
      {/if}
    </button>
  {/each}
</div>
