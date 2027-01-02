<script lang="ts">
  import { startReason, type StartState } from './index';

  export let state: StartState | undefined = undefined;

  $: reason = startReason(state);
</script>

{#if reason}<p class="text-xs text-muted">{reason}{#if state?.code === 'nothing_scheduled'}{' · '}<a class="link" href="#prompts/add">Add a prompt</a>{/if}</p>{/if}
