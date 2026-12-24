<script lang="ts">
  import IconButton from './IconButton.svelte';

  export let open = false;
  export let title: string;
  export let onclose: () => void = () => undefined;

  function keydown(event: KeyboardEvent) {
    if (open && event.key === 'Escape') onclose();
  }
</script>

<svelte:window on:keydown={keydown} />
{#if open}
  <div class="fixed inset-0 z-40 bg-black/50" aria-hidden="true"></div>
  <div class="fixed inset-0 z-50 bg-ink-900 p-4 tab:left-auto tab:w-[520px] tab:border-l tab:border-line" role="dialog" aria-modal="true" aria-label={title}>
    <header class="mb-4 flex h-9 items-center justify-between">
      <h2 class="text-[15px] font-semibold">{title}</h2>
      <IconButton label="Close" icon="x" onclick={onclose} />
    </header>
    <slot />
  </div>
{/if}
