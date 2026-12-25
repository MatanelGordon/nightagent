<script lang="ts">
  import { toStore } from 'svelte/store';
  import { getNodesBounds, getViewportForBounds, useSvelteFlowStore } from '@xyflow/svelte';
  import type { Padding } from '@xyflow/system';

  export let options: { padding: Padding; maxZoom: number };

  type Size = { width: number; height: number };
  const flow = useSvelteFlowStore();
  const size = toStore((): Size => ({ width: flow.width, height: flow.height }));
  let fittedFor: Size = { width: 0, height: 0 };

  const fitOf = ({ width, height }: Size) =>
    getViewportForBounds(getNodesBounds(flow.nodes, { nodeLookup: flow.nodeLookup }), width, height, flow.minZoom, options.maxZoom, options.padding);

  // While the canvas still shows the fit of its last size, nobody has moved or zoomed it: fit it to the new size.
  function refit(next: Size) {
    const fit = fitOf(fittedFor);
    const shown = flow.viewport;
    fittedFor = next;
    if (Math.abs(shown.x - fit.x) < 1 && Math.abs(shown.y - fit.y) < 1 && Math.abs(shown.zoom - fit.zoom) < 0.001) void flow.fitView(options);
  }

  $: refit($size);
</script>
