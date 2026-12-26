<script lang="ts">
  import { plural } from '../lib/format';
  import type { Route } from '../lib/router';
  import { navigateHash } from '../lib/router';
  import { isTerminal, type Run } from '../lib/timeline/run-data';
  import Icon from '../lib/ui/Icon.svelte';
  import IconButton from '../lib/ui/IconButton.svelte';

  export let route: Route;
  export let run: Run | null = null;

  $: done = run?.steps.filter((step) => isTerminal(step.status)).length ?? 0;
</script>

<header class="sticky top-0 z-20 flex h-[52px] items-center gap-3 border-b border-line bg-ink-900/90 px-4 backdrop-blur tab:px-6">
  <div class="min-w-0 flex-1">
    <p class="truncate text-[15px] font-semibold" data-page-title>{route.title}</p>
  </div>
  {#if run}
    <a href={`#run/${encodeURIComponent(run.id)}`} class="hidden h-8 items-center gap-2 rounded-full border border-line px-3 text-[12px] hover:border-line-strong tab:flex" aria-label={`Open active run ${run.id}, ${done} of ${plural(run.steps.length, 'step')}`}>
      <i class="dot animate-pulse bg-info"></i><span class="font-mono">{run.id}</span><span class="text-faint">{done}/{run.steps.length}</span><Icon name={run.paused ? 'play' : 'pause'} size="size-3.5" />
    </a>
  {/if}
  <div class="flex desk:hidden">
    <IconButton label="More" icon="more" onclick={() => navigateHash('#settings')} />
  </div>
</header>
