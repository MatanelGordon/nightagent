<script lang="ts">
  import { tick } from 'svelte';
  import Icon from './Icon.svelte';

  type MenuItem = { value: string; label: string; disabled?: boolean };
  export let label: string;
  export let hint = '';
  export let items: MenuItem[] = [];
  export let onselect: (value: string) => void = () => undefined;

  let open = false;
  let menu: HTMLDivElement;
  let active = 0;

  async function toggle() {
    open = !open;
    if (open) {
      active = Math.max(0, items.findIndex(item => !item.disabled));
      await tick();
      menu.querySelectorAll<HTMLButtonElement>('[role=menuitem]')[active]?.focus();
    }
  }

  function choose(item: MenuItem) {
    if (item.disabled) return;
    onselect(item.value);
    open = false;
  }

  function keydown(event: KeyboardEvent) {
    if (!open) return;
    if (event.key === 'Escape') { open = false; return; }
    const enabled = items.map((item, index) => ({ item, index })).filter(({ item }) => !item.disabled);
    if (enabled.length === 0) return;
    const current = enabled.findIndex(({ index }) => index === active);
    let target = current;
    if (event.key === 'ArrowDown') target = (current + 1) % enabled.length;
    else if (event.key === 'ArrowUp') target = (current - 1 + enabled.length) % enabled.length;
    else if (event.key === 'Home') target = 0;
    else if (event.key === 'End') target = enabled.length - 1;
    else return;
    event.preventDefault();
    active = enabled[target].index;
    menu.querySelectorAll<HTMLButtonElement>('[role=menuitem]')[active]?.focus();
  }
</script>

<svelte:window on:keydown={keydown} />
<div class="relative inline-flex flex-col items-start">
  <button type="button" class="btn-quiet" aria-label={label} aria-haspopup="menu" aria-expanded={open} on:click={toggle}>
    {label}<Icon name="chevron" size="size-3.5" />
  </button>
  {#if hint}<span class="px-2.5 text-[11px] font-normal text-faint" aria-hidden="true">{hint}</span>{/if}
  {#if open}
    <div bind:this={menu} class="float absolute right-0 top-full z-30 mt-1 min-w-40 p-1" role="menu" aria-label={label}>
      {#each items as item}
        <button
          type="button"
          class="flex h-8 w-full items-center rounded-ctl px-2.5 text-left text-muted hover:bg-ink-700 hover:text-fg"
          role="menuitem"
          disabled={item.disabled}
          on:click={() => choose(item)}
        >{item.label}</button>
      {/each}
    </div>
  {/if}
</div>
