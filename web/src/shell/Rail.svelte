<script lang="ts">
  import { firstPage, type Route } from '../lib/router';
  import Icon from '../lib/ui/Icon.svelte';
  import { moreNavigation, primaryNavigation } from './navigation';

  export let route: Route;
  export let online: boolean | undefined = undefined;

  // The narrow rail shows icons alone, so each one carries its name as a tooltip.
  // The logo opens a hidden page. It stays a link, so a modified or middle click still follows it; the sheep load only on a press.
  // data-overlay tells the leave guards of pages with unsaved work that a plain press leaves nothing behind.
  function logo(event: MouseEvent) {
    if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    event.preventDefault();
    void import('../sheep/open').then((sheep) => sheep.openSheep()).catch(() => { window.location.hash = firstPage; });
  }

  $: service = `Service ${online === undefined ? 'checking' : online ? 'online' : 'offline'}`;
</script>

<aside class="hidden border-r border-line bg-ink-850 tab:sticky tab:top-0 tab:flex tab:h-screen tab:flex-col tab:gap-6 tab:px-3 tab:py-4" aria-label="Main">
  <a href={firstPage} class="flex h-9 items-center gap-2.5 px-1.5" aria-label="NightAgent" title="NightAgent" data-overlay on:click={logo}>
    <span class="grid size-8 place-items-center rounded-[max(0px,calc(var(--radius-panel)-1px))] border border-accent/35 bg-accent/15 text-fg"><Icon name="moon-mark" size="size-5" /></span>
    <span class="hidden font-display text-base font-bold tracking-tight desk:inline">NightAgent</span>
  </a>
  <nav class="flex flex-col gap-0.5">
    {#each primaryNavigation as item}
      <a class="rail-link" href={item.href} aria-current={route.section === item.section ? 'page' : undefined} aria-label={item.label} title={item.label}>
        <Icon name={item.icon} /><span class="hidden desk:inline">{item.label}</span>
      </a>
    {/each}
  </nav>
  <div class="mt-auto flex flex-col gap-1">
    {#each moreNavigation as item}
      <a class="rail-link" href={item.href} aria-current={route.section === item.section ? 'page' : undefined} aria-label={item.label} title={item.label}>
        <Icon name={item.icon} /><span class="hidden desk:inline">{item.label}</span>
      </a>
    {/each}
    <p class="flex h-8 items-center gap-2 px-2.5 text-xs text-faint" title={service}><i class={`dot ${online === undefined ? 'bg-faint' : online ? 'bg-ok' : 'bg-bad'}`}></i><span class="sr-only desk:not-sr-only">{service}</span></p>
  </div>
</aside>
