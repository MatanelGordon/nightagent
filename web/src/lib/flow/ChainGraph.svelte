<script lang="ts">
  import { onMount } from 'svelte';
  import Empty from '../ui/Empty.svelte';
  import Segmented from '../ui/Segmented.svelte';
  import NodeLabel from './NodeLabel.svelte';
  import Status from '../ui/Status.svelte';
  import PickButton from './PickButton.svelte';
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

  // What a step waits for, in words: where it stands, or the steps before it.
  const waitsFor = (node: ChainNode) => {
    if (node.standing) return node.standing;
    const labels = edges
      .filter((edge) => edge.target === node.id)
      .map((edge) => nodes.find((candidate) => candidate.id === edge.source)?.label)
      .filter((candidate): candidate is string => !!candidate);
    return labels.length ? `After ${labels.join(' and ')}` : '';
  };
  const spoken = (node: ChainNode) => [node.label, ...(node.standing ? [] : [flowStates[node.state].word]), waitsFor(node)].filter(Boolean).join(', ');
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
                <div class="flex items-center justify-between gap-3">
                  <NodeLabel {node} {onopen} class="min-w-0 truncate font-mono font-semibold after:absolute after:inset-0" />
                  {#if !node.standing}<Status live="off" state={node.state} />{/if}
                </div>
                {#if node.standing}<Status live="off" state={node.state} label={node.standing} class="mt-1 max-w-full" />{/if}
                {#if node.answerPreview || node.summary}<p class="mt-1 truncate text-xs text-faint">{node.answerPreview || node.summary}</p>{/if}
                {#if node.reportState}<p class="mt-1 text-xs text-muted">{node.reportState}</p>{/if}
                {#if !node.standing && waitsFor(node)}<p class="mt-1 text-xs text-faint">{waitsFor(node)}</p>{/if}
                {#if node.chip}<p class="mt-1 text-xs text-faint [overflow-wrap:anywhere]">{node.chip}</p>{/if}
                {#if selectable && node.selectable !== undefined}<PickButton {node} onpick={onselect} />{/if}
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
                <div class="flex items-center justify-between gap-3">
                  <NodeLabel {node} {onopen} class="min-w-0 truncate font-mono after:absolute after:inset-0" />
                  {#if !node.standing}<Status live="off" state={node.state} />{/if}
                </div>
                {#if node.standing}<Status live="off" state={node.state} label={node.standing} class="mt-1 max-w-full" />{/if}
                <p class="mt-1 truncate text-xs text-faint">{node.answerPreview || node.summary || '—'}</p>
                {#if node.reportState}<p class="mt-1 text-xs text-muted">{node.reportState}</p>{/if}
                {#if !node.standing && waitsFor(node)}<p class="mt-1 text-xs text-faint">{waitsFor(node)}</p>{/if}
                <p class="mt-1 font-mono text-xs text-faint">{#if node.attempts !== undefined}{`Attempt ${node.attempts}${node.maxAttempts === undefined ? '' : ` (max ${node.maxAttempts})`}`}{/if}{#if node.duration}{' · '}{node.duration}{/if}{#if node.wait}{' · usage-limit wait '}{node.wait}{/if}</p>
                {#if node.chip}<p class="mt-1 text-xs text-faint [overflow-wrap:anywhere]">{node.chip}</p>{/if}
                {#if selectable && node.selectable !== undefined}<PickButton {node} onpick={onselect} />{/if}
              </li>
            {/each}
          </ol>
        </li>
      {/each}
    </ol>
  {/if}
{/if}
