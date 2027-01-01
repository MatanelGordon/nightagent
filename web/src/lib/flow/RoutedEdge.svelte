<script lang="ts">
  // Every arrow of the graph, on the way that routes.ts gave it. The arrow into a step that runs only if the step
  // before it succeeded differs from the plain arrow by its shape and its words, not by a colour: a thick line, a
  // closed head and a badge with a check mark. Hovering the line or the badge says the rule in full. Where the step
  // was skipped or is held, the badge says why. The words stand on short lines, one under the other, because the gap
  // between two steps is narrow.
  import { BaseEdge, EdgeLabel } from '@xyflow/svelte';
  import { requiresWords } from './requires';

  export let id: string;
  export let markerEnd: string | undefined = undefined;
  export let style: string | undefined = undefined;
  export let label: string | undefined = undefined;
  export let data: { requires: boolean; path: string; labelX: number; labelY: number };

  const words = 'block w-min rounded-in border border-line-strong bg-ink-900 px-1.5 text-center text-xs leading-tight text-fg';
</script>

{#if data.requires}<g data-requires-edge><title>{requiresWords.tooltip}</title><BaseEdge {id} path={data.path} {markerEnd} {style} /></g>{:else}<BaseEdge {id} path={data.path} {markerEnd} {style} />{/if}
{#if label || data.requires}
  <EdgeLabel x={data.labelX} y={data.labelY} style="background: transparent; padding: 0">
    {#if label}<span data-edge-reason title={data.requires ? requiresWords.tooltip : undefined} class={words}>{label}</span>
    {:else}<span data-requires-badge title={requiresWords.tooltip} class={words}><span class="whitespace-nowrap">{requiresWords.check} must</span> succeed</span>{/if}
  </EdgeLabel>
{/if}
