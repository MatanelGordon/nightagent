<script lang="ts">
  import { MarkerType } from '@xyflow/svelte';
  import ChainNodeView from './ChainNode.svelte';
  import FlowFrame from './FlowFrame.svelte';
  import { CHAIN_NODE_SIZE } from './dimensions';
  import { layoutChainGraph } from './layout';
  import { waitsFor } from './sentences';
  import type { ChainEdge, ChainLane, ChainNode } from './types';

  export let label: string;
  export let nodes: ChainNode[] = [];
  export let edges: ChainEdge[] = [];
  export let lanes: ChainLane[] = [];
  export let selectable = false;
  export let tall = false;
  export let minZoom = 0.35;
  export let onselect: (id: string) => void = () => undefined;
  export let onopen: (id: string) => void = () => undefined;
  // focus: the steps the view is fitted on. anchor: what they belong to; another one makes a new canvas.
  export let focus: string[] = [];
  export let anchor = '';

  const nodeTypes = { chain: ChainNodeView };
  $: layout = layoutChainGraph(nodes, lanes, edges);
  // The canvas is as high as its steps need at full size, with the room the fit leaves around them: one row of
  // steps is a low band and not a hall. Graphs that reach the ceiling keep the height, and so the zoom, they had.
  $: tops = layout.nodes.map((node) => node.position.y);
  $: extent = tops.length ? Math.max(...tops) - Math.min(...tops) + CHAIN_NODE_SIZE.height : 0;
  $: height = Math.min(Math.max(Math.ceil(extent / 0.8), 160), tall ? 720 : 620);
  $: flowNodes = layout.nodes.map((node) => ({
    id: node.id,
    type: 'chain',
    position: node.position,
    initialWidth: CHAIN_NODE_SIZE.width,
    initialHeight: CHAIN_NODE_SIZE.height,
    data: { node, waits: waitsFor(node, nodes, edges), selectable, onselect, onopen },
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
    markerEnd: edge.state === 'dependency' ? { type: MarkerType.ArrowClosed, color: 'var(--color-muted)' } : undefined,
    style: edge.state === 'done' ? 'stroke: var(--color-ok); opacity: .65' :
      edge.state === 'running' ? 'stroke: var(--color-running)' :
      edge.state === 'dependency' ? 'stroke: var(--color-muted)' :
      edge.state === 'blocked' ? 'stroke: var(--color-bad); stroke-dasharray: 6 5' : 'stroke: var(--color-line-strong)'
  }));
</script>

<!-- A canvas is fitted when it is made, so another column, chain or anchor makes a new one. -->
{#key `${layout.width}x${layout.height}:${anchor}`}
  <FlowFrame
    label={`Chain ${label}`}
    nodes={flowNodes}
    {focus}
    {minZoom}
    edges={flowEdges}
    {nodeTypes}
    style={`width:100%;height:${height}px;`}
  />
{/key}

<style>
  /* A solid ground: a line that runs behind a faded step does not cross its text. */
  :global(.svelte-flow__node-chain) { border: 0; border-radius: var(--radius-panel); background: var(--color-ink-900); padding: 0; }
  :global(.svelte-flow__edge.edge-running path) { stroke-dasharray: 7 6; }
  :global(.svelte-flow__edge.edge-blocked .svelte-flow__edge-textbg) { fill: var(--color-ink-900); }
</style>
