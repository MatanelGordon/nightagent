<script lang="ts">
  import { onMount, tick } from 'svelte';
  import { writable } from 'svelte/store';
  import ChainGraph from '../../lib/flow/ChainGraph.svelte';
  import { actionErrorDetail, notify, resolve, resolveLoadsOnDestroy } from '../../lib/notices';
  import Timeline from '../../lib/timeline/Timeline.svelte';
  import {
    cancelRun, controlRun, controlStep, elapsed, formatInstant, getRoutedRun, isTerminal, isTime,
    maxAttempts, runState, stepState, type Fetcher, type Run
  } from '../../lib/timeline/run-data';
  import { parseHash } from '../../lib/router';
  import { createSerialLoader } from '../../lib/serial-loader';
  import Button from '../../lib/ui/Button.svelte';
  import Empty from '../../lib/ui/Empty.svelte';
  import HintedAction from '../../lib/ui/HintedAction.svelte';
  import Icon from '../../lib/ui/Icon.svelte';
  import Menu from '../../lib/ui/Menu.svelte';
  import Status from '../../lib/ui/Status.svelte';
  import Tabs from '../../lib/ui/Tabs.svelte';
  import { copyNotes, hasForeignSteps, loadRunSources, showsCopies, stepSourceLabel, type CopyAttempt, type RunSources } from './copy';
  import CopyState from './CopyState.svelte';
  import { graphForRun } from './graph';
  import { chooseRunTiming, historyRemovedReason, inPlaceTiming, runAgainHash, runTriggerLabel, type HistoryStep } from './presentation';

  export let title = 'Run';
  export let fetcher: Fetcher | undefined = undefined;
  export let poll = true;
  resolveLoadsOnDestroy('run');

  let run: Run | null = null;
  let runID = '';
  let loading = true;
  let error = '';
  let busy = '';
  let tab: 'steps' | 'events' = 'steps';
  let confirmingCancel = false;
  let version = 0;
  let appliedVersion = 0;
  let active = true;
  let activeFetcher = fetcher;
  const loads = createSerialLoader();
  let headingElement: HTMLHeadingElement;
  let actionsElement: HTMLDivElement;
  let previousFinished: boolean | undefined;
  let runSources: RunSources | null = null;
  let sourcesAsked = false;
  const attempts = writable<Record<string, CopyAttempt>>({});
  // Keep one Copy action per step when the layout changes.
  const wideScreen = typeof window.matchMedia === 'function' ? window.matchMedia('(min-width: 640px)') : null;
  let wide = wideScreen?.matches ?? true;
  const widthChanged = () => { wide = wideScreen?.matches ?? true; };

  function readRoute() {
    const route = parseHash(window.location.hash);
    if (route.id !== 'run') return;
    const next = route.params.run ?? '';
    if (next !== runID) { loads.reset(); runID = next; run = null; previousFinished = undefined; void load(); }
  }

  function load(): Promise<void> {
    return loads.run(async () => {
      if (!runID) readRoute();
      if (!runID) return;
      const request = ++version;
      const id = runID;
      if (!run) loading = true;
      try {
        const next = await getRoutedRun(id, fetcher);
        if (!active || request <= appliedVersion || id !== runID) return;
        appliedVersion = request; run = next; error = ''; loading = false; resolve('load:run');
      } catch (caught) {
        if (!active || request <= appliedVersion || id !== runID) return;
        appliedVersion = request; loading = false;
        if (run) notify({ tone: 'error', text: 'The run could not be updated. Try again or check the Logs page.', key: 'load:run' });
        else error = caught instanceof Error ? caught.message : String(caught);
      }
    });
  }

  function refresh(polling = false): Promise<void> {
    return loads.run(async () => {
      const request = ++version;
      const id = runID;
      try {
        const next = await getRoutedRun(id, fetcher);
        if (!active || request <= appliedVersion || id !== runID) return;
        appliedVersion = request; run = next; error = ''; loading = false; resolve('load:run');
      } catch (caught) {
        if (!active || request <= appliedVersion || id !== runID) return;
        appliedVersion = request; loading = false;
        notify({ tone: 'error', text: 'The run could not be updated. Try again or check the Logs page.', key: 'load:run' });
      }
    }, polling);
  }

  async function loadSources() {
    const next = await loadRunSources(runSources, fetcher);
    if (active) runSources = next;
  }

  async function copyChanged() { await Promise.all([refresh(), loadSources()]); }

  async function act(key: string, action: () => Promise<unknown>) {
    const noticeKey = key === 'retry' ? `retry-step:${run?.id ?? ''}:${failed?.name ?? ''}` : `${key}-run:${run?.id ?? ''}`;
    const text = key === 'retry'
      ? 'The step could not be retried. Try again or check the Logs page.'
      : key === 'cancel'
        ? 'The run could not be canceled. Try again or check the Logs page.'
        : 'The run could not be paused or resumed. Try again or check the Logs page.';
    busy = key;
    try { await action(); resolve(noticeKey); await refresh(); }
    catch (caught) { notify({ tone: 'error', text, detail: actionErrorDetail(caught), key: noticeKey }); }
    finally { busy = ''; }
  }

  async function cancelActive() {
    if (!run) return;
    await act('cancel', () => cancelRun(run!, fetcher));
    confirmingCancel = false;
  }

  function runAgain(choice: string) {
    if (!run) return;
    if (choice === 'choose') {
      window.location.hash = `#prompts/history/${encodeURIComponent(run.id)}`;
      return;
    }
    const steps = choice === 'failed' ? failedAndSkipped : run.steps;
    if (steps.length) window.location.hash = runAgainHash(run, steps);
  }

  async function moveFocusOnFinish(finished: boolean) {
    const focused = previousFinished !== undefined && previousFinished !== finished && actionsElement?.contains(document.activeElement)
      ? document.activeElement as HTMLElement
      : null;
    previousFinished = finished;
    if (focused) {
      await tick();
      if (!focused.isConnected) headingElement?.focus();
    }
  }

  onMount(() => {
    active = true;
    readRoute();
    const hash = () => readRoute();
    window.addEventListener('hashchange', hash);
    wideScreen?.addEventListener('change', widthChanged);
    const timer = poll ? window.setInterval(() => refresh(true), 1_500) : undefined;
    const sourceTimer = poll ? window.setInterval(() => { if (sourcesAsked) void loadSources(); }, 6_000) : undefined;
    return () => { active = false; if (sourceTimer !== undefined) window.clearInterval(sourceTimer); window.removeEventListener('hashchange', hash); wideScreen?.removeEventListener('change', widthChanged); if (timer !== undefined) window.clearInterval(timer); };
  });

  $: if (fetcher !== activeFetcher) { activeFetcher = fetcher; loads.reset(); readRoute(); void load(); }
  $: if (run) void moveFocusOnFinish(isTime(run.finished));
  $: steps = (run?.steps ?? []) as HistoryStep[];
  $: if (!sourcesAsked && hasForeignSteps(steps)) { sourcesAsked = true; void loadSources(); }
  $: copies = showsCopies(steps, runSources);
  $: sources = runSources?.items ?? null;
  $: notes = copies ? copyNotes(steps, sources) : [];
  $: graph = run ? graphForRun(run, copies ? (step) => stepSourceLabel(step, sources) : undefined) : { nodes: [], edges: [], lanes: [] };
  $: failed = run?.steps.find((step) => step.status === 'failed');
  $: failedAndSkipped = run?.steps.filter((step) => ['failed', 'skipped', 'not_started'].includes(step.status)) ?? [];
  $: removedReason = run ? historyRemovedReason(run) : '';
  $: runAgainItems = [
    { value: 'all', label: 'All prompts', disabled: !!removedReason || !run?.steps.length },
    { value: 'failed', label: 'Failed and skipped', disabled: !!removedReason || !failedAndSkipped.length },
    { value: 'choose', label: 'Choose…', disabled: !!removedReason }
  ];
  $: report = run?.steps.find((step) => step.report === 'ready');
  $: events = run ? run.steps.flatMap((step) => step.events.map((event) => ({ at: event.at, status: stepState(event.status), title: event.status, note: `${step.name}${event.note ? ` · ${event.note}` : ''}` }))).sort((a, b) => new Date(a.at).valueOf() - new Date(b.at).valueOf()) : [];
