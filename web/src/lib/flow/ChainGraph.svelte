<script lang="ts">
  import { onMount } from 'svelte';
  import Empty from '../ui/Empty.svelte';
  import Segmented from '../ui/Segmented.svelte';
  import StepCard from './StepCard.svelte';
  import { requiresWords } from './requires';
  import { waitsFor } from './sentences';
  import { flowStates } from './states';
  import type { ChainEdge, ChainLane, ChainNode } from './types';

  export let label: string;
  export let nodes: ChainNode[] = [];
  export let edges: ChainEdge[] = [];
  export let lanes: ChainLane[] = [];
  export let selectable = false;
  export let tall = false;
  export let onselect: (id: string) => void = () => undefined;
  export let onopen: (id: string) => void = () => undefined;
  // ontoggle: the switch "Last run must succeed" of a step was turned; the owner of the data stores it.
  export let ontoggle: (id: string, value: boolean) => void = () => undefined;
  // focus and anchor: see FlowCanvas.
  export let focus: string[] = [];
  export let anchor = '';
  export let initialView: 'flow' | 'list' = 'flow';
  export let minZoom = 0.35;
  // viewKey names the place, as run or queue: each place keeps its own choice. Without a key nothing is kept.
  export let viewKey = '';

  // The choice of Flow or List is kept in this browser; without one the page's own choice holds.
  const VIEW_KEY = viewKey ? `nightagent.flow.view.${viewKey}` : '';
  const storedView = () => {
    if (!VIEW_KEY) return null;
    try { const kept = localStorage.getItem(VIEW_KEY); return kept === 'flow' || kept === 'list' ? kept : null; } catch { return null; }
  };
  let view: 'flow' | 'list' = storedView() ?? initialView;
  function choose(next: 'flow' | 'list') {
    view = next;
    if (!VIEW_KEY) return;
    try { localStorage.setItem(VIEW_KEY, next); } catch { /* A browser without storage keeps the choice for this page only. */ }
  }
  let FlowCanvas: typeof import('./FlowCanvas.svelte').default | null = null;
  let loadError = '';

  async function loadCanvas() {
    loadError = '';
    try {
      FlowCanvas = (await import('./FlowCanvas.svelte')).default;
    } catch {
      loadError = 'The queue graph could not load.';
    }
  }

  onMount(() => { void loadCanvas(); });

  // What a step waits for, in words: the one sentence of the Flow node and of both lists.
  const waits = (node: ChainNode) => waitsFor(node, nodes, edges);
  const spoken = (node: ChainNode) => [node.label, ...(node.standing ? [] : [flowStates[node.state].word]), waits(node)].filter(Boolean).join(', ');
  $: orderedLanes = [...lanes].sort((a, b) => (a.order ?? lanes.indexOf(a)) - (b.order ?? lanes.indexOf(b)));
</script>

{#if nodes.length === 0}
  <div class="py-8 text-center text-muted" role="status">No steps in this run</div>
{:else}
  <!-- Below the tablet width the steps are always a list, so there is nothing to choose. -->
  <div class="hidden justify-end tab:flex" data-view-toggle>
    <Segmented label="Show chains as" value={view} options={[{ value: 'flow', label: 'Flow' }, { value: 'list', label: 'List' }]} onchange={(next) => choose(next as 'flow' | 'list')} />
  </div>
  {#if view === 'flow'}
    <div class="mt-3 hidden tab:block" aria-label={`${label} flow canvas`}>
      <!-- The canvas draws no words about a chain, so they stand above it: the same summary the List shows. -->
      <ul class="mb-2 flex flex-wrap gap-x-5 gap-y-1 text-xs text-faint" aria-label={`${label} chains`}>
        {#each orderedLanes as lane}<li><span class="text-muted">{lane.label}</span>{#if lane.summary}{' · '}{lane.summary}{/if}</li>{/each}
      </ul>
      <!-- The two arrows, in words and as they are drawn: shape and text tell them apart, not a colour. -->
      {#if edges.length}
        <ul class="mb-2 flex flex-wrap gap-x-5 gap-y-1 text-xs text-faint" aria-label="Arrows">
          <li class="flex min-w-0 items-center gap-1.5"><svg class="flex-none text-muted" width="28" height="10" viewBox="0 0 28 10" fill="none" stroke="currentColor" aria-hidden="true"><path d="M1 5h25M21 1l5 4-5 4" /></svg><span>{requiresWords.legendPlain}</span></li>
          <li class="flex min-w-0 items-center gap-1.5"><svg class="flex-none text-muted" width="28" height="10" viewBox="0 0 28 10" fill="none" stroke="currentColor" aria-hidden="true"><path d="M1 5h18" stroke-width="2.5" /><path d="M19 1l8 4-8 4z" fill="currentColor" stroke="none" /></svg><span>{requiresWords.legendRequires}</span></li>
        </ul>
      {/if}
      {#if loadError}
        <div class="p-4" role="alert">
          <p class="text-bad">{loadError}</p>
          <button type="button" class="btn mt-3" on:click={loadCanvas}>Try again</button>
        </div>
      {:else if FlowCanvas}
        <svelte:component this={FlowCanvas} {label} {nodes} {edges} {lanes} {selectable} {tall} {onselect} {onopen} {focus} {anchor} {minZoom} />
      {:else}
        <Empty title="Loading chain graph…" state="loading" />
      {/if}
    </div>
    <ol class="mt-3 overflow-hidden rounded-panel border border-line bg-ink-950/50 tab:hidden" aria-label={`${label} as a vertical flow`}>
      {#each orderedLanes as lane}
        <li class="border-b border-line/60 p-3 last:border-0">
          <h3 class="eyebrow">{lane.label}{#if lane.summary}<span class="ml-2 font-normal normal-case tracking-normal">· {lane.summary}</span>{/if}</h3>
          <ol class="mt-2 space-y-2" aria-label={`${lane.label} steps, in order`}>
            {#each nodes.filter((node) => node.lane === lane.id).sort((a, b) => a.order - b.order) as node (node.id)}
              <li class="relative rounded-panel border border-line bg-ink-800 p-3" class:border-dashed={selectable && node.selectable === false} aria-label={spoken(node)}>
                <StepCard {node} waits={waits(node)} {selectable} {onopen} {ontoggle} onpick={onselect} />
              </li>
            {/each}
          </ol>
        </li>
      {/each}
    </ol>
  {:else}
    <ol class="mt-3 flex flex-col gap-5" aria-label={`${label} as a list`}>
      {#each orderedLanes as lane}
        <li>
          <div class="mb-2 flex items-baseline gap-2.5"><h3 class="subheading">{lane.label}</h3>{#if lane.summary}<p class="text-xs text-faint">{lane.summary}</p>{/if}</div>
          <ol class="grid gap-0.5 overflow-hidden rounded-panel tab:grid-cols-2" aria-label={`${lane.label} steps, in order`}>
            {#each nodes.filter((node) => node.lane === lane.id).sort((a, b) => a.order - b.order) as node (node.id)}
              <li class="relative min-w-0 bg-ink-800 px-3 py-3 hover:bg-ink-700" class:bg-ink-850={selectable && node.selectable === false} aria-label={spoken(node)}>
                <span class={`absolute inset-y-0 left-0 w-[3px] ${flowStates[node.state].dot}`} aria-hidden="true"></span>
                <StepCard {node} waits={waits(node)} {selectable} {onopen} {ontoggle} onpick={onselect} />
              </li>
            {/each}
          </ol>
        </li>
      {/each}
    </ol>
  {/if}
{/if}
