<script context="module" lang="ts">
  let count = 0;
</script>

<script lang="ts">
  // A question on top of the page. Mark the safe answer with data-autofocus; Escape means the same as it.
  import IconButton from './IconButton.svelte';
  import { modal } from './modal';

  export let confirm = '';
  export let cancel = 'Cancel';
  export let danger = false;
  export let busy = false;
  export let disabled = false;
  // error: why the answer failed. The question stays open for another try. The slot details comes after it.
  export let error = '';
  export let onconfirm: (() => void) | undefined = undefined;

  export let title: string;
  export let onclose: () => void;

  // role: a question that waits for an answer is an alertdialog; a picker or a viewer is a dialog.
  export let role: 'dialog' | 'alertdialog' = 'alertdialog';
  // closeLabel: the name of a close button beside the title. Without it there is none.
  export let closeLabel = '';
  export let width = 'max-w-[460px]';
  let klass = '';
  export { klass as class };

  const id = `dialog-title-${++count}`;
</script>

<div class={`fixed inset-0 z-[60] grid place-items-center overflow-y-auto bg-black/60 p-4 ${klass}`}>
  <div use:modal={{ onescape: () => { if (!busy) onclose(); } }} class={`float w-full p-4 outline-none ${width}`} {role} aria-modal="true" aria-labelledby={id} tabindex="-1">
    {#if closeLabel}<div class="flex items-center justify-between gap-2"><h2 {id} class="min-w-0 break-words text-base font-semibold">{title}</h2><IconButton label={closeLabel} icon="x" onclick={() => { if (!busy) onclose(); }} /></div>
    {:else}<h2 {id} class="break-words text-base font-semibold">{title}</h2>{/if}
    <slot />
    {#if error}<p class="mt-3 break-words rounded-panel border border-bad/40 bg-bad/10 p-3 text-bad" role="alert">{error}</p>{/if}
    <slot name="details" />
    {#if $$slots.actions || onconfirm}<div class="mt-5 flex flex-wrap items-center justify-end gap-2"><slot name="actions">
      {#if onconfirm}
        <button type="button" class="btn" data-autofocus disabled={busy} on:click={onclose}>{cancel}</button>
        <button type="button" class={danger ? 'btn-danger' : 'btn-primary'} disabled={busy || disabled} on:click={onconfirm}>{confirm}</button>
      {/if}
    </slot></div>{/if}
  </div>
</div>
