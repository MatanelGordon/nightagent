<script lang="ts">
  import { type Connection, type Edge, type EdgeTypes, type NodeTypes } from '@xyflow/svelte';
  import type { Model, ModelList, ModelUse } from '../../lib/models';
  import FlowFrame from '../../lib/flow/FlowFrame.svelte';
  import ModelEdge from './ModelEdge.svelte';
  import ModelNode from './ModelNode.svelte';
  import ModelUseNode from './ModelUseNode.svelte';
  import { canvasGraph, modelNodeID, useChange, useNodeID, wideModelCanvas, type ModelEdgeData, type UseChange } from './model-canvas';

  export let list: ModelList;
  export let pending: UseChange | null = null;
  export let onopen: (model: Model) => void;
  export let onchange: (change: UseChange) => void;
  export let onlocked: (variable: string) => void;
  let width = 0; let height = 0;
  const nodeTypes: NodeTypes = { model: ModelNode, use: ModelUseNode };
  const edgeTypes: EdgeTypes = { model: ModelEdge as unknown as EdgeTypes[string] };

  function apply(model: Model, use: ModelUse, on: boolean) {
    if (pending) return;
    const change = useChange(list, model, use, on);
    if (change && 'locked' in change) onlocked(change.locked);
    else if (change) onchange(change);
  }
  function connectionChange(connection: Connection) {
    const model = list.items.find((item) => [connection.source, connection.target].includes(modelNodeID(item.id)));
    const use = list.uses.find((item) => [connection.source, connection.target].includes(useNodeID(item.name)));
    return model && use ? useChange(list, model, use, true) : null;
  }
  function beforeConnect(connection: Connection) {
    const change = pending ? null : connectionChange(connection);
    if (change && 'locked' in change) onlocked(change.locked);
    return change && !('locked' in change) ? connection : false;
  }
  function connect(connection: Connection) { const change = connectionChange(connection); if (change && !('locked' in change)) onchange(change); }
  function beforeDelete({ edges }: { edges: Edge[] }) { edges.forEach(({ data }) => { const edge = data as ModelEdgeData; apply(edge.model, edge.use, false); }); return false; }
  $: graph = canvasGraph(list, pending, width, {
    open: onopen,
    remove: (model, use) => apply(model, use, false)
  });
  $: fitKey = `${width}:${height}:${list.items.length}:${list.uses.length}`;
</script>

<div bind:clientWidth={width} bind:clientHeight={height} class:wide-canvas={wideModelCanvas(width)} data-model-canvas>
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
      onbeforeconnect={beforeConnect}
      onconnect={connect}
      deleteKey={pending ? null : ['Delete', 'Backspace']}
      onbeforedelete={beforeDelete}
      minZoom={wideModelCanvas(width) ? 0.35 : 1}
      fitPadding={'2%'}
      className="h-[max(420px,calc(100vh-250px))] w-full"
    />
  {/key}
</div>

<style>
  :global(.svelte-flow__node-model), :global(.svelte-flow__node-use) { border: 0; background: transparent; padding: 0; }
  :global(.model-canvas-node) { position: relative; display: flex; width: 100%; min-height: 100%; flex-direction: column; justify-content: center; overflow: hidden; border: 1px solid var(--color-line); border-radius: var(--radius-panel); background: var(--color-ink-800); padding: 8px 10px; text-align: left; font-size: var(--text-xs); }
  :global(.wide-canvas .model-canvas-node) { font-size: var(--text-sm); }
  :global(.model-canvas-subtext) { font-size: var(--text-xs); }
  :global(.wide-canvas .model-canvas-subtext) { font-size: var(--text-xs); }
  :global(.model-canvas-node.warning) { border-color: color-mix(in srgb, var(--color-warn) 45%, transparent); background: color-mix(in srgb, var(--color-warn) 10%, var(--color-ink-800)); }
  :global(.model-handle) { width: 14px !important; height: 14px !important; border: 2px solid var(--color-ink-950) !important; background: var(--color-accent) !important; }
  :global(.model-handle::before) { content: ''; position: absolute; inset: -9px; }
  :global(.model-handle.handle-locked) { background: var(--color-faint) !important; }
  :global(.model-handle.connectingto.valid), :global(.model-handle.connectionindicator:hover) { box-shadow: 0 0 0 5px color-mix(in srgb, var(--color-accent) 25%, transparent); }
  :global(.svelte-flow__edge.model-edge-pending .svelte-flow__edge-path) { stroke-dasharray: 7 6; }
  :global(.svelte-flow__edge.selected .svelte-flow__edge-path) { stroke: var(--color-fg) !important; }
</style>
