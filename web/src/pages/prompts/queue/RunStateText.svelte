<script lang="ts">
  import type { RunState } from '../../../lib/runs/nightly';

  export let state: RunState;
</script>

<span class:text-warn={state.reason}>{state.text}</span>{#if state.reason}<span class="block">{state.reason}</span>{/if}
