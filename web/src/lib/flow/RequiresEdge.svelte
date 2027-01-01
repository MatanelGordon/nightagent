<script lang="ts">
  // The arrow into a step that runs only if the step before it succeeded. It differs from the plain arrow by its
  // shape and its words, not by a colour: a thick line, a closed head and a badge with a check mark. Hovering
  // the line or the badge says the rule in full. Where the step was skipped or is held, the badge says why.
  import { BaseEdge, EdgeLabel, getSmoothStepPath, type Position } from '@xyflow/svelte';
  import { requiresWords } from './requires';

  export let id: string;
  export let sourceX: number;
  export let sourceY: number;
  export let targetX: number;
  export let targetY: number;
  export let sourcePosition: Position;
  export let targetPosition: Position;
  export let markerEnd: string | undefined = undefined;
  export let style: string | undefined = undefined;
  export let label: string | undefined = undefined;

  $: [path, labelX, labelY] = getSmoothStepPath({ sourceX, sourceY, sourcePosition, targetX, targetY, targetPosition });
</script>

<g data-requires-edge><title>{requiresWords.tooltip}</title><BaseEdge {id} {path} {markerEnd} {style} /></g>
<EdgeLabel x={labelX} y={labelY} style="background: transparent; padding: 0"><span data-requires-badge title={requiresWords.tooltip} class="block whitespace-nowrap rounded-full border border-line-strong bg-ink-900 px-1.5 text-xs text-fg">{label || requiresWords.badge}</span></EdgeLabel>
