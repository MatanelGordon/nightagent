<script lang="ts">
  import { flowStates as states } from '../flow/states';
  import type { FlowState } from '../flow/types';

  export let state: FlowState;
  export let detail = '';
  export let live: 'off' | 'polite' | 'assertive' = 'polite';
</script>

<span class="st" role="status" aria-live={live}>
  <i class={`dot ${states[state].dot}`} aria-hidden="true"></i>
  {states[state].word}{#if detail}{' · '}{detail}{/if}
</span>
