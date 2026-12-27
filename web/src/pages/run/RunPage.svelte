<script lang="ts">
  import Dialog from '../../lib/ui/Dialog.svelte';
  import { displayZone } from '../../lib/format';
  import { onMount, tick } from 'svelte';
  import { writable } from 'svelte/store';
  import ChainGraph from '../../lib/flow/ChainGraph.svelte';
  import { flowStates } from '../../lib/flow/states';
  import { actionErrorDetail, notify, resolve, resolveLoadsOnDestroy } from '../../lib/notices';
  import Timeline from '../../lib/timeline/Timeline.svelte';
  import {
    cancelRun, controlRun, controlStep, elapsed, formatInstant, getRoutedRun, isTime,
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
  import { reportState } from '../viewer/report-state';
  import { chooseRunTiming, failureReason, historyRemovedReason, inPlaceTiming, runAgainHash, runTriggerLabel, type HistoryStep } from './presentation';

  export let title = 'Run';
  export let fetcher: Fetcher | undefined = undefined;
  export let poll = true;
  resolveLoadsOnDestroy('run');

  let run: Run | null = null;
  let runID = '';
  let loading = true;
  let error = '';
  let busy = '';
  let tab: 'steps' | 'events' | 'summary' = 'steps';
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
    if (route.id !== 'run' && route.id !== 'night') return;
    if (route.id === 'night') tab = 'summary';
    else if (tab === 'summary') tab = 'steps';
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
        if (run) notify({ tone: 'error', text: 'The run could not be updated. Try again or check the Activity page.', key: 'load:run' });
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
        notify({ tone: 'error', text: 'The run could not be updated. Try again or check the Activity page.', key: 'load:run' });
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
      ? 'The step could not be retried. Try again or check the Activity page.'
      : key === 'cancel'
        ? 'The run could not be canceled. Try again or check the Activity page.'
        : 'The run could not be paused or resumed. Try again or check the Activity page.';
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
  $: states = [...new Set(graph.nodes.map((node) => node.state))];
  $: outcomes = states.map((state) => `${graph.nodes.filter((node) => node.state === state).length} ${flowStates[state].word.toLowerCase()}`).join(' · ');
  $: failed = run?.steps.find((step) => step.status === 'failed');
  $: failedAndSkipped = run?.steps.filter((step) => ['failed', 'skipped', 'not_started'].includes(step.status)) ?? [];
  $: removedReason = run ? historyRemovedReason(run) : '';
  $: runAgainItems = [
    { value: 'all', label: 'All prompts', disabled: !!removedReason || !run?.steps.length },
    { value: 'failed', label: 'Failed and skipped', disabled: !!removedReason || !failedAndSkipped.length },
    { value: 'choose', label: 'Choose…', disabled: !!removedReason }
  ];
  $: events = run ? run.steps.flatMap((step) => step.events.map((event) => ({ at: event.at, status: stepState(event.status), title: event.status, note: `${step.name}${event.note ? ` · ${event.note}` : ''}` }))).sort((a, b) => new Date(a.at).valueOf() - new Date(b.at).valueOf()) : [];
</script>

<section data-route={tab === 'summary' ? 'night' : 'run'} aria-label={title} aria-busy={loading} class="min-w-0">
  {#if loading && !run}
    <h1 class="sr-only">{title}</h1><p class="py-12 text-center text-muted" role="status">Loading run</p>
  {:else if !run}
    <h1 class="sr-only">{title}</h1>
    {#if error}<div class="panel p-5" role="alert"><p class="text-bad">{error}</p><Button label="Try again" onclick={load} /></div>{:else}<Empty title="Run unavailable" description="This run could not be found."><a class="btn-quiet" href="#runs">View runs</a></Empty>{/if}
  {:else}
    <header class="flex flex-wrap items-start gap-x-8 gap-y-4 border-b border-line pb-5">
      <div data-run-summary class="w-full min-w-0 [overflow-wrap:anywhere] desk:w-auto desk:flex-1">
        <div class="flex flex-wrap items-center gap-x-3 gap-y-1"><h1 bind:this={headingElement} tabindex="-1" class="min-w-0 font-mono text-xl font-medium tracking-tight [overflow-wrap:anywhere]">{run.id}</h1><Status state={runState(run)} detail={run.paused ? 'Paused' : ''} /></div>
        <dl class="mt-2.5 flex flex-wrap gap-x-6 gap-y-1.5 text-xs">
          <div class="flex gap-1.5"><dt class="text-faint">Started</dt><dd class="text-muted">{formatInstant(run.started, { timeZone: $displayZone })}</dd></div>
          <div class="flex gap-1.5"><dt class="text-faint">Finished</dt><dd class="text-muted">{isTime(run.finished) ? formatInstant(run.finished, { timeZone: $displayZone }) : 'not yet'}</dd></div>
          <div class="flex gap-1.5"><dt class="text-faint">Duration</dt><dd class="font-mono text-fg">{elapsed(run.started, run.finished)}</dd></div>
          <div class="flex gap-1.5"><dt class="text-faint">Trigger</dt><dd class="text-muted">{runTriggerLabel(run)}</dd></div>
          <div class="flex gap-1.5"><dt class="text-faint">Steps</dt><dd class="text-muted">{outcomes}</dd></div>
        </dl>
      </div>
      <div bind:this={actionsElement} data-run-actions class="flex w-full flex-wrap items-start gap-1 max-tab:[&_a]:min-h-11 max-tab:[&_button]:min-h-11 desk:w-auto">
        {#if failed}<HintedAction hint={inPlaceTiming}><Button label="Retry failed" variant="primary" disabled={!!busy || !!removedReason} onclick={() => act('retry', () => controlStep(run!.id, failed!.name, 'retry', fetcher))}><Icon name="retry" /></Button></HintedAction>{/if}
        <Menu label="Run again" hint={chooseRunTiming} items={runAgainItems} onselect={runAgain} />
        {#if !isTime(run.finished)}<Button label={run.paused ? 'Resume' : 'Pause'} variant="quiet" disabled={!!busy} onclick={() => act('pause', () => controlRun(run!.id, run!.paused ? 'resume' : 'pause', fetcher))}><Icon name={run.paused ? 'play' : 'pause'} /></Button><Button label="Cancel" variant="quiet" disabled={!!busy} onclick={() => confirmingCancel = true}><Icon name="x" /></Button>{/if}
      </div>
    </header>
    {#if failed}<div class="mt-3 rounded-panel border border-bad/30 bg-bad/10 p-3 text-sm text-bad" role="region" aria-label="Failed steps">{#each steps.filter((step) => step.status === 'failed') as step}<p><strong class="font-mono">{step.name}</strong> · {failureReason(step)}</p>{/each}</div>{/if}
    {#if removedReason}<p class="mt-3 text-xs text-warn" role="status">{removedReason}</p>{/if}

    {#each notes as note}<p class="mt-3 rounded-ctl border border-warn/30 bg-warn/10 px-3 py-2 text-xs text-warn">{note}</p>{/each}

    {#if confirmingCancel}
      <Dialog title="Cancel active steps" cancel="Keep running" confirm="Cancel active steps" danger busy={busy === 'cancel'} onclose={() => confirmingCancel = false} onconfirm={cancelActive}><p class="mt-2 text-muted">Cancel every active step in this run? Finished work is kept.</p></Dialog>
    {/if}

    {#if tab !== 'summary'}<section aria-labelledby="run-chains" class="mt-6 min-w-0">
      <div class="mb-2 flex flex-wrap items-baseline gap-x-3"><h2 id="run-chains" class="text-xs font-semibold uppercase tracking-wider text-faint">Chains</h2><p class="text-xs text-faint">Steps run in order</p></div>
      <ChainGraph label={`Run ${run.id}`} nodes={graph.nodes} edges={graph.edges} lanes={graph.lanes} minZoom={1} initialView={steps.length > 4 ? 'list' : 'flow'} />
      <ul class="mt-2.5 flex flex-wrap gap-x-5 gap-y-1 text-xs text-faint" aria-label="Legend">{#each states as state}<li><Status {state} live="off" /></li>{/each}<li><i class="dot bg-bad"></i> Blocked</li><li><i class="dot border border-muted"></i> Dependency</li></ul>
    </section>{/if}

    <div class="mt-10 min-w-0">
      <Tabs label="Run details" value={tab} tabs={[{ value: 'steps', label: 'Steps', count: run.steps.length }, { value: 'events', label: 'Events', count: events.length }, { value: 'summary', label: 'Run summary' }]} onchange={(next) => { tab = next as typeof tab; const hash = `#run/${encodeURIComponent(runID)}${next === 'summary' ? '/summary' : ''}`; if (location.hash !== hash) location.hash = hash; }} />
      {#if tab === 'steps'}
        <div role="tabpanel" aria-label="Steps" tabindex="0" class="min-w-0"><p class="py-2.5 text-xs text-faint">Duration is running time. Usage-limit waits are counted separately.</p>
          {#if wide}<div class="max-w-full overflow-x-auto"><table class="tbl"><caption class="sr-only">Steps of run {run.id}. Each row opens the step.</caption><thead><tr><th scope="col">Step</th>{#if copies}<th scope="col">Source</th>{/if}<th scope="col">State</th>{#if copies}<th scope="col">Answer back at the source</th>{/if}<th scope="col" class="text-right">Attempts</th><th scope="col" class="text-right">Usage-limit waits</th><th scope="col" class="text-right">Duration</th><th scope="col"><span class="sr-only">Report</span></th></tr></thead><tbody>
          {#each steps as step (step.name)}<tr class="relative"><td><a href={`#step/${encodeURIComponent(run.id)}/${encodeURIComponent(step.name)}`} class="font-mono whitespace-nowrap text-fg after:absolute after:inset-0 hover:text-link">{step.name}</a>{#if failureReason(step)}<p class="mt-1 whitespace-normal text-xs text-bad [overflow-wrap:anywhere]">{failureReason(step)}</p>{/if}</td>{#if copies}<td class="max-w-48 truncate text-muted">{stepSourceLabel(step, sources)}</td>{/if}<td><Status state={stepState(step.status)} /></td>{#if copies}<td class="py-1"><CopyState run={run.id} {step} {sources} {fetcher} {attempts} onchanged={copyChanged} /></td>{/if}<td class="text-right font-mono text-muted">{step.attempts}{#if maxAttempts(step) !== undefined}{` (max ${maxAttempts(step)})`}{/if}</td><td class="text-right font-mono text-muted">{step.waits || '—'}</td><td class="whitespace-nowrap text-right font-mono">{elapsed(step.started, step.finished)}</td><td class="text-right"><a href={`#run/${encodeURIComponent(run.id)}/${encodeURIComponent(step.name)}/report`} class="relative z-10 text-xs text-link hover:underline">{reportState(step)}</a></td></tr>{/each}
        </tbody></table></div>
          {:else}
            <ul aria-label="Steps" class="space-y-2">
              {#each steps as step (step.name)}
                <li class="panel relative min-w-0 space-y-2 p-3 [overflow-wrap:anywhere]">
                  <div class="flex flex-wrap items-center justify-between gap-2">
                    <a href={`#step/${encodeURIComponent(run.id)}/${encodeURIComponent(step.name)}`} class="min-w-0 font-mono text-fg hover:text-link [overflow-wrap:anywhere] after:absolute after:inset-0">{step.name}</a>
                    <Status state={stepState(step.status)} />
                  </div>
                  {#if failureReason(step)}<p class="text-xs text-bad">{failureReason(step)}</p>{/if}
                  <dl class="flex flex-wrap gap-x-4 gap-y-1 text-xs">
                    <div class="flex gap-1"><dt class="text-faint">Attempts</dt><dd class="font-mono">{step.attempts}{#if maxAttempts(step) !== undefined}{` (max ${maxAttempts(step)})`}{/if}</dd></div>
                    <div class="flex gap-1"><dt class="text-faint">Usage-limit waits</dt><dd class="font-mono">{step.waits || '—'}</dd></div>
                    <div class="flex gap-1"><dt class="text-faint">Duration</dt><dd class="font-mono">{elapsed(step.started, step.finished)}</dd></div>
                  </dl>
                  {#if copies}<p class="text-xs text-muted [overflow-wrap:anywhere]">{stepSourceLabel(step, sources)}</p><CopyState brief run={run.id} {step} {sources} {fetcher} {attempts} onchanged={copyChanged} />{/if}
                  <a href={`#run/${encodeURIComponent(run.id)}/${encodeURIComponent(step.name)}/report`} class="relative z-10 text-xs text-link hover:underline">{reportState(step)}</a>
                </li>
              {/each}
            </ul>
          {/if}
        </div>
      {:else if tab === 'summary'}
        <div role="tabpanel" aria-label="Run summary" tabindex="0" class="mt-4 space-y-3">
          {#each steps as step (step.name)}
            <article class="panel flex flex-wrap items-center justify-between gap-3 p-4">
              <div class="min-w-0"><a class="font-mono text-link [overflow-wrap:anywhere]" href={`#step/${encodeURIComponent(run.id)}/${encodeURIComponent(step.name)}`}>{step.name}</a><p class="mt-1 text-xs text-muted">{step.attempts} attempts · {step.waits} usage-limit waits · {elapsed(step.started, step.finished)}</p></div>
              <nav class="flex flex-wrap items-center gap-2" aria-label={step.name}><Status state={stepState(step.status)} /><a class="btn-quiet" href={`#run/${encodeURIComponent(run.id)}/${encodeURIComponent(step.name)}/report`}>{reportState(step)}</a>{#if step.page}<a class="btn-quiet" href={`#page/${encodeURIComponent(run.id)}/${encodeURIComponent(step.name)}`}>Page</a>{/if}{#if isTime(step.finished)}<a class="btn-quiet" href={`#raw/${encodeURIComponent(run.id)}/${encodeURIComponent(step.name)}`}>Answer</a>{/if}</nav>
            </article>
          {/each}
        </div>
      {:else}
        <div role="tabpanel" aria-label="Events" tabindex="0" class="pt-4"><div class="mb-2 flex justify-end"><a class="btn-quiet" href={`#logs/run/${encodeURIComponent(run.id)}`}>Open in Logs<Icon name="arrow" /></a></div><Timeline label={`Events of run ${run.id}`} {events} /></div>
      {/if}
    </div>
  {/if}
</section>
