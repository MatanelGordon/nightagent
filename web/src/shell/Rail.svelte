<script lang="ts">
  import { firstPage, type Route } from '../lib/router';
  import { words } from '../lib/words';
  import Icon from '../lib/ui/Icon.svelte';
  import { primaryNavigation } from './navigation';

  export let route: Route;
  export let online: boolean | undefined = undefined;
</script>

<aside class="hidden border-r border-line bg-ink-850 tab:sticky tab:top-0 tab:flex tab:h-screen tab:flex-col tab:gap-6 tab:px-3 tab:py-4" aria-label="Main">
  <a href={firstPage} class="flex h-9 items-center gap-2.5 px-1.5" aria-label="NightAgent">
    <span class="grid size-8 place-items-center rounded-[max(0px,calc(var(--radius-panel)-1px))] border border-accent/35 bg-accent/15 text-accent"><Icon name="moon-mark" size="size-5" /></span>
    <span class="hidden font-display text-base font-bold tracking-tight desk:inline">NightAgent</span>
  </a>
  <nav class="flex flex-col gap-0.5">
    {#each primaryNavigation as item}
      <a class="rail-link" href={item.href} aria-current={route.section === item.section ? 'page' : undefined} aria-label={item.label}>
        <Icon name={item.icon} /><span class="hidden desk:inline">{item.label}</span>
      </a>
    {/each}
  </nav>
  <div class="mt-auto flex flex-col gap-1">
    <a class="rail-link" href="#settings" aria-current={route.section === 'settings' ? 'page' : undefined} aria-label={words.settings}>
      <Icon name="settings" /><span class="hidden desk:inline">{words.settings}</span>
    </a>
    <p class="flex h-8 items-center gap-2 px-2.5 text-xs text-faint"><i class={`dot ${online === undefined ? 'bg-faint' : online ? 'bg-ok' : 'bg-bad'}`}></i><span class="hidden desk:inline">Service {online === undefined ? 'checking' : online ? 'online' : 'offline'}</span></p>
  </div>
</aside>
