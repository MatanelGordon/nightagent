<script lang="ts">
  import { toStore } from 'svelte/store';
  import { getNodesBounds, getViewportForBounds, useSvelteFlowStore } from '@xyflow/svelte';
  import type { Padding } from '@xyflow/system';

  // nodes: the steps to fit on, or all of them.
  export let options: { padding: Padding; maxZoom: number; nodes?: { id: string }[] };

  type Size = { width: number; height: number };
  type Fit = { size: Size; options: typeof options };
  const flow = useSvelteFlowStore();
  const size = toStore((): Size => ({ width: flow.width, height: flow.height }));
  let fitted: Fit = { size: { width: 0, height: 0 }, options };

  function fitOf({ size: { width, height }, options: { nodes, maxZoom, padding } }: Fit) {
    const ids = new Set(nodes?.map(({ id }) => id));
    const shown = ids.size ? flow.nodes.filter(({ id }) => ids.has(id)) : flow.nodes;
    return getViewportForBounds(getNodesBounds(shown, { nodeLookup: flow.nodeLookup }), width, height, flow.minZoom, maxZoom, padding);
  }

  // While the canvas still shows its last fit, nobody has moved or zoomed it: fit it to the new size or steps.
  function refit(next: Fit) {
    const fit = fitOf(fitted);
    const shown = flow.viewport;
    fitted = next;
    if (Math.abs(shown.x - fit.x) < 1 && Math.abs(shown.y - fit.y) < 1 && Math.abs(shown.zoom - fit.zoom) < 0.001) void flow.fitView(next.options);
  }

  $: refit({ size: $size, options });
</script>
