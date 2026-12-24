<script lang="ts">
  import { Handle, Position } from '@xyflow/svelte';
  import Icon from '../../lib/ui/Icon.svelte';
  import type { ModelNodeData } from './model-canvas';
  import { modelHost, usedFor } from './model-utils';

  export let data: ModelNodeData;
  $: host = modelHost(data.model.fields.url);
  $: variable = data.model.environment.uses ?? '';
  $: accessible = `Open ${data.model.name}, ${data.model.id}, ${usedFor(data.model, data.list)}`;
</script>

<button type="button" class:wide={data.wide} class="nodrag nopan model-canvas-node" aria-label={accessible} title={variable ? `Set by ${variable}.` : undefined} on:click={() => data.onopen(data.model)}>
  <span class="truncate font-semibold" title={data.model.name}>{data.model.name}</span>
  <span class="model-canvas-subtext truncate text-muted" title={host}>{host}</span>
  {#if variable}<span class="absolute right-1.5 top-1 text-faint" aria-hidden="true"><Icon name="lock" size="size-3" /></span>{/if}
</button>
<Handle type="source" position={Position.Right} class={`model-handle ${variable ? 'handle-locked' : ''}`} aria-label={`Connect ${data.model.name}`} />
