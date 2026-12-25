<script lang="ts">
  import { Handle, Position } from '@xyflow/svelte';
  import { CHAIN_NODE_SIZE } from './dimensions';
  import type { ChainNode } from './types';

  export let id: string;
  export let data: { node: ChainNode; selectable?: boolean; onselect?: (id: string) => void };
  export let selected = false;
  export let standalone = false;

  $: node = data.node;
  // In a pickable graph a step is a pick (selectable true), dimmed (false) or neither (unset, such as the new prompt).
  $: pickable = !!data.selectable && node.selectable === true;
  $: unavailable = !!data.selectable && node.selectable === false;
  $: picked = selected || !!node.selected;
  $: attempts = node.attempts === undefined ? '' : `, attempt ${node.attempts}${node.maxAttempts === undefined ? '' : ` of ${node.maxAttempts}`}`;
  $: accessible = `${node.label}, chain ${node.lane}, ${node.state}${attempts}`;
  $: border = {
    done: 'border-t-ok', running: 'border-t-info ring-[3px] ring-info/15', waiting: 'border-t-warn',
    failed: 'border-bad/40 border-t-bad', skipped: 'border-dashed border-line-strong opacity-60',
    canceled: 'border-t-muted opacity-70', queued: 'border-t-line-strong'
  }[node.state];
  $: dot = {
    done: 'bg-ok', running: 'bg-info animate-pulse', waiting: 'bg-warn', failed: 'bg-bad',
    skipped: 'bg-faint', canceled: 'bg-muted', queued: 'border border-faint'
  }[node.state];
</script>

{#if !standalone}<Handle type="target" position={Position.Left} class="!size-1.5 !border-0 !bg-line-strong" />{/if}
<article class={`relative flex flex-col rounded-panel border border-t-[3px] border-line bg-ink-800 px-3 pb-2.5 pt-3 ${border} ${picked ? 'ring-2 ring-accent' : ''} ${unavailable ? 'opacity-50' : ''}`} style={`width:${CHAIN_NODE_SIZE.width}px;height:${CHAIN_NODE_SIZE.height}px;`}>
  <div class="flex items-center justify-between gap-2">
    {#if node.href}
      <a href={node.href} class="nodrag nopan min-w-0 truncate font-mono text-[12.5px] font-semibold text-fg hover:text-accent" aria-label={accessible}>{node.label}</a>
    {:else}
      <span class="min-w-0 truncate font-mono text-[12.5px] font-semibold text-fg" aria-label={accessible}>{node.label}</span>
    {/if}
    <span class="st"><i class={`dot ${dot}`} aria-hidden="true"></i>{node.state === 'waiting' ? 'Waiting' : node.state[0].toUpperCase() + node.state.slice(1)}</span>
  </div>
  <p class={`mt-1 truncate text-[12px] ${node.state === 'waiting' ? 'font-mono text-warn' : 'text-faint'}`}>{node.summary ?? '—'}</p>
  <div class="mt-auto flex items-center justify-between gap-2 font-mono text-[11.5px] text-faint">
    <span class="flex min-w-0 items-center gap-2">{#if node.attempts !== undefined}<span>{node.attempts}{#if node.maxAttempts !== undefined}/{node.maxAttempts}{/if}</span>{/if}{#if node.chip}<span class="min-w-0 truncate rounded-full border border-line px-1.5 font-sans text-[11px] text-muted">{node.chip}</span>{/if}</span>
    <span class="flex items-center gap-2">{#if node.logHref}<a href={node.logHref} class="nodrag nopan relative z-10 text-muted hover:text-fg">Log</a>{/if}{#if node.reportHref}<a href={node.reportHref} class="nodrag nopan relative z-10 text-info hover:underline">Report</a>{/if}<span class="text-right"><span class="whitespace-nowrap">{node.duration ?? ''}</span>{#if node.wait}{' '}<span class="whitespace-nowrap" title="Budget wait">· {node.wait}</span>{/if}</span></span>
  </div>
  {#if pickable}
    <button type="button" class={`nodrag nopan relative z-10 mt-1 inline-flex min-h-7 items-center gap-1.5 self-start rounded-ctl px-1.5 text-[11px] ${picked ? 'bg-accent/15 text-accent' : 'text-muted hover:text-fg'}`} aria-pressed={picked} aria-label={node.pickLabel ?? `Select ${node.label}`} on:click={() => data.onselect?.(id)}>{picked ? 'Picked' : 'Pick'}</button>
  {:else if unavailable}
    <button type="button" disabled class="nodrag nopan relative z-10 mt-1 inline-flex min-h-7 items-center self-start px-1.5 text-[11px] text-faint" aria-label={`${node.label} cannot be picked: only the last step of a chain can`}>Pick</button>
  {/if}
</article>
{#if !standalone}<Handle type="source" position={Position.Right} class="!size-1.5 !border-0 !bg-line-strong" />{/if}
