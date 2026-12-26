<script lang="ts">
  import ChainGraph from '../../../lib/flow/ChainGraph.svelte';
  import PickButton from '../../../lib/flow/PickButton.svelte';
  import type { QueueState } from '../../../lib/queue';
  import { graphEdges, graphLanes, graphNodes } from './graph';

  export let queue: QueueState;
  export let newChain = false;
  export let fixed = false;
  export let picked = new Set<string>();
  export let displayName = '';
  export let summary = '';
  export let ontogglechain: () => void = () => undefined;
  export let onpick: (id: string) => void = () => undefined;

  $: lastEntries = queue.entries.filter((entry) => entry.last);
  $: lanes = graphLanes(queue, newChain);
  $: nodes = graphNodes(queue, picked, newChain, displayName);
  $: edges = graphEdges(queue, picked, !!displayName && !newChain);
</script>

<section class="panel mt-4" aria-labelledby="add-after">
  <header class="flex flex-wrap items-center gap-2 border-b border-line px-4 py-3">
    <span class="grid size-5 place-items-center rounded-full bg-ink-700 font-mono text-[11px]">2</span>
    <h3 id="add-after" class="text-[13px] font-semibold">What it waits for</h3>
    <button type="button" role="switch" aria-label="New chain" aria-checked={newChain} disabled={fixed} class="ml-auto inline-flex min-h-8 items-center gap-2 text-[13px] font-medium text-muted disabled:opacity-60" on:click={ontogglechain}><span class={`relative h-5 w-[34px] rounded-full border ${newChain ? 'border-accent bg-accent/30' : 'border-line-strong bg-ink-600'}`} aria-hidden="true"><span class={`absolute top-[2px] size-3.5 rounded-full ${newChain ? 'left-[16px] bg-accent' : 'left-[2px] bg-muted'}`}></span></span>New chain</button>
  </header>
  <p class="px-4 py-3 text-[12px] text-muted">{queue.entries.length === 0 ? 'Nothing else waits in the chain, so this starts a new chain.' : lastEntries.length === 0 ? 'No chain is available to wait for, so this starts a new chain.' : "Pick the last step of one chain to run after it, or of several chains to join them. Only a chain's last step can be picked."}</p>
  {#if queue.entries.length}
    <div class="hidden px-4 pb-2 tab:block"><ChainGraph label="Choose what the prompt waits for" {nodes} {edges} {lanes} selectable onselect={onpick} /></div>
    <div class="space-y-2 px-4 pb-3 tab:hidden">
      {#each lastEntries as tail}
        {@const chain = queue.chains.find((item) => item.id === tail.chain)}
        {#if chain}<button type="button" disabled={newChain} aria-label={`Run after ${tail.label} ${tail.name}`} aria-pressed={picked.has(tail.id)} class={`flex min-h-14 w-full items-center gap-3 rounded-panel border px-3 py-2.5 text-left ${picked.has(tail.id) && !newChain ? 'border-accent bg-ink-700' : 'border-line bg-ink-800'} disabled:opacity-50`} on:click={() => onpick(tail.id)}><span class="grid size-5 place-items-center rounded-[5px] bg-ink-600 font-mono text-[11px]">{chain.id}</span><span class="min-w-0 flex-1"><span class="block text-[12px] text-faint">{chain.entries.length} {chain.entries.length === 1 ? 'step' : 'steps'} · last:</span><span class="block truncate font-mono text-[13px]">{tail.label} {tail.name}</span></span><PickButton mark node={{ id: tail.id, lane: tail.chain, order: 0, label: tail.name, state: 'queued', selectable: !newChain, selected: picked.has(tail.id) }} /></button>{/if}
      {/each}
    </div>
  {/if}
  <div class="border-t border-line px-4 py-3"><p class="min-w-0 text-[12.5px]" role="status" aria-label="What it waits for">{summary}</p></div>
</section>
