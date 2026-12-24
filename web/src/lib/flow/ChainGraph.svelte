<script lang="ts">
  import { onMount } from 'svelte';
  import Segmented from '../ui/Segmented.svelte';
  import type { ChainEdge, ChainLane, ChainNode } from './types';

  export let label: string;
  export let nodes: ChainNode[] = [];
  export let edges: ChainEdge[] = [];
  export let lanes: ChainLane[] = [];
  export let selectable = false;
  export let wide = false;
  export let onselect: (id: string) => void = () => undefined;
  export let initialView: 'flow' | 'list' = 'flow';

  let view: 'flow' | 'list' = initialView;
  let FlowCanvas: typeof import('./FlowCanvas.svelte').default | null = null;
  let loadError = '';

  async function loadCanvas() {
    loadError = '';
    try {
      FlowCanvas = (await import('./FlowCanvas.svelte')).default;
    } catch {
      loadError = 'The chain graph could not load.';
    }
  }

  onMount(() => { void loadCanvas(); });

  const statusWord = (state: ChainNode['state']) => state[0].toUpperCase() + state.slice(1);
  const dot = (state: ChainNode['state']) => ({
    done: 'bg-ok', running: 'bg-info animate-pulse', waiting: 'bg-warn', failed: 'bg-bad',
    skipped: 'bg-faint', canceled: 'bg-muted', queued: 'border border-faint'
  })[state];
  const dependencyText = (node: ChainNode) => {
    const labels = edges
      .filter((edge) => edge.target === node.id)
      .map((edge) => nodes.find((candidate) => candidate.id === edge.source)?.label)
      .filter((candidate): candidate is string => !!candidate);
    return labels.length ? `After ${labels.join(' and ')}` : '';
  };
  $: orderedLanes = [...lanes].sort((a, b) => (a.order ?? lanes.indexOf(a)) - (b.order ?? lanes.indexOf(b)));
</script>

