<script lang="ts">
  import { Handle, Position } from '@xyflow/svelte';
  import type { ChainNode } from './types';

  export let id: string;
  export let data: { node: ChainNode; selectable?: boolean; onselect?: (id: string) => void };
  export let selected = false;
  export let standalone = false;

  $: node = data.node;
  $: attempts = node.attempts === undefined ? '' : `, attempt ${node.attempts} of ${node.maxAttempts ?? node.attempts}`;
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
<article class={`relative flex h-[108px] w-[232px] flex-col rounded-panel border border-t-[3px] border-line bg-ink-800 px-3 pb-2.5 pt-3 ${border} ${selected ? 'ring-2 ring-accent' : ''}`}>
  <div class="flex items-center justify-between gap-2">
    {#if node.href}
      <a href={node.href} class="min-w-0 truncate font-mono text-[12.5px] font-semibold text-fg hover:text-accent" aria-label={accessible}>{node.label}</a>
    {:else}
      <span class="min-w-0 truncate font-mono text-[12.5px] font-semibold text-fg" aria-label={accessible}>{node.label}</span>
    {/if}
    <span class="st"><i class={`dot ${dot}`} aria-hidden="true"></i>{node.state === 'waiting' ? 'Waiting' : node.state[0].toUpperCase() + node.state.slice(1)}</span>
  </div>
  <p class={`mt-1 truncate text-[12px] ${node.state === 'waiting' ? 'font-mono text-warn' : 'text-faint'}`}>{node.summary ?? '—'}</p>
  <div class="mt-auto flex items-center justify-between gap-2 font-mono text-[11.5px] text-faint">
    <span>{#if node.attempts !== undefined}{node.attempts}/{node.maxAttempts ?? node.attempts}{/if}</span>
    <span class="flex items-center gap-2">{#if node.logHref}<a href={node.logHref} class="relative z-10 text-muted hover:text-fg">Log</a>{/if}{#if node.reportHref}<a href={node.reportHref} class="relative z-10 text-info hover:underline">Report</a>{/if}<span>{node.duration ?? ''}{#if node.wait}<span title="Budget wait"> · {node.wait}</span>{/if}</span></span>
  </div>
  {#if data.selectable && node.selectable !== false}
    <label class="relative z-10 mt-1 inline-flex min-h-7 items-center gap-2 text-[11px] text-muted">
      <input type="checkbox" checked={selected || node.selected} aria-label={`Select ${node.label}`} on:change={() => data.onselect?.(id)} /> Select
    </label>
  {/if}
</article>
{#if !standalone}<Handle type="source" position={Position.Right} class="!size-1.5 !border-0 !bg-line-strong" />{/if}
