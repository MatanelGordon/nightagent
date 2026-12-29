<script lang="ts">
  // The error banner of a page or a section: what went wrong and, where it helps, one way out.
  // An error of one field stays under its input and is not a banner.
  import Button from './Button.svelte';

  export let action = '';
  export let onclick: ((event: MouseEvent) => void) | undefined = undefined;
  let className = '';
  export { className as class };
</script>

<div class={`rounded-panel border border-bad/40 bg-bad/10 px-4 py-3 text-bad ${className}`.trim()} role="alert">
  <slot />
  {#if action || $$slots.actions}
    <div class="mt-3 flex flex-wrap gap-2">{#if action}<Button label={action} {onclick} />{/if}<slot name="actions" /></div>
  {/if}
</div>
