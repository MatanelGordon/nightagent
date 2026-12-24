<script lang="ts">
  import { onMount } from 'svelte';
  import { notify, resolve, resolveLoadsOnDestroy } from '../../lib/notices';
  import { readRuns, readStatus } from '../../lib/page-reads';
  import { startProblem, type StartState } from '../../lib/runs';
  import StartReason from '../../lib/runs/StartReason.svelte';
  import Button from '../../lib/ui/Button.svelte';
  import Empty from '../../lib/ui/Empty.svelte';
  import Icon from '../../lib/ui/Icon.svelte';
  import Status from '../../lib/ui/Status.svelte';
  import { elapsed, formatInstant, runState, startRun, stepState, type Fetcher, type Run } from '../../lib/timeline/run-data';
  import { historyRemovedReason, runAgainHash, runTriggerLabel } from '../run/presentation';

  export let title = 'Runs';
  export let fetcher: Fetcher | undefined = undefined;
  export let poll = true;
  const pageActive = resolveLoadsOnDestroy('runs');

  let runs: Run[] = [];
  let cursor: string | null = '';
  let loading = true;
  let loadingMore = false;
  let starting = false;
  let error = '';
  let startState: StartState | undefined;
  let filter: 'all' | 'failed' | 'week' = 'all';
  let activeFetcher: Fetcher | null = null;
  let activeLoad: Promise<void> | null = null;
  let fetcherVersion = 0;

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
        if (runs.length) notify({ tone: 'error', text: 'Runs could not be updated. Try again or check the Logs page.', key: 'load:runs' });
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
        startState = next.start; merge(next.runs); error = ''; resolve('load:runs');
      } catch (caught) {
        if (!pageActive() || version !== fetcherVersion) return;
        if (runs.length) notify({ tone: 'error', text: 'Runs could not be updated. Try again or check the Logs page.', key: 'load:runs' });
        else error = caught instanceof Error ? caught.message : String(caught);
      }
    }, polling);
  }

  async function more() {
    if (!cursor) return;
    loadingMore = true;
    try { const result = await readRuns(cursor, fetcher); if (pageActive()) { merge(result.items); cursor = result.next_cursor; resolve('more:runs'); } }
    catch { if (pageActive()) notify({ tone: 'error', text: 'More runs could not be loaded. Try again or check the Logs page.', key: 'more:runs' }); }
    finally { if (pageActive()) loadingMore = false; }
  }

  async function begin() {
    starting = true;
    try { await startRun(fetcher); resolve('start-run'); await refresh(); }
    catch (caught) { notify({ tone: 'error', text: startProblem(caught).text, key: 'start-run' }); }
    finally { starting = false; }
  }

  onMount(() => {
    const timer = poll ? window.setInterval(() => refresh(true), 1_500) : undefined;
    return () => { if (timer !== undefined) window.clearInterval(timer); };
  });

  $: if (fetcher !== activeFetcher) { activeFetcher = fetcher ?? null; fetcherVersion += 1; activeLoad = null; void refresh(); void load(true); }
  $: failedCount = runs.filter((run) => run.steps.some((step) => step.status === 'failed')).length;
  $: weekCount = runs.filter((run) => Date.now() - new Date(run.started).valueOf() < 7 * 24 * 60 * 60 * 1000).length;
  $: visible = runs.filter((run) => filter === 'all' || (filter === 'failed' ? run.steps.some((step) => step.status === 'failed') : Date.now() - new Date(run.started).valueOf() < 7 * 24 * 60 * 60 * 1000));
  $: startUnavailable = startState?.ok === false;
  const color: Record<string, string> = { done: 'bg-ok', failed: 'bg-bad', skipped: 'bg-faint/60', not_started: 'bg-faint/60', running: 'bg-info', waiting_for_budget: 'bg-warn', retrying: 'bg-warn', canceled: 'bg-muted/60', queued: 'border border-faint' };
</script>

