<script lang="ts">
  import { BaseEdge, EdgeLabel, getBezierPath, type EdgeProps } from '@xyflow/svelte';
  import Icon from '../../lib/ui/Icon.svelte';
  import type { ModelEdgeData } from './model-canvas';

  export let id: string;
  export let sourceX: number;
  export let sourceY: number;
  export let targetX: number;
  export let targetY: number;
  export let sourcePosition: EdgeProps['sourcePosition'];
  export let targetPosition: EdgeProps['targetPosition'];
  export let markerEnd: string | undefined = undefined;
  export let style = '';
  export let selected = false;
  export let data: ModelEdgeData;
  $: [path, labelX, labelY] = getBezierPath({ sourceX, sourceY, targetX, targetY, sourcePosition, targetPosition });
</script>

<BaseEdge {id} {path} {markerEnd} {style} interactionWidth={32} />
{#if selected}<EdgeLabel x={labelX} y={labelY} transparent><button type="button" class="nodrag nopan grid size-7 place-items-center rounded-full border border-line bg-ink-800 text-muted hover:text-fg" aria-label={`Remove ${data.use.label} from ${data.model.name}`} on:click={() => data.onremove(data.model, data.use)}><Icon name="x" size="size-3.5" /></button></EdgeLabel>{/if}
