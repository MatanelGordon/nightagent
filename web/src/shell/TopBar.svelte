<script lang="ts">
  import type { Route } from '../lib/router';
  import { paletteRoutes } from '../lib/router';
  import CommandPalette from '../lib/ui/CommandPalette.svelte';
  import Icon from '../lib/ui/Icon.svelte';
  import IconButton from '../lib/ui/IconButton.svelte';

  export let route: Route;
  let paletteOpen = false;

  function keydown(event: KeyboardEvent) {
    if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === 'k') {
      event.preventDefault();
      paletteOpen = true;
    }
  }

  function navigate(href: string) {
    window.location.hash = href;
  }
</script>

<svelte:window on:keydown={keydown} />
<header class="sticky top-0 z-20 flex h-[52px] items-center gap-3 border-b border-line bg-ink-900/90 px-4 backdrop-blur tab:px-6">
  <div class="min-w-0 flex-1">
    <p class="truncate text-[15px] font-semibold" data-page-title>{route.title}</p>
  </div>
  <button type="button" class="hidden h-8 w-[300px] items-center gap-2 rounded-ctl border border-line bg-ink-950/60 px-2.5 text-[13px] text-faint hover:border-line-strong desk:flex" aria-label="Open command palette" on:click={() => paletteOpen = true}>
    <Icon name="search" /><span class="flex-1 text-left">Go to a run, step, page…</span><span class="kbd">⌘K</span>
  </button>
  <a href="#run/2026-12-21_2239" class="hidden h-8 items-center gap-2 rounded-full border border-line px-3 text-[12px] hover:border-line-strong tab:flex" aria-label="Open active run 2026-12-21_2239, 3 of 5 steps">
    <i class="dot animate-pulse bg-info"></i><span class="font-mono">2026-12-21_2239</span><span class="text-faint">3/5</span><Icon name="pause" size="size-3.5" />
  </a>
  <div class="flex desk:hidden">
    <IconButton label="Search" icon="search" onclick={() => paletteOpen = true} />
    <IconButton label="More" icon="more" onclick={() => window.location.hash = '#settings'} />
  </div>
</header>

<CommandPalette open={paletteOpen} items={paletteRoutes} onclose={() => paletteOpen = false} onnavigate={navigate} />
