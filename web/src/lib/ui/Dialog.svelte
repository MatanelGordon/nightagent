<script context="module" lang="ts">
  let count = 0;
</script>

<script lang="ts">
  // A question on top of the page. Mark the safe answer with data-autofocus; Escape means the same as it.
  import { modal } from './modal';

  export let confirm = '';
  export let cancel = 'Cancel';
  export let danger = false;
  export let busy = false;
  export let disabled = false;
  // error: why the answer failed. The question stays open for another try.
  export let error = '';
  export let onconfirm: (() => void) | undefined = undefined;

  export let title: string;
  export let onclose: () => void;

  const id = `dialog-title-${++count}`;
</script>

<div class="fixed inset-0 z-[60] grid place-items-center overflow-y-auto bg-black/60 p-4">
  <div use:modal={{ onescape: () => { if (!busy) onclose(); } }} class="float w-full max-w-[460px] p-4 outline-none" role="alertdialog" aria-modal="true" aria-labelledby={id} tabindex="-1">
    <h2 {id} class="break-words text-base font-semibold">{title}</h2>
    <slot />
    {#if error}<p class="mt-3 break-words rounded-panel border border-bad/40 bg-bad/10 p-3 text-bad" role="alert">{error}</p>{/if}
    <div class="mt-5 flex flex-wrap justify-end gap-2"><slot name="actions">
      {#if onconfirm}
        <button type="button" class="btn" data-autofocus disabled={busy} on:click={onclose}>{cancel}</button>
        <button type="button" class={danger ? 'btn-danger' : 'btn-primary'} disabled={busy || disabled} on:click={onconfirm}>{confirm}</button>
      {/if}
    </slot></div>
  </div>
</div>