</script>

<section data-route="run" aria-label={title} aria-busy={loading} class="min-w-0">
  {#if loading && !run}
    <h1 class="sr-only">{title}</h1><p class="py-12 text-center text-muted" role="status">Loading run</p>
  {:else if !run}
    <h1 class="sr-only">{title}</h1>
    {#if error}<div class="panel p-5" role="alert"><p class="text-bad">{error}</p><Button label="Try again" onclick={load} /></div>{:else}<Empty title="Run unavailable" description="This run could not be found."><a class="btn-quiet" href="#runs">View runs</a></Empty>{/if}
  {:else}
    <header class="flex flex-wrap items-start gap-x-8 gap-y-4 border-b border-line pb-5">
      <div data-run-summary class="w-full min-w-0 [overflow-wrap:anywhere] desk:w-auto desk:flex-1">
        <div class="flex flex-wrap items-center gap-x-3 gap-y-1"><h1 bind:this={headingElement} tabindex="-1" class="min-w-0 font-mono text-[18px] font-medium tracking-tight [overflow-wrap:anywhere]">{run.id}</h1><Status state={runState(run)} detail={run.paused ? 'Paused' : ''} /></div>
        <dl class="mt-2.5 flex flex-wrap gap-x-6 gap-y-1.5 text-[12px]">
          <div class="flex gap-1.5"><dt class="text-faint">Started</dt><dd class="text-muted">{formatInstant(run.started)}</dd></div>
          <div class="flex gap-1.5"><dt class="text-faint">Finished</dt><dd class="text-muted">{isTime(run.finished) ? formatInstant(run.finished) : 'not yet'}</dd></div>
          <div class="flex gap-1.5"><dt class="text-faint">Duration</dt><dd class="font-mono text-fg">{elapsed(run.started, run.finished)}</dd></div>
          <div class="flex gap-1.5"><dt class="text-faint">Trigger</dt><dd class="text-muted">{runTriggerLabel(run)}</dd></div>
          <div class="flex gap-1.5"><dt class="text-faint">Steps</dt><dd class="text-muted"><span class="font-mono text-fg">{run.steps.filter((step) => isTerminal(step.status)).length}/{run.steps.length}</span> finished</dd></div>
        </dl>
      </div>
      <div bind:this={actionsElement} data-run-actions class="flex w-full flex-wrap items-start gap-1 max-tab:[&_a]:min-h-11 max-tab:[&_button]:min-h-11 desk:w-auto">
        {#if failed}<HintedAction hint={inPlaceTiming}><Button label="Retry failed" variant="primary" disabled={!!busy || !!removedReason} onclick={() => act('retry', () => controlStep(run!.id, failed!.name, 'retry', fetcher))}><Icon name="retry" /></Button></HintedAction>{/if}
        <Menu label="Run again" hint={chooseRunTiming} items={runAgainItems} onselect={runAgain} />
        {#if report}<a href={`#night/${encodeURIComponent(run.id)}`} class="btn-quiet"><Icon name="reports" />Open report</a>{/if}
        {#if !isTime(run.finished)}<Button label={run.paused ? 'Resume' : 'Pause'} variant="quiet" disabled={!!busy} onclick={() => act('pause', () => controlRun(run!.id, run!.paused ? 'resume' : 'pause', fetcher))}><Icon name={run.paused ? 'play' : 'pause'} /></Button><Button label="Cancel" variant="quiet" disabled={!!busy} onclick={() => confirmingCancel = true}><Icon name="x" /></Button>{/if}
      </div>
    </header>
    {#if removedReason}<p class="mt-3 text-[12px] text-warn" role="status">{removedReason}</p>{/if}

    {#each notes as note}<p class="mt-3 rounded-ctl border border-warn/30 bg-warn/10 px-3 py-2 text-[12.5px] text-warn">{note}</p>{/each}

    {#if confirmingCancel}
      <div class="float mt-3 flex flex-wrap items-center gap-3 p-3" role="alertdialog" aria-label="Cancel active steps" aria-describedby="cancel-run-help"><p id="cancel-run-help" class="min-w-0 flex-1 text-muted">Cancel every active step in this run? Finished work is kept.</p><Button label="Keep running" variant="quiet" onclick={() => confirmingCancel = false} /><Button label="Cancel active steps" disabled={busy === 'cancel'} onclick={cancelActive} /></div>
    {/if}

    <section aria-labelledby="run-chains" class="mt-6 min-w-0">
      <div class="mb-2 flex flex-wrap items-baseline gap-x-3"><h2 id="run-chains" class="text-[11px] font-semibold uppercase tracking-wider text-faint">Chains</h2><p class="text-[12px] text-faint">Steps run in order</p></div>
      <ChainGraph label={`Run ${run.id}`} nodes={graph.nodes} edges={graph.edges} lanes={graph.lanes} />
      <ul class="mt-2.5 flex flex-wrap gap-x-5 gap-y-1 text-[12px] text-faint" aria-label="Legend"><li><i class="dot bg-ok"></i> Done</li><li><i class="dot bg-info"></i> Running</li><li><i class="dot bg-bad"></i> Blocked</li><li><i class="dot border border-info"></i> Dependency</li></ul>
    </section>

    <div class="mt-10 min-w-0">
      <Tabs label="Run details" value={tab} tabs={[{ value: 'steps', label: 'Steps', count: run.steps.length }, { value: 'events', label: 'Events', count: events.length }]} onchange={(next) => tab = next as 'steps' | 'events'} />
      {#if tab === 'steps'}
        <div role="tabpanel" aria-label="Steps" tabindex="0" class="min-w-0"><p class="py-2.5 text-[12px] text-faint">Duration is running time. Usage-limit waits are counted separately.</p>
          {#if wide}<div class="max-w-full overflow-x-auto"><table class="tbl"><caption class="sr-only">Steps of run {run.id}. Each row opens the step.</caption><thead><tr><th scope="col">Step</th><th scope="col" class="hidden tab:table-cell">Chain</th>{#if copies}<th scope="col" class="hidden tab:table-cell">Source</th>{/if}<th scope="col">State</th>{#if copies}<th scope="col" class="hidden tab:table-cell">Answer back at the source</th>{/if}<th scope="col" class="text-right">Attempts</th><th scope="col" class="hidden text-right tab:table-cell">Usage-limit waits</th><th scope="col" class="hidden text-right tab:table-cell">Duration</th><th scope="col"><span class="sr-only">Report</span></th></tr></thead><tbody>
          {#each steps as step (step.name)}<tr class="relative"><td><a href={`#step/${encodeURIComponent(run.id)}/${encodeURIComponent(step.name)}`} class="font-mono whitespace-nowrap text-fg after:absolute after:inset-0 hover:text-accent">{step.name}</a></td><td class="hidden font-mono text-muted tab:table-cell">{step.chain || 'default'}</td>{#if copies}<td class="hidden max-w-48 truncate text-muted tab:table-cell">{stepSourceLabel(step, sources)}</td>{/if}<td><Status state={stepState(step.status)} /></td>{#if copies}<td class="hidden py-1 tab:table-cell"><CopyState run={run.id} {step} {sources} {fetcher} {attempts} onchanged={copyChanged} /></td>{/if}<td class="text-right font-mono text-muted">{step.attempts}{#if maxAttempts(step) !== undefined}/{maxAttempts(step)}{/if}</td><td class="hidden text-right font-mono text-muted tab:table-cell">{step.waits || '—'}</td><td class="hidden whitespace-nowrap text-right font-mono tab:table-cell">{elapsed(step.started, step.finished)}</td><td class="text-right">{#if step.report === 'ready'}<a href={`#report/${encodeURIComponent(run.id)}/${encodeURIComponent(step.name)}`} class="relative z-10 text-[12px] text-info hover:underline">Report</a>{:else}<span class="text-faint">—</span>{/if}</td></tr>{/each}
        </tbody></table></div>
          {:else}
            <ul aria-label="Steps" class="space-y-2">
              {#each steps as step (step.name)}
                <li class="panel relative min-w-0 space-y-2 p-3 [overflow-wrap:anywhere]">
                  <div class="flex flex-wrap items-center justify-between gap-2">
                    <a href={`#step/${encodeURIComponent(run.id)}/${encodeURIComponent(step.name)}`} class="min-w-0 font-mono text-fg hover:text-accent [overflow-wrap:anywhere] after:absolute after:inset-0">{step.name}</a>
                    <Status state={stepState(step.status)} />
                  </div>
                  <dl class="flex flex-wrap gap-x-4 gap-y-1 text-[12px]">
                    <div class="flex gap-1"><dt class="text-faint">Chain</dt><dd class="font-mono">{step.chain || 'default'}</dd></div>
                    <div class="flex gap-1"><dt class="text-faint">Attempts</dt><dd class="font-mono">{step.attempts}{#if maxAttempts(step) !== undefined}/{maxAttempts(step)}{/if}</dd></div>
                    <div class="flex gap-1"><dt class="text-faint">Usage-limit waits</dt><dd class="font-mono">{step.waits || '—'}</dd></div>
                    <div class="flex gap-1"><dt class="text-faint">Duration</dt><dd class="font-mono">{elapsed(step.started, step.finished)}</dd></div>
                  </dl>
                  {#if copies}<p class="text-[12px] text-muted [overflow-wrap:anywhere]">{stepSourceLabel(step, sources)}</p><CopyState brief run={run.id} {step} {sources} {fetcher} {attempts} onchanged={copyChanged} />{/if}
                  {#if step.report === 'ready'}<a href={`#report/${encodeURIComponent(run.id)}/${encodeURIComponent(step.name)}`} class="relative z-10 text-[12px] text-info hover:underline">Report</a>{/if}
                </li>
              {/each}
            </ul>
          {/if}
        </div>
      {:else}
        <div role="tabpanel" aria-label="Events" tabindex="0" class="pt-4"><div class="mb-2 flex justify-end"><a class="btn-quiet" href={`#logs/run/${encodeURIComponent(run.id)}`}>Open in Logs<Icon name="arrow" /></a></div><Timeline label={`Events of run ${run.id}`} {events} /></div>
      {/if}
    </div>
  {/if}
</section>
