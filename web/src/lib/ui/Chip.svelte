<script lang="ts">
  import Icon from './Icon.svelte';

  export let label: string;
  export let pressed: boolean | undefined = undefined;
  export let removable = false;
  export let ontoggle: (() => void) | undefined = undefined;
  export let onremove: (() => void) | undefined = undefined;
</script>

<span class="inline-flex items-center">
  <button type="button" class="chip" aria-pressed={pressed} on:click={ontoggle}>{label}</button>
  {#if removable}
    <button type="button" class="chip-x -ml-7 grid size-7 place-items-center text-faint hover:text-fg" aria-label={`Remove ${label}`} on:click={onremove}>
      <Icon name="x" size="size-3" />
    </button>
  {/if}
</span>
