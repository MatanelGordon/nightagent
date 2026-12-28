<script lang="ts">
  import { tick } from 'svelte';
  import HintedAction from './HintedAction.svelte';
  import Icon from './Icon.svelte';
  import { overlay } from './modal';

  // An entry with href is a link; a disabled one is a button, with its reason as tooltip.
  type MenuItem = { label: string; icon?: string; disabled?: boolean; reason?: string } & ({ value: string } | { href: string });
  export let label: string;
  export let hint = '';
  // The trigger is three vertical dots instead of the label, and the menu hangs from its right edge.
  export let dots = false;
  export let items: MenuItem[] = [];
  export let onselect: (value: string) => void = () => undefined;

  let open = false;
  let root: HTMLDivElement;
  let trigger: HTMLButtonElement;
  let menu: HTMLDivElement;
  let active = 0;
  const entry = 'flex min-h-9 w-full items-center gap-2 whitespace-nowrap rounded-ctl px-2.5 text-left text-muted hover:bg-ink-700 hover:text-fg disabled:cursor-not-allowed disabled:opacity-50 max-tab:min-h-11';

  const focusActive = () => menu.querySelectorAll<HTMLElement>('[role=menuitem]')[active]?.focus();

  async function toggle() {
    open = !open;
    if (open) {
      active = Math.max(0, items.findIndex(item => !item.disabled));
      await tick();
      focusActive();
    }
  }

  function close() {
    open = false;
    trigger.focus();
  }

  function leave(target: EventTarget | null) {
    if (open && target instanceof Node && !root.contains(target)) open = false;
  }

  function keydown(event: KeyboardEvent) {
    if (!open) return;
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
    focusActive();
  }
</script>

<svelte:window on:keydown={keydown} on:click={(event) => leave(event.target)} />
<!-- A click on nothing moves the focus nowhere (relatedTarget is null): the click itself closes the menu then. -->
<div bind:this={root} class="relative inline-flex" on:focusout={(event) => leave(event.relatedTarget)}>
  <HintedAction {hint}>
    <button bind:this={trigger} type="button" class={dots ? 'btn-icon max-tab:size-11' : 'btn-quiet'} aria-label={label} title={dots ? label : undefined} aria-haspopup="menu" aria-expanded={open} on:click={toggle}>
      {#if dots}<Icon name="more" size="rotate-90" />{:else}{label}<Icon name="chevron" size="size-3.5" />{/if}
    </button>
  </HintedAction>
  {#if open}
    <div bind:this={menu} use:overlay={{ onescape: close }} class="float absolute top-full z-30 mt-1 min-w-40 max-w-[calc(100vw-1.5rem)] p-1 {dots ? 'right-0' : 'left-0 desk:left-auto desk:right-0'}" role="menu" aria-label={label}>
      {#each items as item}
        {#if 'href' in item && !item.disabled}
          <!-- The link is followed after this click, so the menu may not take it away before. -->
          <a class={entry} role="menuitem" href={item.href} on:click={() => setTimeout(() => open = false)}>{#if item.icon}<Icon name={item.icon} />{/if}{item.label}</a>
        {:else}
          <button
            type="button"
            class={entry}
            role="menuitem"
            disabled={item.disabled}
            title={item.disabled ? item.reason || undefined : undefined}
            on:click={() => { close(); if ('value' in item) onselect(item.value); }}
          >{#if item.icon}<Icon name={item.icon} />{/if}{item.label}</button>
        {/if}
      {/each}
    </div>
  {/if}
</div>
