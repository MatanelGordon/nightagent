<script lang="ts">
  import type { Route } from '../lib/router';
  import PhoneTabs from './PhoneTabs.svelte';
  import Rail from './Rail.svelte';
  import TopBar from './TopBar.svelte';

  export let route: Route;
</script>

<a href="#main" class="fixed left-3 top-3 z-[100] -translate-y-20 rounded-ctl bg-accent px-3 py-2 font-semibold text-accent-ink focus:translate-y-0">Skip to content</a>
<div class="min-h-screen tab:grid tab:grid-cols-[64px_minmax(0,1fr)] desk:grid-cols-[232px_minmax(0,1fr)]">
  <Rail {route} />
  <div class="min-w-0 pb-16 tab:pb-0">
    <TopBar {route} />
    <main id="main" class="min-w-0 px-4 py-5 tab:px-6 tab:py-6" tabindex="-1" aria-busy="false">
      <slot />
    </main>
  </div>
</div>
<PhoneTabs {route} />
