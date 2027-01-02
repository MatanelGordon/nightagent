<script lang="ts">
  import { displayZone } from '../../lib/format';
  import { onMount } from 'svelte';
  import { notify, resolve, resolveLoadsOnDestroy } from '../../lib/notices';
  import { readRuns, readStatus } from '../../lib/page-reads';
  import { configuredSources } from '../../lib/queue';
  import { navigateHash, parseHash, runsHash } from '../../lib/router';
  import { getSources, type Source } from '../../lib/sources';
  import Button from '../../lib/ui/Button.svelte';
  import Empty from '../../lib/ui/Empty.svelte';
  import Notice from '../../lib/ui/Notice.svelte';
  import Icon from '../../lib/ui/Icon.svelte';
  import Segmented from '../../lib/ui/Segmented.svelte';
  import Status from '../../lib/ui/Status.svelte';
  import { elapsed, formatInstant, runState, stepState, type Fetcher, type Run } from '../../lib/timeline/run-data';
  import { words } from '../../lib/words';
  import { historyRemovedReason, runAgainHash, runTriggerLabel } from '../run/presentation';
  import { scheduleOf } from '../../lib/runs/trigger';
  import { keepEditedText } from './edited-text';
  import { projectLabel, projectsOf } from './project-chip';
  import ProjectChip from './ProjectChip.svelte';
  import ByPrompt from './prompts/ByPrompt.svelte';
  import RunAgain from './RunAgain.svelte';

  export let title = 'Runs';
  export let fetcher: Fetcher | undefined = undefined;
  export let poll = true;
  const pageActive = resolveLoadsOnDestroy('runs');

  let runs: Run[] = [];
  let cursor: string | null = '';
  let loading = true;
  let loadingMore = false;
  let error = '';
  // routeParams: what the address names: the view, the filter of By run, and what By prompt reads from it.
  let routeParams: Record<string, string> = {};
  // sources is empty when only the Inbox is configured, and until they are read.
  let sources: Source[] = [];
  let sourcesAsked = false;
  let activeFetcher: Fetcher | null | undefined = null;
  let activeLoad: Promise<void> | null = null;
  let fetcherVersion = 0;

  function readRoute() {
    const route = parseHash(window.location.hash);
    if (route.id === 'runs') routeParams = route.params;
  }
  readRoute();

  // The page shows the new address at once; the address bar follows.
  function go(hash: string) {
    routeParams = parseHash(hash).params;
    navigateHash(hash);
  }

  async function loadSources() {
    try {
      const next = await getSources();
      if (pageActive()) sources = configuredSources(next);
      resolve('load:runs-sources');
    } catch {
      if (pageActive()) notify({ tone: 'error', text: 'The shares could not be read, so prompts show without where they came from. Open Runs again or check the Activity page.', key: 'load:runs-sources' });
    }
  }

  // Add a prompt is on the Prompts page: the text a person edited here goes there with the address.
  function scheduleAgain(pick: { run: string; steps: string[]; content?: string }) {
    const hash = runAgainHash({ id: pick.run }, pick.steps.map((name) => ({ name })));
    keepEditedText(hash, pick.content);
    navigateHash(hash);
  }

  // review.md, or review.md +6 for a run of seven prompts.
  // A run without prompts says so: its id stands under it as in every row.

  const merge = (incoming: Run[]) => {
    const map = new Map(runs.map((run) => [run.id, run]));
    incoming.forEach((run) => map.set(run.id, run));
    runs = [...map.values()].sort((a, b) => new Date(b.started).valueOf() - new Date(a.started).valueOf());
  };

  function scheduleLoad(operation: () => Promise<void>, polling = false): Promise<void> {
    const previous = activeLoad;
    if (polling && previous) return previous;
    const current = (async () => {
      if (previous) await previous;
      if (pageActive()) await operation();
    })();
    activeLoad = current;
    return current.finally(() => { if (activeLoad === current) activeLoad = null; });
  }

  function load(reset = false): Promise<void> {
    const version = fetcherVersion;
    return scheduleLoad(async () => {
      if (reset) { runs = []; cursor = ''; loading = true; }
      try {
        const result = await readRuns('', fetcher);
        if (!pageActive() || version !== fetcherVersion) return;
        runs = result.items;
        cursor = result.next_cursor;
        error = '';
        resolve('load:runs');
      } catch (caught) {
        if (!pageActive() || version !== fetcherVersion) return;
        if (runs.length) notify({ tone: 'error', text: 'Runs could not be updated. Try again or check the Activity page.', key: 'load:runs' });
        else error = caught instanceof Error ? caught.message : String(caught);
      } finally { if (pageActive() && version === fetcherVersion) loading = false; }
    });
  }

  function refresh(polling = false): Promise<void> {
    const version = fetcherVersion;
    return scheduleLoad(async () => {
      try {
        const next = await readStatus(fetcher);
        if (!pageActive() || version !== fetcherVersion) return;
        merge(next.runs); error = ''; resolve('load:runs');
      } catch (caught) {
        if (!pageActive() || version !== fetcherVersion) return;
        if (runs.length) notify({ tone: 'error', text: 'Runs could not be updated. Try again or check the Activity page.', key: 'load:runs' });
        else error = caught instanceof Error ? caught.message : String(caught);
      }
    }, polling);
  }

  async function more() {
    if (!cursor) return;
    loadingMore = true;
    try { const result = await readRuns(cursor, fetcher); if (pageActive()) { merge(result.items); cursor = result.next_cursor; resolve('more:runs'); } }
    catch { if (pageActive()) notify({ tone: 'error', text: 'More runs could not be loaded. Try again or check the Activity page.', key: 'more:runs' }); }
    finally { if (pageActive()) loadingMore = false; }
  }

  onMount(() => {
    window.addEventListener('hashchange', readRoute);
    const timer = poll ? window.setInterval(() => view === 'runs' ? refresh(true) : undefined, 1_500) : undefined;
    return () => { window.removeEventListener('hashchange', readRoute); if (timer !== undefined) window.clearInterval(timer); };
  });

  $: view = routeParams.view === 'prompts' ? 'prompts' : 'runs';
  $: filter = routeParams.filter === 'failed' || routeParams.filter === 'week' ? routeParams.filter : '';
  // Each view reads what it shows when it is first opened.
  $: if (view === 'runs' && fetcher !== activeFetcher) { activeFetcher = fetcher; fetcherVersion += 1; activeLoad = null; void refresh(); void load(true); }
  $: if (view === 'prompts' && !sourcesAsked) { sourcesAsked = true; void loadSources(); }
  $: failedCount = runs.filter((run) => run.steps.some((step) => step.status === 'failed')).length;
  $: weekCount = runs.filter((run) => Date.now() - new Date(run.started).valueOf() < 7 * 24 * 60 * 60 * 1000).length;
  $: visible = runs.filter((run) => !filter || (filter === 'failed' ? run.steps.some((step) => step.status === 'failed') : Date.now() - new Date(run.started).valueOf() < 7 * 24 * 60 * 60 * 1000));
  const color: Record<string, string> = { done: 'bg-ok', failed: 'bg-bad', skipped: 'bg-faint/60', not_started: 'bg-faint/60', moved: 'bg-faint/60', running: 'bg-running', waiting_for_budget: 'bg-warn', retrying: 'bg-warn', canceled: 'bg-muted/60', queued: 'border border-faint' };
