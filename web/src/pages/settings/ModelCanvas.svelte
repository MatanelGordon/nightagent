<script lang="ts">
  import { type Connection, type EdgeTypes, type NodeTypes } from '@xyflow/svelte';
  import type { Model, ModelList, ModelUse } from '../../lib/models';
  import FlowFrame from '../../lib/flow/FlowFrame.svelte';
  import ModelEdge from './ModelEdge.svelte';
  import ModelNode from './ModelNode.svelte';
  import ModelUseNode from './ModelUseNode.svelte';
  import { canvasGraph, modelNodeID, useChange, useNodeID, wideModelCanvas, type UseChange } from './model-canvas';

  export let list: ModelList;
  export let pending: UseChange | null = null;
  export let onopen: (model: Model) => void;
  export let onchange: (change: UseChange) => void;
  export let onlocked: (variable: string) => void;
  let selected = '';
  let width = 0;
  const nodeTypes: NodeTypes = { model: ModelNode, use: ModelUseNode };
  const edgeTypes: EdgeTypes = { model: ModelEdge as unknown as EdgeTypes[string] };

  function apply(model: Model, use: ModelUse, on: boolean) {
    if (pending) return;
    const change = useChange(list, model, use, on);
    if (change && 'locked' in change) { selected = ''; onlocked(change.locked); }
    else if (change) { selected = ''; onchange(change); }
  }
  function connect(connection: Connection) {
    const model = list.items.find((item) => modelNodeID(item.id) === connection.source);
    const use = list.uses.find((item) => useNodeID(item.name) === connection.target);
    if (model && use) apply(model, use, true);
  }
  $: graph = canvasGraph(list, pending, width, {
    open: onopen,
    select: (id) => selected = id,
    remove: (model, use) => apply(model, use, false)
  }, selected);
  $: fitKey = `${wideModelCanvas(width)}:${list.items.length}:${list.uses.length}`;
</script>

<div bind:clientWidth={width} data-model-canvas>
  {#key fitKey}
    <FlowFrame
      label="LLM models canvas"
      nodes={graph.nodes}
      edges={graph.edges}
      {nodeTypes}
      {edgeTypes}
      nodesConnectable={!pending}
      clickConnect={!pending}
      connectionRadius={36}
      onconnect={connect}
      fitPadding={0.02}
      className="h-[max(420px,calc(100vh-250px))] w-full"
    />
  {/key}
</div>

<style>
  :global(.svelte-flow__node-model), :global(.svelte-flow__node-use) { border: 0; background: transparent; padding: 0; }
  :global(.model-canvas-node) { position: relative; display: flex; width: 100%; min-height: 100%; flex-direction: column; justify-content: center; overflow: hidden; border: 1px solid var(--color-line); border-radius: var(--radius-panel); background: var(--color-ink-800); padding: 8px 10px; text-align: left; font-size: 11px; }
  :global(.model-canvas-node.wide) { font-size: 13px; }
  :global(.model-canvas-subtext) { font-size: 11px; }
  :global(.model-canvas-node.wide .model-canvas-subtext) { font-size: 12px; }
  :global(.model-canvas-node.warning) { border-color: color-mix(in srgb, var(--color-warn) 45%, transparent); background: color-mix(in srgb, var(--color-warn) 10%, var(--color-ink-800)); }
  :global(.model-handle) { width: 32px !important; height: 32px !important; border: 0 !important; background: transparent !important; }
  :global(.model-handle::after) { content: ''; position: absolute; inset: 9px; border: 2px solid var(--color-ink-950); border-radius: 9999px; background: var(--color-accent); }
  :global(.model-handle.handle-locked::after) { background: var(--color-faint); }
  :global(.model-handle.connectingto.valid::after), :global(.model-handle.connectionindicator:hover::after) { box-shadow: 0 0 0 5px color-mix(in srgb, var(--color-accent) 25%, transparent); }
  :global(.svelte-flow__edge.model-edge-pending path) { stroke-dasharray: 7 6; }
</style>
