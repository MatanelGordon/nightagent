<script lang="ts">
  import IconButton from './IconButton.svelte';

  export let message: string;
  export let tone: 'info' | 'success' | 'error' = 'info';
  export let ondismiss: () => void = () => undefined;

  function keydown(event: KeyboardEvent) {
    if (event.key === 'Escape') ondismiss();
  }
</script>

<svelte:window on:keydown={keydown} />
<div class="float fixed right-4 top-16 z-50 flex max-w-[min(360px,calc(100vw-2rem))] items-center gap-3 px-3 py-2" role={tone === 'error' ? 'alert' : 'status'}>
  <i class={`dot ${tone === 'error' ? 'bg-bad' : tone === 'success' ? 'bg-ok' : 'bg-info'}`} aria-hidden="true"></i>
  <p class="min-w-0 flex-1">{message}</p>
  <slot />
  <IconButton label="Dismiss message" icon="x" onclick={ondismiss} />
</div>
