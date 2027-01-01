<script context="module" lang="ts">
  import type { RouteID } from './lib/router';
  import type { PageLoader } from './lib/router/page-view';
  import NotFoundPage from './pages/notfound/NotFoundPage.svelte';

  // Each page is fetched when it is first opened, so the first visit downloads only its own page.
  export const pages: Record<RouteID, PageLoader> = {
    runs: () => import('./pages/runs/RunsPage.svelte'),
    run: () => import('./pages/run/RunPage.svelte'),
    step: () => import('./pages/step/StepPage.svelte'),
    report: () => import('./pages/viewer/ReportPage.svelte'),
    page: () => import('./pages/viewer/PagePage.svelte'),
    night: () => import('./pages/run/RunPage.svelte'),
    prompts: () => import('./pages/prompts/PromptsPage.svelte'),
    schedules: () => import('./pages/schedules/SchedulesPage.svelte'),
    'schedule-new': () => import('./pages/schedules/NewSchedulePage.svelte'),
    schedule: () => import('./pages/schedules/SchedulePage.svelte'),
    'schedule-edit': () => import('./pages/schedules/EditSchedulePage.svelte'),
    projects: () => import('./pages/projects/ProjectsPage.svelte'),
    settings: () => import('./pages/settings/SettingsPage.svelte'),
    logs: () => import('./pages/logs/LogsPage.svelte'),
    'logs-run': () => import('./pages/logs/LogsRunPage.svelte'),
    'logs-step': () => import('./pages/logs/LogsStepPage.svelte'),
    // With the app: it is small, and "Loading Page not found…" would be said of a slow one.
    'not-found': async () => ({ default: NotFoundPage })
  };
</script>

<script lang="ts">
  import { onMount } from 'svelte';
  import { onRequestFailed } from './lib/api';
  // With the app and not with the first page that uses it: it must listen before the router does.
  import './lib/ui/leave-guard';
  import { createHashRouter, parseHash } from './lib/router';
  import { createPageView } from './lib/router/page-view';
  import NoticeHost from './lib/notices/NoticeHost.svelte';
  import Button from './lib/ui/Button.svelte';
  import Empty from './lib/ui/Empty.svelte';
  import IconSprite from './lib/ui/IconSprite.svelte';
  import { installUILog } from './lib/uilog';
  import Shell from './shell/Shell.svelte';

  const view = createPageView(pages, parseHash(window.location.hash));
  const router = createHashRouter(window, view.show);
  $: route = $view.route;
  $: document.title = `${(route.id === 'run' || route.id === 'night') ? `${route.params.run} · Runs` : route.title} · NightAgent`;

  onMount(() => {
    const uninstallUILog = installUILog(onRequestFailed);
    router.start();
    return () => {
      router.stop();
      view.stop();
      uninstallUILog();
    };
  });
</script>

<IconSprite />
<NoticeHost />
<Shell {route}>
  {#if $view.failed}
    <!-- No reload by itself: it would lose what the person has not saved. -->
    <Empty state="error" title="This page could not load" description="NightAgent was updated, or the connection was lost.">
      <div class="mt-4"><Button label="Reload the page" variant="primary" onclick={() => window.location.reload()} /></div>
    </Empty>
  {:else if route.id === 'schedule' || route.id === 'schedule-edit'}
    {#key route.hash}
      <svelte:component this={$view.page} title={route.title} />
    {/key}
  {:else}
    <svelte:component this={$view.page} title={route.title} />
  {/if}
</Shell>
{#if $view.slow}
  <p class="float fixed left-1/2 top-16 z-40 -translate-x-1/2 px-3 py-2 text-sm" role="status">Loading {$view.slow}…</p>
{/if}
