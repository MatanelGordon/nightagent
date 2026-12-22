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
  <div class="fixed inset-y-0 right-0 z-40 w-full border-l border-line bg-ink-850 p-4 shadow-float tab:w-[420px]" role="dialog" aria-modal="true" aria-label={title}>
    <header class="mb-4 flex h-9 items-center justify-between">
      <h2 class="text-[15px] font-semibold">{title}</h2>
      <IconButton label="Close" icon="x" onclick={onclose} />
    </header>
    <slot />
  </div>
{/if}
