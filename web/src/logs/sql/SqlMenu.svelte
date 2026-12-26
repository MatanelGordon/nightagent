<script lang="ts">
  type Item = { label: string; detail?: string; value: string };
  export let name: string;
  export let label: string;
  export let items: Item[] = [];
  export let empty = '';
  export let align: 'start' | 'end' = 'start';
  export let onselect: (value: string) => void = () => undefined;

  let open = false;

  function close(focus = false) {
    open = false;
    if (focus) document.querySelector<HTMLButtonElement>(`[data-log="sql-${name}"]`)?.focus();
  }

  function keydown(event: KeyboardEvent) {
    if (!open) return;
    if (event.key === 'Escape') { event.preventDefault(); close(true); }
  }
</script>

<svelte:window on:keydown={keydown} />
<div class="relative inline-block">
  <button type="button" class="btn-quiet" data-log={`sql-${name}`} aria-haspopup="menu" aria-expanded={open} aria-controls={`logs-sql-${name}`} on:click={() => { open = !open; }}>
    {label}<span aria-hidden="true" class="text-faint">⌄</span>
  </button>
  {#if open}
    <div id={`logs-sql-${name}`} role="menu" aria-label={label} class:!left-auto={align === 'end'} class:!right-0={align === 'end'} class="float absolute left-0 top-9 z-30 grid max-h-[min(60vh,440px)] w-[min(520px,calc(100vw-32px))] gap-0.5 overflow-auto p-1.5">
      {#if items.length}
        {#each items as item, index}
          <button type="button" role="menuitem" data-log={`sql-${name === 'examples' ? 'example' : name === 'recent' ? 'recent-item' : item.value}`} data-n={index} class="grid min-h-9 max-tab:min-h-11 min-w-0 gap-0.5 rounded-ctl px-2.5 py-2 text-left hover:bg-ink-700" on:click={() => { onselect(item.value); close(); }}>
            <span class="font-medium text-fg">{item.label}</span>
            {#if item.detail}<code class="truncate font-mono text-xs text-faint" aria-hidden="true">{item.detail}</code>{/if}
          </button>
        {/each}
      {:else}<p class="m-0 px-2.5 py-2 text-muted">{empty}</p>{/if}
    </div>
  {/if}
</div>
