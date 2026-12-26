<script lang="ts">
  import Dialog from './Dialog.svelte';
  import IconButton from './IconButton.svelte';
  import { modal } from './modal';

  export let open = false;
  export let title: string;
  export let dirty = false;
  export let wide = false;
  export let onclose: () => void = () => undefined;

  let confirming = false;
  $: if (!open) confirming = false;

  function close() {
    if (dirty) confirming = true;
    else onclose();
  }

  function discard() {
    confirming = false;
    onclose();
  }
</script>

{#if open}
  <div class="fixed inset-0 z-40 bg-black/50" aria-hidden="true"></div>
  <div use:modal={{ onescape: close }} class={`fixed inset-y-0 right-0 z-50 w-full overflow-y-auto border-l border-line p-4 shadow-float ${wide ? 'bg-ink-900 tab:w-[520px]' : 'bg-ink-850 tab:w-[420px]'}`} role="dialog" aria-modal="true" aria-label={title} tabindex="-1">
    <header class="mb-4 flex min-h-9 items-center justify-between gap-2">
      <h2 class="min-w-0 break-words text-base font-semibold">{title}</h2>
      <IconButton label="Close" icon="x" onclick={close} />
    </header>
    <slot />
  </div>
  {#if confirming}
    <Dialog title="Discard changes?" cancel="Keep editing" confirm="Discard changes" danger onclose={() => confirming = false} onconfirm={discard} />
  {/if}
{/if}
