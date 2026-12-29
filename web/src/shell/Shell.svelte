<script lang="ts">
  import { onMount } from 'svelte';
  import { readStatus } from '../lib/page-reads';
  import { settingsAddress } from '../lib/router';
  import type { Route } from '../lib/router';
  import { isTime, type Run, type StatusResponse } from '../lib/timeline/run-data';
  import PhoneTabs from './PhoneTabs.svelte';
  import Rail from './Rail.svelte';
  import TopBar from './TopBar.svelte';

  export let route: Route;
  let status: StatusResponse | null = null;
  let online: boolean | undefined;

  // Kept over a failed read, so the warning does not go and come back.
  let atRisk = false;
  let riskHeight = 0;

  async function loadStatus() {
    try {
      const next = await readStatus();
      if (!active) return;
      status = next;
      atRisk = !!next.data_at_risk;
      online = next.healthy;
    } catch {
      if (!active) return;
      status = null;
      online = false;
    }
  }

  let active = true;

  onMount(() => {
    active = true;
    let stopped = false;
    let timer: number | undefined;
    async function poll() {
      if (!document.hidden) await loadStatus();
      if (!stopped) timer = window.setTimeout(poll, 1_500);
    }
    void poll();
    return () => {
      active = false;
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

<a href={route.hash} class="fixed left-3 top-3 z-[100] inline-flex min-h-11 -translate-y-20 items-center rounded-ctl bg-accent px-3 py-2 font-semibold text-accent-ink focus:translate-y-0" on:click={skip}>Skip to content</a>
<div class="min-h-screen tab:grid tab:grid-cols-[64px_minmax(0,1fr)] desk:grid-cols-[232px_minmax(0,1fr)]">
  <Rail {route} {online} />
  <div class="min-w-0 pb-16 tab:pb-0" style:--banner={`${atRisk ? riskHeight : 0}px`}>
    <TopBar {route} run={activeRun} />
    {#if atRisk}<p role="status" data-risk bind:offsetHeight={riskHeight} class="border-b border-bad/40 bg-bad/10 px-4 py-2 text-sm text-bad">The Data folder is outside the volume. Its files are lost when the container is made again. <a class="link underline" href={settingsAddress('folders')}>Folders &amp; history</a></p>{/if}
    <main id="main" class="page-container" tabindex="-1" aria-busy="false">
      <slot />
    </main>
  </div>
</div>
<PhoneTabs {route} />
