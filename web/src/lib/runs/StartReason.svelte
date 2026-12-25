<script lang="ts">
  import { startReason, type StartState } from './index';

  export let state: StartState | undefined = undefined;

  $: reason = startReason(state);
</script>

{#if reason}<p class="text-[12px] text-muted">{reason}{#if state?.code === 'nothing_scheduled'}{' · '}<a class="text-info hover:underline" href="#prompts/add">Add a prompt</a>{/if}</p>{/if}
