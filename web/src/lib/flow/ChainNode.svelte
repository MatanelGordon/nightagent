<script lang="ts">
  import { Handle, Position } from '@xyflow/svelte';
  import { CHAIN_NODE_SIZE } from './dimensions';
  import NodeLabel from './NodeLabel.svelte';
  import PickButton from './PickButton.svelte';
  import Status from '../ui/Status.svelte';
  import { words } from '../words';
  import type { ChainNode } from './types';

  export let id: string;
  export let data: { node: ChainNode; selectable?: boolean; onselect?: (id: string) => void; onopen?: (id: string) => void };
  export let selected = false;
  export let standalone = false;

  $: node = data.node;
  // In a pickable graph a step is a pick (selectable true), unavailable (false) or neither (unset, such as the new prompt).
  $: unavailable = !!data.selectable && node.selectable === false;
  $: picked = selected || !!node.selected;
  // A node with a Pick button has room for its name and one line: where it stands, or else its summary.
  $: picks = !!data.selectable && node.selectable !== undefined;
  $: attempts = node.attempts === undefined ? '' : `, attempt ${node.attempts}${node.maxAttempts === undefined ? '' : ` of ${node.maxAttempts}`}`;
  $: accessible = `${node.label}, chain ${node.lane}, ${node.state}${attempts}`;
  $: border = {
    done: 'border-t-ok', running: 'border-t-running ring-[3px] ring-running/15', waiting: 'border-t-warn',
    failed: 'border-bad/40 border-t-bad', skipped: 'border-dashed border-line-strong',
    moved: 'border-dashed border-line-strong',
    canceled: 'border-t-muted', queued: 'border-t-line-strong'
  }[node.state];
</script>

{#if !standalone}<Handle type="target" position={Position.Left} class="!size-1.5 !border-0 !bg-line-strong" />{/if}
<article class={`relative flex flex-col rounded-panel border border-t-[3px] border-line ${node.state === 'failed' ? 'bg-bad/10' : 'bg-ink-800'} px-3 pb-2.5 pt-3 ${border} ${picked ? 'ring-2 ring-accent' : ''} ${unavailable ? 'border-dashed' : ''}`} style={`width:${CHAIN_NODE_SIZE.width}px;height:${CHAIN_NODE_SIZE.height}px;`}>
  <div class="flex items-center justify-between gap-2">
    <NodeLabel {node} name={accessible} onopen={data.onopen} class="nodrag nopan min-w-0 truncate font-mono text-xs font-semibold" />
    {#if !node.standing}<Status live="off" state={node.state} />{/if}
  </div>
  {#if node.standing}<Status live="off" state={node.state} label={node.standing} class="mt-1 max-w-full self-start" />{/if}
  {#if !node.standing || ((node.answerPreview || node.summary) && !picks)}<p class={`truncate text-xs ${node.standing ? 'mt-0.5 leading-4' : 'mt-1'} ${node.state === 'waiting' ? 'font-mono text-warn' : 'text-faint'}`}>{node.answerPreview || node.summary || '—'}</p>{/if}
  {#if node.reportState && !picks}<p class="truncate text-xs text-muted">{node.reportState}</p>{/if}
  <div class="mt-auto flex flex-wrap items-center justify-between gap-x-2 font-mono text-xs text-faint">
    <span class="flex min-w-0 items-center gap-2">{#if node.attempts !== undefined && node.attempts > 1}<span>{`Attempt ${node.attempts}${node.maxAttempts === undefined ? '' : ` (max ${node.maxAttempts})`}`}</span>{/if}{#if node.chip}<span class="min-w-0 truncate rounded-full border border-line px-1.5 font-sans text-xs text-muted">{node.chip}</span>{/if}</span>
    <span class="flex items-center gap-2">{#if node.logHref && node.logHref !== node.href}<a href={node.logHref} class="link nodrag nopan relative z-10">{words.outputLog}</a>{/if}{#if node.reportHref}<a href={node.reportHref} class="nodrag nopan relative z-10 link">Report</a>{/if}<span class="text-right"><span class="whitespace-nowrap">{node.duration ?? ''}</span>{#if node.wait}{' '}<span class="whitespace-nowrap" title="Usage-limit wait">· {node.wait}</span>{/if}</span></span>
  </div>
  {#if picks}<PickButton {node} chosen={picked} onpick={() => data.onselect?.(id)} />{/if}
</article>
{#if !standalone}<Handle type="source" position={Position.Right} class="!size-1.5 !border-0 !bg-line-strong" />{/if}
