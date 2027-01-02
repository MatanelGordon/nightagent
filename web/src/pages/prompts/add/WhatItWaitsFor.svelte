<script lang="ts">
  import ChainGraph from '../../../lib/flow/ChainGraph.svelte';
  import PickButton from '../../../lib/flow/PickButton.svelte';
  import Icon from '../../../lib/ui/Icon.svelte';
  import { requiresWords } from '../../../lib/flow/requires';
  import { stepKey, type QueueState } from '../../../lib/queue';
  import { standing, type NextRun } from '../../../lib/runs/hours';
  import Switch from '../../../lib/ui/Switch.svelte';
  import { canWait, graphEdges, graphLanes, graphNodes, lineGoesOn, nextSteps, splitHints, stands } from './graph';

  export let queue: QueueState;
  export let next: NextRun;
  // fixed: nothing can be picked, because the prompts keep the links they have.
  export let fixed = false;
  export let picked = new Set<string>();
  export let displayName = '';
  export let summary = '';
  // takesTurns: the prompt works in a project, where prompts that share it wait for each other.
  export let takesTurns = false;
  export let onpick: (id: string) => void = () => undefined;
  // requires: the new prompt runs only if what it waits for succeeded. It can be set once something is picked.
  export let requires = false;
  export let onrequires: (value: boolean) => void = () => undefined;

  // The new prompt stands on a line of its own when nothing is picked, and behind steps whose lines go on already.
  $: ownChain = !lineGoesOn(queue, picked);
  $: hints = fixed ? [] : splitHints(queue, picked, takesTurns);
  $: lanes = graphLanes(queue, ownChain);
  $: nodes = graphNodes(queue, picked, ownChain, displayName, next);
  $: steps = queue.steps ?? [];
  const row = (chosen: boolean, off: boolean) => `flex min-h-14 w-full items-center gap-3 rounded-panel border px-3 py-2.5 text-left ${chosen && !off ? 'border-accent bg-ink-700' : 'border-line bg-ink-800'} disabled:opacity-50`;
  $: edges = graphEdges(queue, picked, !!displayName, requires);
</script>

<section class="panel mt-4" aria-labelledby="add-after">
  {#if !canWait(queue)}
    <header class="flex h-14 items-center gap-2 px-4">
      <h3 id="add-after" class="subheading">What it waits for</h3>
      <p class="ml-auto text-right text-xs text-muted" role="status" aria-label="What it waits for">{fixed ? 'Keeps existing links.' : 'Waits for nothing.'}</p>
    </header>
  {:else}
  <header class="flex flex-wrap items-center gap-2 border-b border-line px-4 py-3">
    <span class="grid size-5 place-items-center rounded-full bg-ink-700 font-mono text-xs">2</span>
    <h3 id="add-after" class="subheading">What it waits for</h3>
  </header>
  <p class="px-4 py-3 text-xs text-muted">{fixed ? 'The prompts keep the links between them, so nothing else can be picked.' : "Without a pick it runs on its own. Pick a step to run after it, or several to join them, and pick it again to take that back. A step that runs now, or that already has a next step, can be picked too."}</p>
  {#if nodes.length}
    <div class="hidden px-4 pb-2 tab:block"><ChainGraph label="Choose what the prompt waits for" {nodes} {edges} {lanes} selectable={!fixed} onselect={onpick} /></div>
    <div class="space-y-2 px-4 pb-3 tab:hidden">
      {#each steps as step (stepKey(step))}
        <button type="button" disabled={fixed} aria-label={`Run after ${step.step}`} aria-pressed={picked.has(stepKey(step))} class={row(picked.has(stepKey(step)), fixed)} on:click={() => onpick(stepKey(step))}><span class="grid size-5 place-items-center rounded-in bg-ink-600 font-mono text-xs">{step.chain}</span><span class="min-w-0 flex-1"><span class="block text-xs text-faint [overflow-wrap:anywhere]">run {step.run} · {stands(step, next)}{nextSteps(queue, stepKey(step)) ? ` · next: ${nextSteps(queue, stepKey(step))}` : ''}</span><span class="block truncate font-mono text-sm">{step.step}</span></span><PickButton mark node={{ id: stepKey(step), lane: step.chain, order: 0, label: step.step, state: 'queued', selectable: !fixed, selected: picked.has(stepKey(step)) }} /></button>
      {/each}
      {#each queue.entries as entry (entry.id)}
        {@const chain = queue.chains.find((item) => item.id === entry.chain)}
        {@const following = nextSteps(queue, entry.id)}
        {#if chain}<button type="button" disabled={fixed} aria-label={`Run after ${entry.label} ${entry.name}`} aria-pressed={picked.has(entry.id)} class={row(picked.has(entry.id), fixed)} on:click={() => onpick(entry.id)}><span class="grid size-5 place-items-center rounded-in bg-ink-600 font-mono text-xs">{chain.id}</span><span class="min-w-0 flex-1"><span class="block text-xs text-faint">{chain.entries.length} {chain.entries.length === 1 ? 'step' : 'steps'} · {following ? `next: ${following}` : 'last'}{standing(entry.when, next) ? ` · ${standing(entry.when, next)}` : following ? '' : ':'}</span><span class="block truncate font-mono text-sm">{entry.label} {entry.name}</span></span><PickButton mark node={{ id: entry.id, lane: entry.chain, order: 0, label: entry.name, state: 'queued', selectable: !fixed, selected: picked.has(entry.id) }} /></button>{/if}
      {/each}
    </div>
  {/if}
  {#if hints.length}
    <div data-add-split role="note" aria-label="Next steps" class="flex gap-2 border-t border-line px-4 py-3 text-xs text-muted">
      <Icon name="info" />
      <div class="min-w-0 space-y-1 [overflow-wrap:anywhere]">{#each hints as hint (hint)}<p>{hint}</p>{/each}</div>
    </div>
  {/if}
  {#if !fixed && picked.size > 0}
    <div data-add-requires class="flex items-center gap-2 border-t border-line px-4 py-3">
      <Switch label={requiresWords.name} checked={requires} onchange={onrequires} />
      <p class="min-w-0 text-xs text-faint"><span class="text-muted">{requiresWords.name}</span><span class="block">{requiresWords.helper}</span></p>
    </div>
  {/if}
  <div class="border-t border-line px-4 py-3"><p class="min-w-0 text-xs" role="status" aria-label="What it waits for">{summary}</p></div>
  {/if}
</section>
