<script lang="ts">
  import IconButton from './IconButton.svelte';
  import { modal, overlay } from './modal';

  export let open = false;
  export let title = '';
  // label: the name of the drawer when its header is its own (slot "header") or says more than the title.
  export let label = '';
  export let wide = false;
  export let onclose: () => void = () => undefined;
  // requestClose: what Escape and the close button ask instead of onclose, for a drawer that may hold unsaved input.
  export let requestClose: (() => void) | undefined = undefined;
  // framed: a header, a body that scrolls and a footer (slot "footer") that stays, in place of one scrolling column.
  export let framed = false;
  // docked: a panel beside the page and not over it. It has no backdrop and does not hold the focus; its place
  // and look come from class, and it has no header or footer of its own: framed, wide, body and the slots
  // "header" and "footer" do nothing for it. In both forms id and the aria attributes it is given go to the panel.
  export let docked = false;
  // node and body: the drawer and its scrolling part, for the owner that moves the focus or scrolls to the top.
  export let node: HTMLElement | null = null;
  export let body: HTMLElement | null = null;
  let klass = '';
  export { klass as class };

  $: close = requestClose ?? onclose;
  $: look = framed ? 'flex min-w-0 flex-col overflow-hidden bg-ink-850 tab:w-[520px]' : `overflow-y-auto p-4 ${wide ? 'bg-ink-900 tab:w-[520px]' : 'bg-ink-850 tab:w-[420px]'}`;
</script>

{#if open && docked}
  <div bind:this={node} use:overlay={{ onescape: close }} {...$$restProps} class={klass} role="dialog" aria-label={label || title || undefined}><slot /></div>
{:else if open}
  <div class="fixed inset-0 z-40 bg-black/50" aria-hidden="true"></div>
  <div bind:this={node} use:modal={{ onescape: close }} {...$$restProps} class={`fixed inset-y-0 right-0 z-50 w-full border-l border-line shadow-float outline-none ${look} ${klass}`} role="dialog" aria-modal="true" aria-label={label || title || undefined} tabindex="-1">
    <slot name="header">
      <header class={`flex items-center justify-between gap-2 ${framed ? 'min-h-14 flex-none border-b border-line px-4' : 'mb-4 min-h-9'}`}>
        <h2 class="min-w-0 break-words text-base font-semibold">{title}</h2>
        <IconButton label="Close" icon="x" onclick={close} />
      </header>
    </slot>
    <div bind:this={body} class={framed ? 'min-h-0 flex-1 overflow-y-auto overflow-x-hidden px-4 py-5 tab:px-5' : 'contents'}><slot /></div>
    <slot name="footer" />
  </div>
{/if}
