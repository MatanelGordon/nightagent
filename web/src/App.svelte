<script lang="ts">
  import { onMount } from 'svelte';
  import type { ComponentType } from 'svelte';
  import { onRequestFailed } from './lib/api';
  import { createHashRouter, type RouteID } from './lib/router';
  import NoticeHost from './lib/notices/NoticeHost.svelte';
  import IconSprite from './lib/ui/IconSprite.svelte';
  import { installUILog } from './lib/uilog';
  import LogsPage from './pages/logs/LogsPage.svelte';
  import LogsRunPage from './pages/logs/LogsRunPage.svelte';
  import LogsStepPage from './pages/logs/LogsStepPage.svelte';
  import PromptsPage from './pages/prompts/PromptsPage.svelte';
  import ReportsPage from './pages/reports/ReportsPage.svelte';
  import RunPage from './pages/run/RunPage.svelte';
  import RunsPage from './pages/runs/RunsPage.svelte';
  import EditSchedulePage from './pages/schedules/EditSchedulePage.svelte';
  import NewSchedulePage from './pages/schedules/NewSchedulePage.svelte';
  import SchedulePage from './pages/schedules/SchedulePage.svelte';
  import SchedulesPage from './pages/schedules/SchedulesPage.svelte';
  import SettingsPage from './pages/settings/SettingsPage.svelte';
  import StepPage from './pages/step/StepPage.svelte';
  import TonightPage from './pages/tonight/TonightPage.svelte';
  import NightPage from './pages/viewer/NightPage.svelte';
  import PagePage from './pages/viewer/PagePage.svelte';
  import RawPage from './pages/viewer/RawPage.svelte';
  import ReportPage from './pages/viewer/ReportPage.svelte';
  import Shell from './shell/Shell.svelte';

  const router = createHashRouter();
  const pages: Record<RouteID, ComponentType> = {
    tonight: TonightPage, runs: RunsPage, run: RunPage, step: StepPage,
    report: ReportPage, page: PagePage, raw: RawPage, night: NightPage,
    responses: ReportsPage, prompts: PromptsPage, schedules: SchedulesPage,
    'schedule-new': NewSchedulePage, schedule: SchedulePage, 'schedule-edit': EditSchedulePage,
    settings: SettingsPage, logs: LogsPage, 'logs-run': LogsRunPage, 'logs-step': LogsStepPage
  };
  $: route = $router;
  $: page = pages[route.id];
  $: document.title = `${route.title} · NightAgent`;

  onMount(() => {
    const uninstallUILog = installUILog(onRequestFailed);
    router.start();
    return () => {
      router.stop();
      uninstallUILog();
    };
  });
</script>

<IconSprite />
<NoticeHost />
<Shell {route}>
  {#if route.id === 'schedule' || route.id === 'schedule-edit'}
    {#key route.hash}
      <svelte:component this={page} title={route.title} />
    {/key}
  {:else}
    <svelte:component this={page} title={route.title} />
  {/if}
</Shell>
