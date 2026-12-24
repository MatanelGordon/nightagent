<script context="module" lang="ts">
  let count = 0;
</script>

<script lang="ts">
  // A question on top of the page. Mark the safe answer with data-autofocus; Escape means the same as it.
  import { modal } from './modal';

  export let title: string;
  export let onclose: () => void;

  const id = `dialog-title-${++count}`;
</script>

<div class="fixed inset-0 z-[60] grid place-items-center overflow-y-auto bg-black/60 p-4">
  <div use:modal={{ onescape: onclose }} class="float w-full max-w-[460px] p-4 outline-none" role="alertdialog" aria-modal="true" aria-labelledby={id} tabindex="-1">
    <h2 {id} class="break-words text-[15px] font-semibold">{title}</h2>
    <slot />
    <div class="mt-5 flex flex-wrap justify-end gap-2"><slot name="actions" /></div>
  </div>
</div>
