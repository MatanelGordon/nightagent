<script lang="ts">
  import { onMount } from 'svelte';
  import { notify, resolve, resolveLoadsOnDestroy } from '../../lib/notices';
  import { startProblem, startReason, type StartState } from '../../lib/runs';
  import Button from '../../lib/ui/Button.svelte';
  import Empty from '../../lib/ui/Empty.svelte';
  import Icon from '../../lib/ui/Icon.svelte';
  import Status from '../../lib/ui/Status.svelte';
  import { elapsed, formatInstant, getRuns, getStatus, runState, startRun, stepState, type Fetcher, type Run } from '../../lib/timeline/run-data';
  import { historyRemovedReason, runAgainHash, runTriggerLabel } from '../run/presentation';

  export let title = 'Runs';
  export let fetcher: Fetcher | undefined = undefined;
  export let poll = true;
  resolveLoadsOnDestroy('runs');

  let runs: Run[] = [];
  let cursor: string | null = '';
  let loading = true;
  let loadingMore = false;
  let starting = false;
  let error = '';
  let startState: StartState | undefined;
  let filter: 'all' | 'failed' | 'week' = 'all';
  let activeFetcher: Fetcher | null = null;
  let version = 0;
  let refreshVersion = 0;
  let appliedRefreshVersion = 0;
  let active = true;

  const merge = (incoming: Run[]) => {
    const map = new Map(runs.map((run) => [run.id, run]));
    incoming.forEach((run) => map.set(run.id, run));
    runs = [...map.values()].sort((a, b) => new Date(b.started).valueOf() - new Date(a.started).valueOf());
  };

  async function load(reset = false) {
    const request = ++version;
    if (reset) { runs = []; cursor = ''; loading = true; }
    try {
      const result = await getRuns('', fetcher);
      if (request !== version) return;
      runs = result.items;
      cursor = result.next_cursor;
      error = '';
      resolve('load:runs');
    } catch (caught) {
      if (request === version) {
        if (runs.length) notify({ tone: 'error', text: 'Runs could not be updated. Try again or check the Logs page.', key: 'load:runs' });
        else error = caught instanceof Error ? caught.message : String(caught);
      }
    } finally { if (request === version) loading = false; }
  }

  async function refresh() {
    const request = ++refreshVersion;
    try {
      const next = await getStatus(fetcher);
      if (!active || request <= appliedRefreshVersion) return;
      appliedRefreshVersion = request; startState = next.start; merge(next.runs); error = ''; resolve('load:runs');
    } catch (caught) {
      if (!active || request <= appliedRefreshVersion) return;
      appliedRefreshVersion = request;
      if (runs.length) notify({ tone: 'error', text: 'Runs could not be updated. Try again or check the Logs page.', key: 'load:runs' });
      else error = caught instanceof Error ? caught.message : String(caught);
    }
  }

  async function more() {
    if (!cursor) return;
    loadingMore = true;
    try { const result = await getRuns(cursor, fetcher); merge(result.items); cursor = result.next_cursor; resolve('more:runs'); }
    catch { notify({ tone: 'error', text: 'More runs could not be loaded. Try again or check the Logs page.', key: 'more:runs' }); }
    finally { loadingMore = false; }
  }

  async function begin() {
    starting = true;
    try { await startRun(fetcher); resolve('start-run'); await refresh(); }
    catch (caught) { notify({ tone: 'error', text: startProblem(caught).text, key: 'start-run' }); }
    finally { starting = false; }
  }

  onMount(() => {
    active = true;
    const timer = poll ? window.setInterval(refresh, 1_500) : undefined;
    return () => { active = false; if (timer !== undefined) window.clearInterval(timer); };
  });

  $: if (fetcher !== activeFetcher) { activeFetcher = fetcher ?? null; refreshVersion++; void load(true); void refresh(); }
  $: failedCount = runs.filter((run) => run.steps.some((step) => step.status === 'failed')).length;
  $: weekCount = runs.filter((run) => Date.now() - new Date(run.started).valueOf() < 7 * 24 * 60 * 60 * 1000).length;
  $: visible = runs.filter((run) => filter === 'all' || (filter === 'failed' ? run.steps.some((step) => step.status === 'failed') : Date.now() - new Date(run.started).valueOf() < 7 * 24 * 60 * 60 * 1000));
  $: startUnavailable = startState?.ok === false;
  $: startWhy = startReason(startState);
  const color: Record<string, string> = { done: 'bg-ok', failed: 'bg-bad', skipped: 'bg-faint/60', not_started: 'bg-faint/60', running: 'bg-info', waiting_for_budget: 'bg-warn', retrying: 'bg-warn', canceled: 'bg-muted/60', queued: 'border border-faint' };
