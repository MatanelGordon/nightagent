<script lang="ts">
  import type { QueueState } from '../../lib/queue';
  import NothingRunsThem from '../../lib/queue/NothingRunsThem.svelte';
  import type { StartState } from '../../lib/runs';
  import Dialog from '../../lib/ui/Dialog.svelte';

  export let queue: QueueState;
  export let start: StartState | undefined;
  export let onclose: () => void;
  export let onkeep: () => void;
  /** What taking the change back is called: the weekdays of the one line, or the rows that are saved. */
  export let keep = 'Keep the weekdays';
  // onsave goes on with the save, once nothing waits any more.
  export let onsave: () => Promise<void>;
</script>

<Dialog title="Save without a weekday?" {onclose}>
  <div class="mt-2 max-tab:[&_button]:min-h-11">
    <NothingRunsThem {queue} reason="Without a weekday there are no working hours." {start} onstarted={onsave} onmoved={onsave}><button type="button" class="btn" on:click={onkeep}>{keep}</button></NothingRunsThem>
  </div>
  <svelte:fragment slot="actions"><button type="button" class="btn-quiet max-tab:min-h-11" data-autofocus on:click={onclose}>Cancel</button></svelte:fragment>
</Dialog>
