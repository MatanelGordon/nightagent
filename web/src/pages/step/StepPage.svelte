<script lang="ts">
  import Dialog from '../../lib/ui/Dialog.svelte';
  import { onMount, tick } from 'svelte';
  import LiveLogViewer from '../../lib/logview/LiveLogViewer.svelte';
  import type { LogConnector } from '../../lib/logview/types';
  import { actionErrorDetail, notify, resolve, resolveLoadsOnDestroy } from '../../lib/notices';
  import Timeline from '../../lib/timeline/Timeline.svelte';
  import {
    controlStep, documentURL, elapsed, formatClock, formatInstant, getRoutedRun, isTerminal, isTime,
    maxAttempts, stem, stepState, type Fetcher, type Run, type RunStep
  } from '../../lib/timeline/run-data';
  import { isMissing, streamSSE } from '../../lib/api';
  import { displayZone, plural } from '../../lib/format';
  import { words } from '../../lib/words';
  import { navigateHash, parseHash, reportHash, stepHash, type StepTab } from '../../lib/router';
  import { createSerialLoader } from '../../lib/serial-loader';
  import Button from '../../lib/ui/Button.svelte';
  import Notice from '../../lib/ui/Notice.svelte';
  import Empty from '../../lib/ui/Empty.svelte';
  import Icon from '../../lib/ui/Icon.svelte';
  import Menu from '../../lib/ui/Menu.svelte';
  import { laneWords } from '../../lib/flow/states';
  import Status from '../../lib/ui/Status.svelte';
  import Tabs from '../../lib/ui/Tabs.svelte';
  import Switch from '../../lib/ui/Switch.svelte';
  import { answerHTML } from '../../logs/ask/markdown';
  import { hasForeignSteps, loadRunSources, showsCopies, stepSourceLabel, type RunSources } from '../run/copy';
  import CopyState from '../run/CopyState.svelte';
  import ReportMissing from '../viewer/ReportMissing.svelte';
  import { sizeReport, stripReportChrome } from '../viewer/embed';
  import { harnessName } from './harness-name';
  import { historyRemovedReason, inPlaceTiming, runAgainHash, type HistoryStep } from '../run/presentation';

  export let title = 'Step';
  export let fetcher: Fetcher | undefined = undefined;
  export let poll = true;
  export let connect: LogConnector = streamSSE;
  resolveLoadsOnDestroy('step');

  // A link in the details is 15 px high: below the tab width its touch area reaches 15 px above and below it, and is 44 px wide at least.
  const touch = 'max-tab:relative max-tab:after:absolute max-tab:after:-inset-y-[15px] max-tab:after:left-1/2 max-tab:after:w-full max-tab:after:min-w-11 max-tab:after:-translate-x-1/2';
  let run: Run | null = null;
  let step: RunStep | null = null;
  let runID = '';
  let stepName = '';
  let rerunIntent = false;
  let loading = true;
  let error = '';
  let busy = '';
  let tab: StepTab = 'log';
  // The tab the address names; without one a done step opens on its answer and any other on its output log.
  let routeTab: StepTab | undefined;
  let rawAnswer = false;
  let confirmAction: 'cancel' | 'rerun' | '' = '';
  let confirmError = '';
  let answer = '';
  let answerError = '';
  let answerLoading = false;
  let answerFor = '';
  let answerVersion = 0;
  let activeFetcher = fetcher;
  const loads = createSerialLoader();
  let version = 0;
  let appliedVersion = 0;
  let active = true;
  let actionsElement: HTMLDivElement;
  let previousFinished: boolean | undefined;
  let runSources: RunSources | null = null;
  let sourcesAsked = false;

  function readRoute() {
    const route = parseHash(window.location.hash);
    if (route.id !== 'step') return;
    const nextRun = route.params.run ?? '';
    const nextStep = route.params.step ?? '';
    routeTab = route.params.tab as StepTab | undefined;
    if (nextRun !== runID || nextStep !== stepName) {
      loads.reset();
      runID = nextRun; stepName = nextStep; rerunIntent = route.params.rerun === 'rerun'; run = null; step = null; answer = ''; answerFor = ''; answerVersion++; previousFinished = undefined; void load();
    } else {
      rerunIntent = route.params.rerun === 'rerun';
      if (step) tab = routeTab ?? firstTab(step);
    }
  }

  const firstTab = (of: RunStep | null): StepTab => of?.status === 'done' ? 'answer' : 'log';

  // A chosen tab has an address, so it can be linked, reloaded and left with Back.
  function openTab(next: StepTab) {
    if (next === tab) return;
    tab = next;
    navigateHash(stepHash(runID, stepName, next, rerunIntent));
  }

  function load(): Promise<void> {
    return loads.run(async () => {
      if (!runID || !stepName) readRoute();
      if (!runID || !stepName) return;
      const request = ++version;
      const id = runID;
      const name = stepName;
      if (!run) loading = true;
      try {
        const next = await getRoutedRun(id, fetcher);
        if (!active || request <= appliedVersion || id !== runID || name !== stepName) return;
        appliedVersion = request;
        run = next;
        const candidate = next?.steps.find((item) => item.name === name) ?? null;
        if (!step) tab = routeTab ?? firstTab(candidate);
        step = candidate;
        error = ''; loading = false; resolve('load:step');
      } catch (caught) {
        if (!active || request <= appliedVersion || id !== runID || name !== stepName) return;
        appliedVersion = request; loading = false;
        if (isMissing(caught)) { run = null; step = null; error = ''; resolve('load:step'); }
        else if (step) notify({ tone: 'error', text: 'The step could not be updated. Try again or check the Activity page.', key: 'load:step' });
        else error = caught instanceof Error ? caught.message : String(caught);
      }
    });
  }

  function refresh(polling = false): Promise<void> {
    return loads.run(async () => {
      const request = ++version;
      const id = runID;
      const name = stepName;
      try {
        const latest = await getRoutedRun(id, fetcher);
        if (!active || request <= appliedVersion || id !== runID || name !== stepName) return;
        appliedVersion = request; run = latest; step = latest?.steps.find((item) => item.name === name) ?? null; error = ''; loading = false; resolve('load:step');
      } catch (caught) {
        if (!active || request <= appliedVersion || id !== runID || name !== stepName) return;
        appliedVersion = request; loading = false;
        // A run that is gone is said once on the page, not in a notice on every poll.
        if (isMissing(caught)) { run = null; step = null; error = ''; resolve('load:step'); }
        else if (step || !polling) notify({ tone: 'error', text: 'The step could not be updated. Try again or check the Activity page.', key: 'load:step' });
      }
    }, polling);
  }

  async function loadSources() {
    const next = await loadRunSources(runSources, fetcher);
    if (active) runSources = next;
  }

  async function copyChanged() { await Promise.all([refresh(), loadSources()]); }

  async function act(action: 'cancel' | 'retry' | 'rerun') {
    if (!step) return;
    const noticeKey = `${action}-step:${runID}:${step.name}`;
    const text = action === 'cancel'
      ? 'The step could not be canceled. Try again or check the Activity page.'
      : action === 'rerun'
        ? 'The step could not be rerun. Try again or check the Activity page.'
        : 'The step could not be retried. Try again or check the Activity page.';
    busy = action;
    confirmError = '';
    try { await controlStep(runID, step.name, action, fetcher); if (action !== 'cancel') showLog(); resolve(noticeKey); confirmAction = ''; await refresh(); }
    catch (caught) {
      // An open question covers the notices, so it says itself why it failed.
      const detail = actionErrorDetail(caught);
      if (confirmAction) confirmError = [text, detail].filter(Boolean).join(' ');
      else notify({ tone: 'error', text, detail, key: noticeKey });
    }
    finally { busy = ''; }
  }

  // A new attempt is watched in the output log; an address that named another tab is corrected in place.
  function showLog() {
    tab = 'log';
    if (!routeTab || routeTab === 'log') return;
    routeTab = 'log';
    window.history.replaceState(window.history.state, '', `${window.location.pathname}${window.location.search}${stepHash(runID, stepName, 'log', rerunIntent)}`);
  }

  function choose(action: string) {
    if (action === 'rerun') confirmAction = 'rerun';
    else void act(action as 'retry');
  }

  async function loadAnswer() {
    if (!step) return;
    const key = `${runID}/${step.name}/${step.attempts}/${step.status}/${step.finished}/${step.output?.state ?? ''}/${step.output?.at ?? ''}`;
    if (answerFor === key) return;
    const request = ++answerVersion;
    answerLoading = true; answerError = ''; answer = '';
    try {
      const response = await (fetcher ?? fetch)(documentURL(`results/${encodeURIComponent(runID)}/${encodeURIComponent(stem(step.name))}.md`));
      if (!response.ok) throw new Error((await response.text()).trim() || `Answer unavailable (${response.status})`);
      const text = await response.text();
      if (active && request === answerVersion) { answer = text; answerFor = key; }
    } catch (caught) { if (active && request === answerVersion) { answerError = caught instanceof Error ? caught.message : String(caught); answerFor = key; } }
    finally { if (active && request === answerVersion) answerLoading = false; }
  }

  async function moveFocusOnFinish(nextFinished: boolean) {
    const focused = previousFinished !== undefined && previousFinished !== nextFinished && actionsElement?.contains(document.activeElement)
      ? document.activeElement as HTMLElement
      : null;
    previousFinished = nextFinished;
    if (focused) {
      await tick();
      if (!focused.isConnected) actionsElement?.querySelector<HTMLElement>('button:not([disabled]), a[href]')?.focus();
    }
  }

  onMount(() => {
    active = true;
    readRoute();
    const hash = () => readRoute();
    window.addEventListener('hashchange', hash);
    const timer = poll ? window.setInterval(() => refresh(true), 1_500) : undefined;
    const sourceTimer = poll ? window.setInterval(() => { if (sourcesAsked) void loadSources(); }, 6_000) : undefined;
    return () => { active = false; if (sourceTimer !== undefined) window.clearInterval(sourceTimer); window.removeEventListener('hashchange', hash); if (timer !== undefined) window.clearInterval(timer); };
  });

  $: if (fetcher !== activeFetcher) { activeFetcher = fetcher; loads.reset(); readRoute(); void load(); }
  $: if (tab === 'answer' && step) void loadAnswer();
  $: timeline = step?.events.map((event) => ({ at: event.at, status: stepState(event.status), title: event.status === 'waiting_for_budget' ? words.usageLimitWait : event.status.replaceAll('_', ' ').replace(/^./, (letter) => letter.toUpperCase()), note: event.note })) ?? [];
  $: finalReason = step?.events.at(-1)?.note ?? '';
  $: finished = !!step && isTerminal(step.status);
  $: if (step) void moveFocusOnFinish(finished);
  $: maximumAttempts = step ? maxAttempts(step) : undefined;
  $: reportURL = step ? documentURL(`responses/${encodeURIComponent(runID)}/${encodeURIComponent(stem(step.name))}.html`) : '';
  $: output = step?.output;
  $: when = isTime(output?.at) ? formatInstant(output?.at, { timeZone: $displayZone }) : '';
  $: outputNote = output?.state === 'cut'
    ? `Stored up to ${output.limit_mb ?? 0} MB of an attempt${when ? ', cut on ' + when : '.'}`
    : output?.state === 'removed' ? `Removed after ${plural(output.keep_days ?? 0, 'day')}${when ? ', on ' + when : '.'}` : '';
  $: removedReason = run ? historyRemovedReason(run) : '';
  $: sourceStep = step as HistoryStep | null;
  $: if (!sourcesAsked && sourceStep && hasForeignSteps([sourceStep])) { sourcesAsked = true; void loadSources(); }
  $: copies = !!sourceStep && showsCopies([sourceStep], runSources);
  $: sources = runSources?.items ?? null;
  $: rerunOf = (step as HistoryStep | null)?.rerun_of;
  $: logsHref = run && step ? `#activity/step/${encodeURIComponent(run.id)}/${encodeURIComponent(step.name)}` : '';
  $: blocked = !!busy || !!removedReason;
  // The first one is the visible button, or the second at the address …/rerun; the others are in the menu.
  $: inPlace = [
    { value: 'retry', label: 'Retry', icon: 'retry', disabled: blocked, reason: removedReason },
    { value: 'rerun', label: 'Rerun chain from here', icon: 'retry', disabled: blocked, reason: removedReason }
  ];
  $: shown = inPlace[rerunIntent ? 1 : 0];
  $: more = run && step ? [
    ...inPlace.filter((item) => item !== shown),
    { href: runAgainHash(run, [step]), label: 'Run again', icon: 'play', disabled: !!removedReason, reason: removedReason },
    { href: logsHref, label: 'Open in Activity', icon: 'logs' }
  ] : [];