</script>

<section data-route="runs" aria-label={title} aria-busy={loading} class="min-w-0">
  <h1 class="sr-only">{title}</h1>
  <div class="flex flex-wrap items-center gap-x-3 gap-y-3">
    <div class="flex flex-wrap gap-1.5" role="group" aria-label="Filter runs">
      <button type="button" class="chip" aria-pressed={filter === 'all'} on:click={() => filter = 'all'}>All <span class="font-mono text-faint">{runs.length}</span></button>
      <button type="button" class="chip" aria-pressed={filter === 'failed'} on:click={() => filter = 'failed'}><i class="dot bg-bad"></i>Failed <span class="font-mono text-faint">{failedCount}</span></button>
      <button type="button" class="chip" aria-pressed={filter === 'week'} on:click={() => filter = 'week'}>This week <span class="font-mono text-faint">{weekCount}</span></button>
    </div>
    <p class="ml-auto text-[12px] text-faint">Newest first</p>
    {#if startWhy}<p class="text-[12px] text-muted">{startWhy}{#if startState?.code === 'nothing_scheduled'} · <a class="text-info hover:underline" href="#prompts/add">Add a prompt</a>{/if}</p>{/if}
    <Button label="Run now" disabled={starting || startUnavailable} onclick={begin}><Icon name="play" /></Button>
  </div>
  {#if error && !runs.length}<div class="mt-4 rounded-ctl border border-bad/30 bg-bad/10 p-3" role="alert"><p class="text-bad">{error}</p><Button label="Try again" variant="quiet" onclick={() => load(true)} /></div>{/if}
  {#if loading}
    <p class="py-12 text-center text-muted" role="status">Loading runs</p>
  {:else if !runs.length && !error}
    <Empty title="No runs yet" description="Scheduled and manual runs will appear here."><div class="mt-3 flex flex-wrap items-center justify-center gap-x-3 gap-y-1">{#if startWhy}<p class="text-[12px] text-muted">{startWhy}{#if startState?.code === 'nothing_scheduled'} · <a class="text-info hover:underline" href="#prompts/add">Add a prompt</a>{/if}</p>{/if}<Button label="Run now" variant="primary" disabled={starting || startUnavailable} onclick={begin}><Icon name="play" /></Button></div></Empty>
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
              <td><div class="flex items-center gap-2.5"><span class="flex h-1.5 w-14 flex-none gap-px overflow-hidden rounded-full tab:w-24" role="img" aria-label={run.steps.map((step) => stepState(step.status)).join(', ')}>{#each run.steps as step}<span class={`flex-1 ${color[step.status] ?? 'bg-line-strong'}`}></span>{/each}</span><span class="whitespace-nowrap text-[12px] text-muted"><span class="font-mono">{run.steps.length}</span><span class="hidden tab:inline"> {run.steps.length === 1 ? 'step' : 'steps'}</span>{#if run.steps.some((step) => step.status === 'failed')} · <span class="text-bad">{run.steps.filter((step) => step.status === 'failed').length} failed</span>{/if}</span></div></td>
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
