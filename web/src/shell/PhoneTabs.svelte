<script lang="ts">
  import type { Route } from '../lib/router';
  import Icon from '../lib/ui/Icon.svelte';
  import { primaryNavigation } from './navigation';

  export let route: Route;
</script>

<nav class="fixed inset-x-0 bottom-0 z-30 flex h-16 border-t border-line bg-ink-850/95 pb-[env(safe-area-inset-bottom)] backdrop-blur tab:hidden" aria-label="Main">
  {#each primaryNavigation as item}
    <a class="tabbar-link" href={item.href} aria-current={route.section === item.section ? 'page' : undefined}>
      <Icon name={item.icon} size="size-5" />{item.label}
    </a>
  {/each}
  <a class="tabbar-link" href="#settings" aria-current={primaryNavigation.some((item) => item.section === route.section) ? undefined : 'page'}>
    <Icon name="more" size="size-5" />More
  </a>
</nav>