</script>

<section data-route="step" aria-label={title} aria-busy={loading} class="min-w-0">
  {#if loading && !step}
    <h1 class="sr-only">{title}</h1><Empty title="Loading step…" state="loading" />
  {:else if !step || !run}
    <h1 class="sr-only">{title}</h1>{#if error}<Notice action="Try again" onclick={load}><p>{error}</p></Notice>{:else}<Empty title={run ? 'This step does not exist or was deleted.' : 'This run does not exist or was deleted.'}><a class="btn-quiet" href="#runs">Back to Runs</a></Empty>{/if}
  {:else}
    <header class="grid gap-y-2 border-b border-line pb-5 desk:grid-cols-[minmax(0,max-content)_minmax(0,1fr)_auto] desk:items-center desk:gap-x-3">
      <h1 class="page-title min-w-0 break-all" title={step.name}>{step.name}</h1>
      <p class="flex flex-wrap items-center gap-x-3 gap-y-1"><Status state={stepState(step.status)} {...laneWords(step)} /><span class="text-xs text-faint">Attempt <span class="font-mono text-muted">{step.attempts}</span>{#if maximumAttempts !== undefined}{' of '}<span class="font-mono text-muted">{maximumAttempts}</span>{/if}</span></p>
      <div bind:this={actionsElement} data-run-actions class="mt-1 flex w-full flex-wrap items-start gap-1 max-tab:[&_a]:min-h-11 max-tab:[&_button]:min-h-11 desk:col-start-3 desk:row-span-3 desk:row-start-1 desk:mt-0 desk:ml-5 desk:w-auto desk:self-start">
        {#if finished && step.status !== 'moved'}
          <button type="button" class={step.status === 'failed' && shown.value === 'retry' ? 'btn-primary' : 'btn'} title={inPlaceTiming} disabled={shown.disabled} on:click={() => choose(shown.value)}><Icon name={shown.icon} />{shown.label}</button>
          <div class="ml-auto flex"><Menu label="More actions" dots items={more} onselect={choose} /></div>
        {:else}
          <!-- A moved step runs from the chain by itself, so nothing here may start it a second time. -->
          {#if finished}<a class="btn-quiet" href="#prompts"><Icon name="prompts" />See it in the queue</a>{:else}<Button label="Cancel" disabled={!!busy} onclick={() => confirmAction = 'cancel'}><Icon name="x" /></Button>{/if}
          <a class="btn-quiet" href={logsHref}><Icon name="logs" />Open in Activity</a>
        {/if}
      </div>
      {#if finalReason}<p class="mt-1 max-w-[80ch] text-sm text-muted desk:col-span-2">{finalReason}</p>{/if}
      {#if rerunOf}<p class="text-xs text-faint desk:col-span-2">Rerun of <a class="link font-mono" href={`#step/${encodeURIComponent(rerunOf.run)}/${encodeURIComponent(rerunOf.step)}`}><span class="whitespace-nowrap">{rerunOf.run}</span>/{rerunOf.step}</a>{rerunOf.edited ? ' · edited' : ''}</p>{/if}
      <p class="text-xs text-faint desk:col-span-2">Chain {step.chain || 'default'} · {isTime(step.finished) ? `ended ${formatClock(step.finished, { timeZone: $displayZone })} after ${elapsed(step.started, step.finished)}` : `started ${formatClock(step.started, { timeZone: $displayZone })}`} · run <a href={`#run/${encodeURIComponent(run.id)}`} class="link whitespace-nowrap font-mono">{run.id}</a></p>
      {#if copies && sourceStep}<div class="flex min-w-0 flex-wrap items-baseline gap-x-3 gap-y-1 text-xs text-faint desk:col-span-2" role="group" aria-label="Answer back at the source"><span class="min-w-0 break-words">From <span class="text-muted">{stepSourceLabel(sourceStep, sources)}</span>{#if sourceStep.file && sourceStep.file !== sourceStep.name}{' '}<span class="break-all font-mono">{sourceStep.file}</span>{/if}</span>{#key `${run.id}/${sourceStep.name}`}<CopyState run={run.id} step={sourceStep} {sources} {fetcher} onchanged={copyChanged} />{/key}</div>{/if}
      <div id="detail-facts" class="text-xs text-warn desk:col-span-2 empty:hidden">{#if outputNote}<p>{outputNote}</p>{/if}</div>
    </header>
    {#if removedReason}<p class="mt-3 text-xs text-warn" role="status">{removedReason}</p>{/if}

    {#if confirmAction}
      <Dialog title={confirmAction === 'cancel' ? 'Cancel step' : 'Rerun chain'} cancel="Go back" confirm={confirmAction === 'cancel' ? 'Cancel step' : 'Rerun chain'} danger busy={!!busy} error={confirmError} onclose={() => { confirmAction = ''; confirmError = ''; }} onconfirm={() => act(confirmAction as 'cancel' | 'rerun')}><p class="mt-2 text-muted">{confirmAction === 'cancel' ? 'Cancel this active step? Its log and completed work are kept.' : `Rerun this step and every following step in its chain? Their results are replaced. A following step that cannot run again, because another step it waits for was canceled, was skipped or failed, keeps its result. ${inPlaceTiming}.`}</p></Dialog>
    {/if}

    <div class="mt-4 grid min-w-0 gap-8 desk:grid-cols-[minmax(0,1fr)_300px] desk:gap-10">
      <div class="min-w-0">
        <Tabs label="Step views" value={tab} tabs={[{ value: 'answer', label: 'Answer' }, { value: 'report', label: 'Report' }, { value: 'log', label: 'Output log' }]} onchange={(next) => openTab(next as StepTab)} />
        {#if tab === 'log'}
          <div role="tabpanel" aria-label="Output log" tabindex="0" class="mt-4"><LiveLogViewer run={run.id} step={step.name} finished={isTerminal(step.status)} attempts={Math.max(1, step.attempts)} currentAttempt={Math.max(1, step.attempts)} {connect} /></div>
        {:else if tab === 'answer'}
          <div role="tabpanel" aria-label="Answer" tabindex="0" class="mt-5 max-w-[68ch]">{#if step?.output_line}<p data-testid="output-line" class="mb-3 text-xs text-muted [overflow-wrap:anywhere]">{step.output_line}</p>{/if}{#if answerLoading}<Empty title="Loading answer" state="loading" />{:else if answerError}<div role="alert"><p class="text-bad">{answerError}</p><Button label="Try again" variant="quiet" onclick={() => { answerFor = ''; void loadAnswer(); }} /></div>{:else if answer}<div class="mb-3 flex items-center justify-end gap-1 text-xs text-muted">Raw <Switch label="Raw" checked={rawAnswer} onchange={(checked) => rawAnswer = checked} /></div>{#if rawAnswer}<pre class="whitespace-pre-wrap font-mono text-sm [overflow-wrap:anywhere]">{answer}</pre>{:else}<div class="space-y-3 text-sm leading-relaxed [overflow-wrap:anywhere] [&_h1]:text-xl [&_h2]:text-base [&_h3]:font-semibold [&_ul]:list-disc [&_ol]:list-decimal [&_li]:ml-5 [&_code]:font-mono">{@html answerHTML(answer, new Set(), true, new Set(), true)}</div>{/if}{:else}<p role="status" class="text-muted">No final answer was stored.</p>{/if}</div>
        {:else if tab === 'report'}
          <div role="tabpanel" aria-label="Report" tabindex="0" class="mt-4">{#if step.report === 'ready'}<div class="mb-2 flex items-center justify-between gap-3"><ReportMissing run={run.id} {step} {fetcher} onchanged={refresh} /><a href={reportHash(run.id, step.name)} class="btn-quiet"><Icon name="open" />Open full page</a></div><iframe use:sizeReport src={reportURL} on:load={(event) => stripReportChrome(event.currentTarget as HTMLIFrameElement)} title={`Report for ${step.name}`} class="block w-full rounded-panel border border-line bg-ink-950"></iframe>{:else}<ReportMissing run={run.id} {step} {fetcher} onchanged={refresh} />{/if}</div>
        {/if}
      </div>
      <aside class="min-w-0" aria-label="Step details"><h2 class="eyebrow mb-3">Details</h2><dl class="kv text-xs"><dt>Run</dt><dd><a href={`#run/${encodeURIComponent(run.id)}`} class={`font-mono link ${touch}`}>{run.id}</a></dd><dt>Chain</dt><dd>{step.chain || 'default'}</dd>{#if copies && sourceStep}<dt>Source</dt><dd>{stepSourceLabel(sourceStep, sources)}</dd>{/if}<dt>Harness</dt><dd>{#if step.harness}<a href="#settings/harness" class={`link ${touch}`} title={step.harness}>{harnessName(step.harness)}</a>{:else}—{/if}</dd><dt>Attempt</dt><dd>{step.attempts}{#if maximumAttempts !== undefined}{' of '}{maximumAttempts}{/if}</dd><dt>Ran</dt><dd>{elapsed(step.started, step.finished)}</dd><dt>Usage-limit waits</dt><dd>{step.waits}</dd><dt>Session</dt><dd class="font-mono">{step.session || '—'}</dd>{#if step.branch}<dt>Branch</dt><dd class="font-mono text-xs">{step.branch}</dd>{/if}</dl>{#if step.commits}<h3 class="eyebrow mt-6">Commits</h3><pre class="mt-2 overflow-x-auto rounded-panel bg-ink-950 p-3 font-mono text-xs">{step.commits}</pre>{/if}{#if step.diff}<a class="btn-quiet mt-2" href={documentURL(`results/${encodeURIComponent(run.id)}/${encodeURIComponent(stem(step.name))}.diff`)} target="_blank" rel="noopener">Diff</a>{/if}<h2 class="eyebrow mb-3 mt-8">Timeline</h2><Timeline label="Step timeline" events={timeline} /></aside>
    </div>
  {/if}
</section>
