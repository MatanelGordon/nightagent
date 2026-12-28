<script lang="ts">
  import Icon from './Icon.svelte';
  import { overlay } from './modal';

  export let label: string;
  export let title: string;
  export let text = '';
  export let icon = 'info';
  let open = false;
  let trigger: HTMLButtonElement;

  function close() {
    open = false;
    trigger.focus();
  }
</script>

<span class="relative inline-block">
  <button bind:this={trigger} type="button" class="btn-icon" aria-label={label} aria-expanded={open} aria-haspopup="dialog" on:click={() => open = !open}>
    <Icon name={icon} />
  </button>
  {#if open}
    <span use:overlay={{ onescape: close }} class="float absolute right-0 top-9 z-30 block w-[264px] p-3 text-left text-xs text-muted" role="dialog" aria-label={title}>
      {#if text}<span>{text}</span>{/if}<slot />
    </span>
  {/if}
</span>