{#if nodes.length === 0}
  <div class="py-8 text-center text-muted" role="status">No steps in this run</div>
{:else}
  <div class="flex justify-end">
    <Segmented label="Show chains as" value={view} options={[{ value: 'flow', label: 'Flow' }, { value: 'list', label: 'List' }]} onchange={(next) => view = next as 'flow' | 'list'} />
  </div>
  {#if view === 'flow'}
    <div class="mt-3 hidden max-w-full overflow-x-auto tab:block" aria-label={`${label} flow canvas`}>
      {#if loadError}
        <div class="p-4" role="alert">
          <p class="text-bad">{loadError}</p>
          <button type="button" class="btn mt-3" on:click={loadCanvas}>Try again</button>
        </div>
      {:else if FlowCanvas}
        <svelte:component this={FlowCanvas} {label} {nodes} {edges} {lanes} {selectable} {wide} {onselect} />
      {:else}
        <p class="p-4 text-muted" role="status">Loading chain graph</p>
      {/if}
    </div>
    <ol class="mt-3 overflow-hidden rounded-panel border border-line bg-ink-950/50 tab:hidden" aria-label={`${label} as a vertical flow`}>
      {#each orderedLanes as lane}
        <li class="border-b border-line/60 p-3 last:border-0">
          <h3 class="text-[11px] font-semibold uppercase tracking-wider text-faint">{lane.label}{#if lane.summary}<span class="ml-2 font-normal normal-case tracking-normal">· {lane.summary}</span>{/if}</h3>
          <ol class="mt-2 space-y-2" aria-label={`${lane.label} steps, in order`}>
            {#each nodes.filter((node) => node.lane === lane.id).sort((a, b) => a.order - b.order) as node (node.id)}
              <li class="relative rounded-panel border border-line bg-ink-800 p-3" class:opacity-50={selectable && node.selectable === false} aria-label={`${node.label}, ${statusWord(node.state)}${dependencyText(node) ? `, ${dependencyText(node)}` : ''}`}>
                <div class="flex items-center justify-between gap-3">
                  {#if node.href}<a class="min-w-0 truncate font-mono font-semibold text-fg after:absolute after:inset-0" href={node.href}>{node.label}</a>{:else}<span class="min-w-0 truncate font-mono font-semibold">{node.label}</span>{/if}
                  <span class="st"><i class={`dot ${dot(node.state)}`} aria-hidden="true"></i>{statusWord(node.state)}</span>
                </div>
                {#if node.summary}<p class="mt-1 truncate text-[12px] text-faint">{node.summary}</p>{/if}
                {#if dependencyText(node)}<p class="mt-1 text-[12px] text-faint">{dependencyText(node)}</p>{/if}
                {#if selectable && node.selectable === true}<button type="button" class={`relative z-10 mt-2 inline-flex min-h-7 items-center rounded-ctl px-1.5 text-[11px] ${node.selected ? 'bg-accent/15 text-accent' : 'text-muted hover:text-fg'}`} aria-pressed={!!node.selected} aria-label={node.pickLabel ?? `Select ${node.label}`} on:click={() => onselect(node.id)}>{node.selected ? 'Picked' : 'Pick'}</button>{:else if selectable && node.selectable === false}<button type="button" disabled class="relative z-10 mt-2 inline-flex min-h-7 items-center px-1.5 text-[11px] text-faint" aria-label={`${node.label} cannot be picked: only the last step of a chain can`}>Pick</button>{/if}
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
          <div class="mb-2 flex items-baseline gap-2.5"><h3 class="font-semibold">{lane.label}</h3>{#if lane.summary}<p class="text-[12px] text-faint">{lane.summary}</p>{/if}</div>
          <ol class="grid gap-0.5 overflow-hidden rounded-panel tab:grid-cols-2" aria-label={`${lane.label} steps, in order`}>
            {#each nodes.filter((node) => node.lane === lane.id).sort((a, b) => a.order - b.order) as node (node.id)}
              <li class="relative min-w-0 bg-ink-800 px-3 py-3 hover:bg-ink-700" class:opacity-50={selectable && node.selectable === false} aria-label={`${node.label}, ${statusWord(node.state)}${dependencyText(node) ? `, ${dependencyText(node)}` : ''}`}>
                <span class={`absolute inset-y-0 left-0 w-[3px] ${dot(node.state)}`} aria-hidden="true"></span>
                <div class="flex items-center justify-between gap-3">
                  {#if node.href}<a class="min-w-0 truncate font-mono text-fg after:absolute after:inset-0" href={node.href}>{node.label}</a>{:else}<span class="min-w-0 truncate font-mono">{node.label}</span>{/if}
                  <span class="st"><i class={`dot ${dot(node.state)}`} aria-hidden="true"></i>{statusWord(node.state)}</span>
                </div>
                <p class="mt-1 truncate text-[12px] text-faint">{node.summary ?? '—'}</p>
                {#if dependencyText(node)}<p class="mt-1 text-[12px] text-faint">{dependencyText(node)}</p>{/if}
                <p class="mt-1 font-mono text-[11.5px] text-faint">{#if node.attempts !== undefined}{node.attempts}{#if node.maxAttempts !== undefined}/{node.maxAttempts}{/if}{/if}{#if node.duration}{' · '}{node.duration}{/if}{#if node.wait}{' · waited '}{node.wait}{/if}</p>
                {#if selectable && node.selectable === true}<button type="button" class={`relative z-10 mt-2 inline-flex min-h-7 items-center rounded-ctl px-1.5 text-[11px] ${node.selected ? 'bg-accent/15 text-accent' : 'text-muted hover:text-fg'}`} aria-pressed={!!node.selected} aria-label={node.pickLabel ?? `Select ${node.label}`} on:click={() => onselect(node.id)}>{node.selected ? 'Picked' : 'Pick'}</button>{:else if selectable && node.selectable === false}<button type="button" disabled class="relative z-10 mt-2 inline-flex min-h-7 items-center px-1.5 text-[11px] text-faint" aria-label={`${node.label} cannot be picked: only the last step of a chain can`}>Pick</button>{/if}
              </li>
            {/each}
          </ol>
        </li>
      {/each}
    </ol>
  {/if}
{/if}
