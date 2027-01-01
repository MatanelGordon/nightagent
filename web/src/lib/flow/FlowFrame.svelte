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

  const put = (element: Element, name: string, value: string) => { if (element.getAttribute(name) !== value) element.setAttribute(name, value); };

  // The zoom and lock buttons are one toolbar: Tab stops at it once, and the arrow keys move inside it.
  function toolbar(frame: HTMLElement) {
    let current = 0;
    const buttons = () => [...frame.querySelectorAll<HTMLButtonElement>('.svelte-flow__controls button')];

    function arrange() {
      const bar = frame.querySelector('.svelte-flow__controls');
      if (!bar) return;
      put(bar, 'role', 'toolbar');
      put(bar, 'aria-label', `${label} view`);
      put(bar, 'aria-orientation', 'vertical');
      const all = buttons();
      const stop = all[current] && !all[current].disabled ? all[current] : all.find((button) => !button.disabled);
      for (const button of all) put(button, 'tabindex', button === stop ? '0' : '-1');
      // The canvas adds empty boxes that take the focus and show nothing.
      for (const stray of frame.querySelectorAll('div[tabindex="0"]:not([role]):not([aria-label]):not([aria-labelledby])')) put(stray, 'tabindex', '-1');
    }

    function keydown(event: KeyboardEvent) {
      const all = buttons().filter((button) => !button.disabled);
      const at = all.indexOf(event.target as HTMLButtonElement);
      if (at < 0 || event.altKey || event.ctrlKey || event.metaKey) return;
      const to = event.key === 'ArrowDown' || event.key === 'ArrowRight' ? (at + 1) % all.length
        : event.key === 'ArrowUp' || event.key === 'ArrowLeft' ? (at - 1 + all.length) % all.length
          : event.key === 'Home' ? 0 : event.key === 'End' ? all.length - 1 : -1;
      if (to < 0) return;
      event.preventDefault();
      event.stopPropagation();
      all[to].focus();
    }

    function focusin(event: FocusEvent) {
      const at = buttons().indexOf(event.target as HTMLButtonElement);
      if (at < 0) return;
      current = at;
      arrange();
    }

    const watcher = new MutationObserver(arrange);
    watcher.observe(frame, { childList: true, subtree: true, attributes: true, attributeFilter: ['tabindex', 'disabled'] });
    frame.addEventListener('keydown', keydown, true);
    frame.addEventListener('focusin', focusin);
    arrange();
    return {
      destroy() {
        watcher.disconnect();
        frame.removeEventListener('keydown', keydown, true);
        frame.removeEventListener('focusin', focusin);
      }
    };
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

<div data-flow-canvas use:toolbar class={`overflow-hidden rounded-panel border border-line bg-ink-900 ${className}`} {style} role="group" aria-label={label}>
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
  /* The canvas stands on the page's own ground, not on the grey the flow library brings for a dark page. */
  :global([data-flow-canvas] .svelte-flow) { --xy-background-color: var(--color-ink-900); background-color: var(--color-ink-900); }
  :global(.svelte-flow__controls) { border: 1px solid var(--color-line); box-shadow: none; }
  :global(.svelte-flow__controls-button) { width: var(--spacing-control-compact); height: var(--spacing-control-compact); color: var(--color-muted); background: var(--color-ink-800); border-color: var(--color-line); fill: var(--color-muted); }
  /* Under 800 px the four buttons are 44 px each: the canvas is never lower than they and their margins need. */
  @media (width < 800px) {
    :global(.svelte-flow__controls-button) { width: 44px; height: 44px; }
    :global([data-flow-canvas]) { min-height: calc(4 * 44px + 40px); }
  }
</style>
