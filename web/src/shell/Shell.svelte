<script lang="ts">
  import { onMount } from 'svelte';
  import type { Route } from '../lib/router';
  import { getStatus, isTime, type Run, type StatusResponse } from '../lib/timeline/run-data';
  import PhoneTabs from './PhoneTabs.svelte';
  import Rail from './Rail.svelte';
  import TopBar from './TopBar.svelte';

  export let route: Route;
  let status: StatusResponse | null = null;
  let online: boolean | undefined;

  async function loadStatus() {
    try {
      status = await getStatus();
      online = status.healthy;
    } catch {
      status = null;
      online = false;
    }
  }

  onMount(() => {
    let stopped = false;
    let timer: number | undefined;
    async function poll() {
      await loadStatus();
      if (!stopped) timer = window.setTimeout(poll, 1_500);
    }
    void poll();
    return () => {
      stopped = true;
      if (timer !== undefined) window.clearTimeout(timer);
    };
  });

  $: activeRun = status?.runs.filter((run: Run) => !isTime(run.finished)).at(-1) ?? null;

  function skip(event: MouseEvent) {
    event.preventDefault();
    document.querySelector<HTMLElement>('#main')?.focus();
  }
</script>

<a href={route.hash} class="fixed left-3 top-3 z-[100] -translate-y-20 rounded-ctl bg-accent px-3 py-2 font-semibold text-accent-ink focus:translate-y-0" on:click={skip}>Skip to content</a>
<div class="min-h-screen tab:grid tab:grid-cols-[64px_minmax(0,1fr)] desk:grid-cols-[232px_minmax(0,1fr)]">
  <Rail {route} {online} />
  <div class="min-w-0 pb-16 tab:pb-0">
    <TopBar {route} run={activeRun} />
    <main id="main" class="min-w-0 px-4 py-5 tab:px-6 tab:py-6" tabindex="-1" aria-busy="false">
      <slot />
    </main>
  </div>
</div>
<PhoneTabs {route} />