<section data-route="runs" aria-label={title} aria-busy={loading} class="min-w-0">
  <h1 class="sr-only">{title}</h1>
  <div class="flex flex-wrap items-center gap-x-3 gap-y-3">
    <div data-run-summary class="flex w-full min-w-0 flex-wrap items-center gap-x-3 gap-y-2 desk:w-auto desk:flex-1">
      <div class="flex flex-wrap gap-1.5" role="group" aria-label="Filter runs">
        <button type="button" class="chip" aria-pressed={filter === 'all'} on:click={() => filter = 'all'}>All <span class="font-mono text-faint">{runs.length}</span></button>
        <button type="button" class="chip" aria-pressed={filter === 'failed'} on:click={() => filter = 'failed'}><i class="dot bg-bad"></i>Failed <span class="font-mono text-faint">{failedCount}</span></button>
        <button type="button" class="chip" aria-pressed={filter === 'week'} on:click={() => filter = 'week'}>This week <span class="font-mono text-faint">{weekCount}</span></button>
      </div>
      <p class="ml-auto text-[12px] text-faint">Newest first</p>
    </div>
    <div data-run-actions class="flex w-full flex-wrap items-center justify-end gap-x-3 gap-y-1 desk:w-auto">
      <StartReason state={startState} />
      <Button label="Run now" disabled={starting || startUnavailable} onclick={begin}><Icon name="play" /></Button>
    </div>
  </div>
  {#if error && !runs.length}<div class="mt-4 rounded-ctl border border-bad/30 bg-bad/10 p-3" role="alert"><p class="text-bad">{error}</p><Button label="Try again" variant="quiet" onclick={() => load(true)} /></div>{/if}
  {#if loading}
    <p class="py-12 text-center text-muted" role="status">Loading runs</p>
  {:else if !runs.length && !error}
    <Empty title="No runs yet" description="Scheduled and manual runs will appear here."><div class="mt-3 flex flex-wrap items-center justify-center gap-x-3 gap-y-1"><StartReason state={startState} /><Button label="Run now" variant="primary" disabled={starting || startUnavailable} onclick={begin}><Icon name="play" /></Button></div></Empty>
  {:else if !visible.length}
    <Empty title="No matching runs" description="Choose another filter to see runs." />
  {:else}
    <div class="mt-4 max-w-full overflow-x-auto">
      <table class="tbl" aria-label="Runs, newest first">
        <thead><tr><th scope="col">Run</th><th scope="col" class="hidden tab:table-cell">Started</th><th scope="col" class="hidden text-right tab:table-cell">Duration</th><th scope="col">Steps</th><th scope="col" class="hidden tab:table-cell">Trigger</th><th scope="col" class="hidden tab:table-cell">Status</th><th scope="col"><span class="sr-only">Actions</span></th></tr></thead>
        <tbody>
          {#each visible as run (run.id)}
            <tr class="relative">
              <td class="py-2 tab:py-0"><a href={`#run/${encodeURIComponent(run.id)}`} class="font-mono text-fg after:absolute after:inset-0 hover:text-accent">{run.id}</a><div class="mt-1 flex flex-wrap items-center gap-x-2 tab:hidden"><Status state={runState(run)} detail={run.paused ? 'Paused' : ''} /><span class="text-[11.5px] text-faint">{formatInstant(run.started)} · {runTriggerLabel(run)}</span></div></td>
              <td class="hidden whitespace-nowrap text-muted tab:table-cell">{formatInstant(run.started)}</td>
              <td class="hidden text-right font-mono whitespace-nowrap tab:table-cell">{elapsed(run.started, run.finished)}</td>
              <td><div class="flex items-center gap-2.5"><span class="flex h-1.5 w-14 flex-none gap-px overflow-hidden rounded-full tab:w-24" role="img" aria-label={run.steps.map((step) => stepState(step.status)).join(', ')}>{#each run.steps as step}<span class={`flex-1 ${color[step.status] ?? 'bg-line-strong'}`}></span>{/each}</span><span class="whitespace-nowrap text-[12px] text-muted"><span class="font-mono">{run.steps.length}</span><span class="hidden tab:inline">{' '}{run.steps.length === 1 ? 'step' : 'steps'}</span>{#if run.steps.some((step) => step.status === 'failed')}{' · '}<span class="text-bad">{run.steps.filter((step) => step.status === 'failed').length} failed</span>{/if}</span></div></td>
              <td class="hidden whitespace-nowrap text-muted tab:table-cell">{runTriggerLabel(run)}</td>
              <td class="hidden tab:table-cell"><Status state={runState(run)} detail={run.paused ? 'Paused' : ''} /></td>
              <td class="text-right">{#if historyRemovedReason(run)}<button type="button" class="btn-quiet relative z-10" disabled title={historyRemovedReason(run)} aria-label="Run again">Run again</button><span class="sr-only">{historyRemovedReason(run)}</span>{:else}<a class="btn-quiet relative z-10" href={runAgainHash(run, run.steps)}>Run again</a>{/if}</td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
    <div class="mt-3 flex items-center justify-between gap-3"><p class="text-[12px] text-faint">Showing {visible.length} {visible.length === 1 ? 'run' : 'runs'}</p>{#if cursor}<Button label={loadingMore ? 'Loading…' : 'Show 50 more'} variant="quiet" disabled={loadingMore} onclick={more}><Icon name="chevron" /></Button>{/if}</div>
  {/if}
</section>
