<script lang="ts">
  import '@xyflow/svelte/dist/style.css';
  import { Background, BackgroundVariant, Controls, MarkerType, SvelteFlow } from '@xyflow/svelte';
  import type { NodeChangeset } from '@xyflow/system';
  import ChainNodeView from './ChainNode.svelte';
  import { CHAIN_NODE_SIZE } from './dimensions';
  import { layoutChainGraph } from './layout';
  import type { ChainEdge, ChainLane, ChainNode } from './types';

  export let label: string;
  export let nodes: ChainNode[] = [];
  export let edges: ChainEdge[] = [];
  export let lanes: ChainLane[] = [];
  export let selectable = false;
  export let wide = false;
  export let onselect: (id: string) => void = () => undefined;

  const nodeTypes = { chain: ChainNodeView };
  let measuredNodeIds = new Set<string>();

  function recordMeasurements(changes: NodeChangeset) {
    const measured = changes.getByType('dimensions').map((change) => change.id);
    if (measured.some((id) => !measuredNodeIds.has(id))) {
      measuredNodeIds = new Set([...measuredNodeIds, ...measured]);
    }
  }

  $: layout = layoutChainGraph(nodes, lanes, edges);
  $: flowNodes = layout.nodes.map((node) => ({
    id: node.id,
    type: 'chain',
    position: node.position,
    initialWidth: CHAIN_NODE_SIZE.width,
    initialHeight: CHAIN_NODE_SIZE.height,
    measured: measuredNodeIds.has(node.id) ? CHAIN_NODE_SIZE : undefined,
    data: { node, selectable, onselect },
    selected: node.selected,
    draggable: false,
    // Picking goes through each node's own button; xyflow's click-to-select would drift from it.
    selectable: false,
    ariaLabel: `${node.label}, chain ${node.lane}, ${node.state}`
  }));
  $: flowEdges = layout.edges.map((edge) => ({
    id: edge.id,
    source: edge.source,
    target: edge.target,
    type: 'smoothstep',
    label: edge.label,
    animated: edge.animated,
    class: edge.class,
    markerEnd: edge.state === 'dependency' ? { type: MarkerType.ArrowClosed, color: 'var(--color-info)' } : undefined,
    style: edge.state === 'done' ? 'stroke: var(--color-ok); opacity: .65' :
      edge.state === 'running' || edge.state === 'dependency' ? 'stroke: var(--color-info)' :
      edge.state === 'blocked' ? 'stroke: var(--color-bad); stroke-dasharray: 6 5' : 'stroke: var(--color-line-strong)'
  }));
</script>

<div
  data-flow-canvas
  class={`overflow-hidden rounded-panel border border-line bg-ink-950/50 ${wide ? 'w-full' : 'min-w-[616px] max-w-full'}`}
  style={`width:${wide ? '100%' : `${layout.width}px`};height:${Math.min(Math.max(layout.height, 260), 620) + (wide ? 100 : 0)}px;`}
>
  <SvelteFlow
    id={`chain-${label.replace(/[^a-z0-9]+/gi, '-').toLowerCase()}`}
    nodes={flowNodes}
    edges={flowEdges}
    onnodeschange={recordMeasurements}
    {nodeTypes}
    fitView
    fitViewOptions={{ padding: '8%', maxZoom: 1 }}
    nodesDraggable={false}
    nodesConnectable={false}
    elementsSelectable={false}
    panOnDrag
    zoomOnDoubleClick={false}
    minZoom={0.35}
    maxZoom={1.4}
  >
    <Background variant={BackgroundVariant.Dots} gap={16} size={1} />
    <Controls />
  </SvelteFlow>
</div>

<style>
  :global(.svelte-flow__attribution) { display: none; }
  :global(.svelte-flow__node-chain) { border: 0; background: transparent; padding: 0; }
  :global(.svelte-flow__edge.edge-running path) { stroke-dasharray: 7 6; }
  :global(.svelte-flow__edge.edge-blocked .svelte-flow__edge-textbg) { fill: var(--color-ink-900); }
  :global(.svelte-flow__controls) { border: 1px solid var(--color-line); box-shadow: none; }
  :global(.svelte-flow__controls-button) { color: var(--color-muted); background: var(--color-ink-800); border-color: var(--color-line); fill: var(--color-muted); }
</style>
