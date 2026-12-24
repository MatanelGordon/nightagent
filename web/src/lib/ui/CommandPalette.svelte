<script lang="ts">
  import { tick } from 'svelte';
  import Icon from './Icon.svelte';

  type CommandItem = { label: string; href: string; keywords?: string };
  export let open = false;
  export let items: CommandItem[] = [];
  export let onclose: () => void = () => undefined;
  export let onnavigate: (href: string) => void = () => undefined;

  let query = '';
  let active = 0;
  let input: HTMLInputElement;
  let wasOpen = false;
  $: filtered = items.filter(item => `${item.label} ${item.keywords ?? ''}`.toLowerCase().includes(query.trim().toLowerCase()));
  $: if (open && !wasOpen) {
    wasOpen = true;
    query = '';
    active = 0;
    tick().then(() => input?.focus());
  } else if (!open) {
    wasOpen = false;
  }
  $: if (active >= filtered.length) active = Math.max(0, filtered.length - 1);

  function choose(item: CommandItem | undefined) {
    if (!item) return;
    onnavigate(item.href);
    onclose();
  }

  function keydown(event: KeyboardEvent) {
    if (!open) return;
    if (event.key === 'Escape') { event.preventDefault(); onclose(); return; }
    if (event.key === 'ArrowDown') active = filtered.length ? (active + 1) % filtered.length : 0;
    else if (event.key === 'ArrowUp') active = filtered.length ? (active - 1 + filtered.length) % filtered.length : 0;
    else if (event.key === 'Home') active = 0;
    else if (event.key === 'End') active = Math.max(0, filtered.length - 1);
    else if (event.key === 'Enter') { event.preventDefault(); choose(filtered[active]); return; }
    else return;
    event.preventDefault();
  }
</script>

{#if open}
  <div class="fixed inset-0 z-50 bg-black/55 px-4 pt-[12vh]" on:click={(event) => event.target === event.currentTarget && onclose()} role="presentation">
    <div class="float mx-auto max-w-[620px] overflow-hidden" role="dialog" aria-modal="true" aria-label="Command palette">
      <label class="flex h-12 items-center gap-2 border-b border-line px-3" for="command-palette-query">
        <Icon name="search" />
        <input
          bind:this={input}
          bind:value={query}
          id="command-palette-query"
          class="min-w-0 flex-1 bg-transparent text-[14px] text-fg outline-none placeholder:text-faint"
          role="combobox"
          aria-label="Go to a page"
          aria-controls="command-palette-results"
          aria-expanded="true"
          aria-activedescendant={filtered[active] ? `command-${active}` : undefined}
          placeholder="Go to a run, step, page…"
          on:keydown={keydown}
        >
        <span class="kbd">Esc</span>
      </label>
      <div id="command-palette-results" class="max-h-[50vh] overflow-y-auto p-1.5" role="listbox">
        {#each filtered as item, index}
          <button
            id={`command-${index}`}
            type="button"
            class={`flex h-9 w-full items-center rounded-ctl px-3 text-left text-muted hover:bg-ink-700 hover:text-fg${index === active ? ' bg-ink-700' : ''}`}
            role="option"
            aria-selected={index === active}
            on:mouseenter={() => active = index}
            on:click={() => choose(item)}
          >{item.label}</button>
        {:else}
          <p class="px-3 py-6 text-center text-muted">No matching page</p>
        {/each}
      </div>
    </div>
  </div>
{/if}
