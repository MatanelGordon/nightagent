<script lang="ts">
  import { Handle, Position } from '@xyflow/svelte';
  import { CHAIN_NODE_SIZE } from './dimensions';
  import StepCard from './StepCard.svelte';
  import type { ChainNode } from './types';

  export let id: string;
  export let data: { node: ChainNode; waits?: string; selectable?: boolean; onselect?: (id: string) => void; onopen?: (id: string) => void };
  export let selected = false;
  export let standalone = false;

  $: node = data.node;
  // In a pickable graph a step is a pick (selectable true), unavailable (false) or neither (unset, such as the new prompt).
  $: unavailable = !!data.selectable && node.selectable === false;
  $: picked = selected || !!node.selected;
  $: attempts = node.attempts === undefined ? '' : `, attempt ${node.attempts}${node.maxAttempts === undefined ? '' : ` of ${node.maxAttempts}`}`;
  $: accessible = `${node.label}, chain ${node.lane}, ${node.state}${attempts}`;
  $: border = {
    done: 'border-t-ok', running: 'border-t-running ring-[3px] ring-running/15', waiting: 'border-t-warn',
    failed: 'border-bad/40 border-t-bad', skipped: 'border-dashed border-line-strong',
    moved: 'border-dashed border-line-strong',
    canceled: 'border-t-muted', queued: 'border-t-line-strong'
  }[node.state];
</script>

<!-- The arrows have their own places on the card (routes.ts), so the handles that the canvas needs are not drawn. -->
{#if !standalone}<Handle type="target" position={Position.Left} class="!size-1.5 opacity-0" />{/if}
<article class={`relative flex flex-col rounded-panel border border-t-[3px] border-line ${node.state === 'failed' ? 'bg-bad/10' : 'bg-ink-800'} px-3 py-2 ${border} ${picked ? 'ring-2 ring-accent' : ''} ${unavailable ? 'border-dashed' : ''}`} style={`width:${CHAIN_NODE_SIZE.width}px;height:${CHAIN_NODE_SIZE.height}px;`}>
  <StepCard {node} dense waits={data.waits} name={accessible} selectable={!!data.selectable} chosen={picked} onopen={data.onopen} onpick={() => data.onselect?.(id)} />
</article>
{#if !standalone}<Handle type="source" position={Position.Right} class="!size-1.5 opacity-0" />{/if}
