<script lang="ts">
  import Icon from './Icon.svelte';

  export let label: string;
  export let title: string;
  export let text = '';
  export let icon = 'info';
  let open = false;

  function keydown(event: KeyboardEvent) {
    if (open && event.key === 'Escape') open = false;
  }
</script>

<svelte:window on:keydown={keydown} />
<span class="relative inline-block">
  <button type="button" class="btn-icon" aria-label={label} aria-expanded={open} aria-haspopup="dialog" on:click={() => open = !open}>
    <Icon name={icon} />
  </button>
  {#if open}
    <span class="float absolute right-0 top-9 z-30 block w-[264px] p-3 text-left text-[12.5px] text-muted" role="dialog" aria-label={title}>
      {#if text}<span>{text}</span>{/if}<slot />
    </span>
  {/if}
</span>
