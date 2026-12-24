<script lang="ts">
  import { Handle, Position } from '@xyflow/svelte';
  import type { UseNodeData } from './model-canvas';
  import { missingUse } from './model-utils';

  export let data: UseNodeData;
  $: warning = missingUse(data.use);
</script>

<div class:warning={!data.owner} class:wide={data.wide} class="model-canvas-node">
  <span class="font-semibold">{data.use.label}</span>
  {#if !data.owner}<span class="model-canvas-subtext text-warn">{warning.effect}</span>{/if}
</div>
<Handle type="target" position={Position.Left} class={`model-handle ${data.locked ? 'handle-locked' : ''}`} aria-label={`Connect ${data.use.label}`} />
