<script lang="ts">
  import '@xyflow/svelte/dist/style.css';
  import { Background, BackgroundVariant, Controls, SvelteFlow, type Node } from '@xyflow/svelte';
  import type { NodeChangeset, Padding } from '@xyflow/system';
  import FlowRefit from './FlowRefit.svelte';

  export let label: string;
  export let nodes: Node[] = [];
  export let className = '';
  export let style = '';
  export let fitPadding: Padding = '8%';
  // focus: the nodes the view is fitted on, or all of them when it is empty.
  export let focus: string[] = [];
  let measuredNodeIds = new Set<string>();

  function recordMeasurements(changes: NodeChangeset) {
    const measured = changes.getByType('dimensions').map(({ id }) => id);
    if (measured.some((id) => !measuredNodeIds.has(id))) measuredNodeIds = new Set([...measuredNodeIds, ...measured]);
    $$restProps.onnodeschange?.(changes);
  }

  const fitOn = (ids: string[]) => ({ padding: fitPadding, maxZoom: 1, ...(ids.length ? { nodes: ids.map((id) => ({ id })) } : {}) });
  // The same steps in a new list are no reason to fit again.
  $: focused = JSON.stringify(focus);
  $: fitViewOptions = fitOn(JSON.parse(focused));
  $: shownNodes = nodes.map((node) => {
    const width = node.width ?? node.initialWidth;
    const height = node.height ?? node.initialHeight;
    return measuredNodeIds.has(node.id) && width && height ? { ...node, measured: { width, height } } : node;
  });
</script>

<div data-flow-canvas class={`overflow-hidden rounded-panel border border-line bg-ink-900 ${className}`} {style} role="group" aria-label={label}>
  <SvelteFlow
    id={`flow-${label.replace(/[^a-z0-9]+/gi, '-').toLowerCase()}`}
    nodes={shownNodes}
    fitView
    {fitViewOptions}
    nodesDraggable={false}
    nodesConnectable={false}
    nodesFocusable={false}
    edgesFocusable={false}
    elementsSelectable={false}
    clickConnect={false}
    deleteKey={null}
    panOnDrag
    zoomOnScroll={false}
    preventScrolling={false}
    zoomOnDoubleClick={false}
    minZoom={0.35}
    maxZoom={1.4}
    {...$$restProps}
    onnodeschange={recordMeasurements}
  >
    <Background variant={BackgroundVariant.Dots} gap={16} size={1} />
    <Controls />
    <FlowRefit options={fitViewOptions} />
  </SvelteFlow>
</div>

<style>
  :global([data-flow-canvas] .svelte-flow__attribution), :global([data-flow-canvas] .svelte-flow__edge-text), :global([data-flow-canvas] .svelte-flow__edge-label) { font-size: var(--text-xs); }
  :global(.svelte-flow__attribution) { display: none; }
  :global(.svelte-flow__controls) { border: 1px solid var(--color-line); box-shadow: none; }
  :global(.svelte-flow__controls-button) { width: var(--spacing-control-compact); height: var(--spacing-control-compact); color: var(--color-muted); background: var(--color-ink-800); border-color: var(--color-line); fill: var(--color-muted); }
  @media (width < 800px) { :global(.svelte-flow__controls-button) { width: 44px; height: 44px; } }
</style>
