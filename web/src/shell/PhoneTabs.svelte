<script lang="ts">
  import type { Route } from '../lib/router';
  import Icon from '../lib/ui/Icon.svelte';
  import Sheet from '../lib/ui/Sheet.svelte';
  import { moreNavigation, primaryNavigation } from './navigation';

  export let route: Route;

  // More lists the pages of the desktop rail that have no place in the bar. It closes when the page changes.
  let more = false;
</script>

<svelte:window on:hashchange={() => more = false} />

<nav data-notice-floor class="fixed inset-x-0 bottom-0 z-30 flex h-16 border-t border-line bg-ink-850/95 pb-[env(safe-area-inset-bottom)] backdrop-blur tab:hidden" aria-label="Main">
  {#each primaryNavigation as item}
    <a class="tabbar-link" href={item.href} aria-current={route.section === item.section ? 'page' : undefined}>
      <Icon name={item.icon} size="size-5" />{item.label}
    </a>
  {/each}
  <button type="button" class="tabbar-link" aria-haspopup="dialog" aria-expanded={more} aria-current={moreNavigation.some((item) => item.section === route.section) ? 'page' : undefined} on:click={() => more = true}>
    <Icon name="more" size="size-5" />More
  </button>
</nav>
<Sheet open={more} title="More" onclose={() => more = false}>
  <nav class="flex flex-col gap-0.5" aria-label="More pages">
    {#each moreNavigation as item}
      <a class="rail-link h-11" href={item.href} aria-current={route.section === item.section ? 'page' : undefined} on:click={() => more = false}>
        <Icon name={item.icon} />{item.label}
      </a>
    {/each}
  </nav>
</Sheet>