</script>

<section data-route="runs" aria-label={title} aria-busy={view === 'runs' && loading} class="min-w-0">
  <h1 class="sr-only">{title}</h1>
  <h2 class="sr-only">{view === 'prompts' ? words.byPrompt : words.byRun}</h2>
  <div class="flex flex-wrap items-center gap-x-4 gap-y-3">
    <Segmented label="Runs view" value={view} options={[{ value: 'runs', label: words.byRun }, { value: 'prompts', label: words.byPrompt }]} onchange={(next) => go(runsHash(next === 'prompts' ? { view: 'prompts' } : {}))} />
    {#if view === 'runs'}
      <div class="flex flex-wrap gap-1.5" role="group" aria-label="Filter runs">
        <button type="button" class="chip" aria-pressed={!filter} on:click={() => go(runsHash())}>All <span class="font-mono text-faint">{runs.length}</span></button>
        <button type="button" class="chip" aria-pressed={filter === 'failed'} on:click={() => go(runsHash({ filter: 'failed' }))}><i class="dot bg-bad"></i>Failed <span class="font-mono text-faint">{failedCount}</span></button>
        <button type="button" class="chip" aria-pressed={filter === 'week'} on:click={() => go(runsHash({ filter: 'week' }))}>This week <span class="font-mono text-faint">{weekCount}</span></button>
      </div>
    {/if}
  </div>
  {#if view === 'prompts'}
    <div class="mt-4"><ByPrompt params={routeParams} {sources} onschedule={scheduleAgain} /></div>
  {:else}
    {#if error && !runs.length}<Notice class="mt-4" action="Try again" onclick={() => load(true)}><p>{error}</p></Notice>{/if}
    {#if loading}
      <Empty title="Loading runs" state="loading" />
    {:else if !runs.length && !error}
      <Empty title="No runs yet" description="A run appears here as soon as a prompt of the queue starts."><a class="btn-quiet mt-3" href="#prompts">Open Prompts</a></Empty>
    {:else if !visible.length}
      <Empty title="No matching runs" description="Choose another filter to see runs." />
    {:else}
      <!-- From 360 px to the desktop width the first column takes what the others leave and cuts its names short, never
           the count after them, so Run again stays on one line. The steps column gives up its left padding and part of its bar there.
           The space at the end is for the Run again menu of the last rows: what scrolls sideways cuts off what hangs out of it. -->
      <div class="mt-4 max-w-full overflow-x-auto pb-28">
        <table class="tbl" aria-label="Runs">
          <thead><tr><th scope="col">Prompts</th><th scope="col" class="hidden desk:table-cell">Started</th><th scope="col" class="hidden text-right desk:table-cell">Duration</th><th scope="col" class="max-desk:pl-0">Steps</th><th scope="col" class="hidden desk:table-cell">Trigger</th><th scope="col" class="hidden desk:table-cell">Status</th><th scope="col"><span class="sr-only">Actions</span></th></tr></thead>
          <tbody>
            {#each visible as run (run.id)}
              {@const name = run.steps[0]?.name ?? 'No prompts'}
              {@const others = run.steps.length > 1 ? ` +${run.steps.length - 1}` : ''}
              {@const took = elapsed(run.started, run.finished)}
              {@const projects = projectsOf(run.steps)}
              <!-- The link lies over the whole row, so the pointer sees its title and never that of the chip. -->
              {@const hover = [run.steps.map((step) => step.name).join(', '), projectLabel(projects)?.title].filter(Boolean).join(' · ')}
              <tr class="relative">
                <td class="py-2 min-[360px]:max-desk:w-full min-[360px]:max-desk:max-w-0"><a href={`#run/${encodeURIComponent(run.id)}`} aria-label={name + others} title={hover} class="flex max-w-[45vw] font-mono link after:absolute after:inset-0 max-tab:min-h-11 max-tab:items-center desk:max-w-72"><span class="truncate">{name}</span>{#if others}<span class="flex-none whitespace-pre">{others}</span>{/if}</a><p class="truncate font-mono text-xs text-faint">{run.id}</p><ProjectChip {projects} /><div class="mt-1 flex flex-wrap items-center gap-x-2 desk:hidden"><Status state={runState(run)} detail={run.paused ? 'Paused' : ''} /><span class="flex min-w-0 flex-wrap text-xs text-faint [overflow-wrap:anywhere]" data-run-facts><span class="whitespace-pre">{formatInstant(run.started, { timeZone: $displayZone })}</span>{#if took !== '—'}<span class="whitespace-pre">{' · '}{took}</span>{/if}<span class="whitespace-pre">{' · '}{runTriggerLabel(run)}</span>{#if scheduleOf(run)}<span class="min-w-0 whitespace-pre-wrap [overflow-wrap:anywhere]">{' · '}{scheduleOf(run)}</span>{/if}</span></div></td>
                <td class="hidden whitespace-nowrap text-muted desk:table-cell">{formatInstant(run.started, { timeZone: $displayZone })}</td>
                <td class="hidden text-right font-mono whitespace-nowrap desk:table-cell">{took}</td>
                <td class="max-desk:pl-0"><div class="flex items-center gap-2.5"><span class="flex h-1.5 w-10 flex-none gap-px overflow-hidden rounded-full desk:w-24" role="img" aria-label={run.steps.map((step) => stepState(step.status)).join(', ')}>{#each run.steps as step}<span class={`flex-1 ${color[step.status] ?? 'bg-line-strong'}`}></span>{/each}</span><span class="whitespace-nowrap text-xs text-muted"><span class="font-mono">{run.steps.length}</span><span class="hidden desk:inline">{' '}{run.steps.length === 1 ? 'step' : 'steps'}</span>{#if run.steps.some((step) => step.status === 'failed')}{' · '}<span class="text-bad">{run.steps.filter((step) => step.status === 'failed').length} failed</span>{/if}</span></div></td>
                <td class="hidden text-muted desk:table-cell"><span class="block whitespace-nowrap">{runTriggerLabel(run)}</span>{#if scheduleOf(run)}<span class="mt-1 block max-w-28 truncate text-xs text-faint" title={scheduleOf(run)}>{scheduleOf(run)}</span>{/if}</td>
                <td class="hidden desk:table-cell"><Status state={runState(run)} detail={run.paused ? 'Paused' : ''} /></td>
                <td class="text-right max-desk:pl-0 min-[360px]:whitespace-nowrap">{#if historyRemovedReason(run)}<button type="button" class="btn-quiet relative z-10" disabled title={historyRemovedReason(run)} aria-label="Run again">Run again</button><span class="sr-only">{historyRemovedReason(run)}</span>{:else}<div class="relative z-10 inline-flex [&_[role=menu]]:left-auto [&_[role=menu]]:right-0"><RunAgain {run} hint={false} /></div>{/if}</td>
              </tr>
            {/each}
          </tbody>
        </table>
      <div class="sticky left-0 mt-3 flex items-center justify-between gap-3"><p class="text-xs text-faint">Showing {visible.length} {visible.length === 1 ? 'run' : 'runs'}</p>{#if cursor}<Button label={loadingMore ? 'Loading…' : 'Show 50 more'} variant="quiet" disabled={loadingMore} onclick={more}><Icon name="chevron" /></Button>{/if}</div>
      </div>
    {/if}
  {/if}
</section>
