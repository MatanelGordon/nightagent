<script lang="ts">
  import { afterUpdate, beforeUpdate } from 'svelte';
  import Breadcrumb from '../lib/ui/Breadcrumb.svelte';
  import { words } from '../lib/words';
  import { plural } from '../lib/format';
  import type { Route } from '../lib/router';
  import { navigateHash } from '../lib/router';
  import { isTerminal, type Run } from '../lib/timeline/run-data';
  import Icon from '../lib/ui/Icon.svelte';
  import IconButton from '../lib/ui/IconButton.svelte';
  import { pageAction } from './navigation';

  export let route: Route;
  export let run: Run | null = null;

  // From the page, not from what its address names: Prompts and Activity name a run too.
  $: crumbs = (route.id === 'run' || route.id === 'night') ? [{ label: words.runs, href: '#runs' }]
    : ['step', 'report', 'page'].includes(route.id) ? [{ label: words.runs, href: '#runs' }, { label: route.params.run || words.run, href: `#run/${encodeURIComponent(route.params.run)}` }]
    : route.id.startsWith('schedule-') || route.id === 'schedule' ? [{ label: words.schedules, href: '#schedules' }] : [];

  // A step, its report and its page are named by the step, a run by its id; every other page by its own name.
  $: current = ['step', 'report', 'page'].includes(route.id) && route.params.step ? route.params.step
    : route.id === 'run' && route.params.run ? route.params.run : route.title;

  $: action = pageAction(route);

  // The page that the action opens has no action of its own. The link goes while it has the focus, so the focus
  // goes on to that page and is not lost, unless the page has taken it.
  let opener: HTMLAnchorElement | null = null;
  let focused = false;
  beforeUpdate(() => { focused = !!opener && document.activeElement === opener; });
  afterUpdate(() => {
    if (focused && !opener && document.activeElement === document.body) document.querySelector<HTMLElement>('#main')?.focus({ preventScroll: true });
    focused = false;
  });

  $: done = run?.steps.filter((step) => isTerminal(step.status)).length ?? 0;
</script>

<header class="sticky top-0 z-20 flex h-[52px] items-center gap-3 border-b border-line bg-ink-900/90 px-4 backdrop-blur tab:px-6">
  <div class="min-w-0 flex-1">
    {#if crumbs.length}<Breadcrumb items={crumbs} {current} />{:else}<p class="truncate text-base font-semibold" data-page-title>{route.title}</p>{/if}
  </div>
  {#if run}
    <a href={`#run/${encodeURIComponent(run.id)}`} class="hidden h-control items-center gap-2 rounded-full border border-line px-3 text-xs hover:border-line-strong tab:flex" aria-label={`Open active run ${run.id}, ${done} of ${plural(run.steps.length, 'step')}`}>
      <i class="dot animate-pulse bg-running"></i><span class="font-mono">{run.id}</span><span class="text-faint">{done}/{run.steps.length}</span><Icon name={run.paused ? 'play' : 'pause'} size="size-3.5" />
    </a>
  {/if}
  <!-- Last before Settings, so that the pill is left of it and the action never moves. -->
  {#if action}<a bind:this={opener} href={action.href} class="btn-primary flex-none max-tab:min-h-11" data-page-action><Icon name="plus" />{action.label}</a>{/if}
  <!-- On a phone Settings is behind the More entry of the bottom bar, and from the desktop width the rail names it. -->
  <div class="hidden tab:flex desk:hidden" data-top-settings>
    <IconButton label={words.settings} icon="settings" onclick={() => navigateHash('#settings')} />
  </div>
</header>
