<script lang="ts">
  import { MarkerType } from '@xyflow/svelte';
  import ChainNodeView from './ChainNode.svelte';
  import FlowFrame from './FlowFrame.svelte';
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
  $: layout = layoutChainGraph(nodes, lanes, edges);
  $: flowNodes = layout.nodes.map((node) => ({
    id: node.id,
    type: 'chain',
    position: node.position,
    initialWidth: CHAIN_NODE_SIZE.width,
    initialHeight: CHAIN_NODE_SIZE.height,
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

<FlowFrame
  label={`Chain ${label}`}
  nodes={flowNodes}
  edges={flowEdges}
  {nodeTypes}
  className={wide ? 'w-full' : 'min-w-[616px] max-w-full'}
  style={`width:${wide ? '100%' : `${layout.width}px`};height:${Math.min(Math.max(layout.height, 260), 620) + (wide ? 100 : 0)}px;`}
/>

<style>
  :global(.svelte-flow__node-chain) { border: 0; background: transparent; padding: 0; }
  :global(.svelte-flow__edge.edge-running path) { stroke-dasharray: 7 6; }
  :global(.svelte-flow__edge.edge-blocked .svelte-flow__edge-textbg) { fill: var(--color-ink-900); }
</style>
