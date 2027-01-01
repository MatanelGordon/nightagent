<script lang="ts">
  // The arrow into a step that runs only if the step before it succeeded. It differs from the plain arrow by its
  // shape and its words, not by a colour: a thick line, a closed head and a badge with a check mark. Hovering
  // the line or the badge says the rule in full. Where the step was skipped or is held, the badge says why.
  // The words stand on short lines, one under the other, because the gap between two steps is narrow. An arrow
  // that only carries such a reason (data.requires false) is drawn here too, for the same short lines.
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
  export let data: { requires?: boolean } | undefined = undefined;

  $: requires = data?.requires !== false;

  $: [path, labelX, labelY] = getSmoothStepPath({ sourceX, sourceY, sourcePosition, targetX, targetY, targetPosition });
</script>

{#if requires}<g data-requires-edge><title>{requiresWords.tooltip}</title><BaseEdge {id} {path} {markerEnd} {style} /></g>{:else}<BaseEdge {id} {path} {markerEnd} {style} />{/if}
<EdgeLabel x={labelX} y={labelY} style="background: transparent; padding: 0">
  {#if label}<span data-edge-reason title={requires ? requiresWords.tooltip : undefined} class="block w-min rounded-in border border-line-strong bg-ink-900 px-1.5 text-center text-xs leading-tight text-fg">{label}</span>
  {:else}<span data-requires-badge title={requiresWords.tooltip} class="block w-min rounded-in border border-line-strong bg-ink-900 px-1.5 text-center text-xs leading-tight text-fg"><span class="whitespace-nowrap">{requiresWords.check} must</span> succeed</span>{/if}
</EdgeLabel>
