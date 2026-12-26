<script lang="ts">
  import { flowStates as states } from '../flow/states';
  import Icon from './Icon.svelte';
  import type { FlowState } from '../flow/types';

  export let state: FlowState;
  export let detail = '';
  export let live: 'off' | 'polite' | 'assertive' = 'polite';
</script>

<span class={`st rounded-full px-2 py-0.5 font-medium ${states[state].pill}`} role="status" aria-live={live}>
  <Icon name={states[state].icon} size="size-3.5" />
  {states[state].word}{#if detail}{' · '}{detail}{/if}
</span>
