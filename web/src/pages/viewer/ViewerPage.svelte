<script context="module" lang="ts">
  type StepView = 'report' | 'page';

  let pendingViewFocus: StepView | null = null;
</script>

<script lang="ts">
  import { onMount, tick } from 'svelte';
  import { notify, resolve, resolveLoadsOnDestroy } from '../../lib/notices';
  import { createSerialLoader } from '../../lib/serial-loader';
  import { reportHash } from '../../lib/router';
  import { documentURL, getRoutedRun, hashParts, isTerminal, stem, type Fetcher, type Run, type RunStep } from '../../lib/timeline/run-data';
  import Notice from '../../lib/ui/Notice.svelte';
  import Empty from '../../lib/ui/Empty.svelte';
  import Icon from '../../lib/ui/Icon.svelte';
  import ReportMissing from './ReportMissing.svelte';
  import { lacksAnswer, sizeReport, stripReportChrome } from './embed';

  export let kind: StepView;
  export let title: string;
  export let fetcher: Fetcher | undefined = undefined;
  export let poll = true;
  resolveLoadsOnDestroy(() => kind);

  let run: Run | null = null;
  let step: RunStep | null = null;
  let runID = '';
  let stepName = '';
  let loading = true;
  let error = '';
  let version = 0;
  let appliedVersion = 0;
  let active = true;
  let activeFetcher = fetcher;
  const loads = createSerialLoader();
  let pageElement: HTMLElement;
  let beforeAnswers = false; // The report in the frame has no answer section: it is from before answers were included.

  const ready = (candidate: RunStep, view = kind) => view === 'report' ? candidate.report === 'ready' : !!candidate.page;
  const viewHash = (view: StepView, candidate: RunStep) => view === 'report' ? reportHash(runID, candidate.name) : `#page/${encodeURIComponent(runID)}/${encodeURIComponent(candidate.name)}`;

  function readRoute() {
    const parts = hashParts();
    const nextRun = parts[1] ?? '';
    const nextStep = parts[2] ?? '';
    if (nextRun === runID && nextStep === stepName) return;
    loads.reset();
    // Next and Previous already have the destination step. Keep the header mounted while it refreshes.
    step = nextRun === runID ? run?.steps.find((item) => item.name === nextStep) ?? null : null;
    if (!step || !ready(step)) run = null;
    runID = nextRun;
    stepName = nextStep;
    void load();
  }

  function load(): Promise<void> {
    return loads.run(async () => {
      if (!runID) readRoute();
      if (!runID) return;
      const request = ++version;
      const id = runID;
      const name = stepName;
      if (!run) loading = true;
      try {
        const next = await getRoutedRun(id, fetcher);
        if (!active || request <= appliedVersion || id !== runID || name !== stepName) return;
        appliedVersion = request;
        run = next;
        step = next?.steps.find((item) => item.name === name) ?? null;
        error = ''; loading = false; resolve(`load:${kind}`);
        await restoreViewFocus();
      } catch (caught) {
        if (!active || request <= appliedVersion || id !== runID || name !== stepName) return;
        appliedVersion = request; loading = false;
        if (run) notify({ tone: 'error', text: `${title} could not be updated. Try again or check the Activity page.`, key: `load:${kind}` });
        else error = caught instanceof Error ? caught.message : String(caught);
        await restoreViewFocus();
      }
    });
  }

  function rememberViewFocus(event: MouseEvent, view: StepView) {
    if (view === kind) return;
    if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    if (document.activeElement === event.currentTarget) pendingViewFocus = view;
  }

  async function restoreViewFocus() {
    if (pendingViewFocus !== kind) return;
    await tick();
    if (pendingViewFocus !== kind) return;
    const target = pageElement?.querySelector<HTMLAnchorElement>(`[data-view="${kind}"]`);
    if (!target) return;
    pendingViewFocus = null;
    if (document.activeElement && document.activeElement !== document.body) return;
    target.focus();
  }

  function refresh(polling = false): Promise<void> {
    return loads.run(async () => {
      const request = ++version;
      const id = runID;
      const name = stepName;
      try {
        const next = await getRoutedRun(id, fetcher);
        if (!active || request <= appliedVersion || id !== runID || name !== stepName) return;
        appliedVersion = request; run = next; step = next?.steps.find((item) => item.name === name) ?? null; error = ''; loading = false; resolve(`load:${kind}`);
        await restoreViewFocus();
      } catch (caught) {
        if (!active || request <= appliedVersion || id !== runID || name !== stepName) return;
        appliedVersion = request; loading = false;
        notify({ tone: 'error', text: `${title} could not be updated. Try again or check the Activity page.`, key: `load:${kind}` });
        await restoreViewFocus();
      }
    }, polling);
  }

  function adoptLinks(event: Event) {
    const frame = event.currentTarget as HTMLIFrameElement;
    let links: NodeListOf<HTMLAnchorElement>;
    try { if (!frame.contentDocument) return; if (kind === 'report') { stripReportChrome(frame); beforeAnswers = lacksAnswer(frame); } links = frame.contentDocument.querySelectorAll<HTMLAnchorElement>('a[href]'); } catch { return; }
    for (const anchor of links) {
      const target = new URL(anchor.href);
      const match = /\/(responses|pages|results)\/([^/]+)\/([^/]+)\.(html|md)$/.exec(target.pathname);
      if (match) {
        const view = { responses: 'report', pages: 'page', results: 'step' }[match[1]];
        const linkedRun = decodeURIComponent(match[2]);
        const linkedStem = decodeURIComponent(match[3]);
        const linkedStep = linkedRun === run?.id ? run.steps.find((item) => stem(item.name) === linkedStem) : undefined;
        const linkedName = linkedStep?.name ?? linkedStem + '.md';
        const hash = view === 'report' ? reportHash(linkedRun, linkedName) : `#${view}/${encodeURIComponent(linkedRun)}/${encodeURIComponent(linkedName)}`;
        anchor.href = `${location.pathname}${location.search}${hash}`;
        anchor.target = '_top';
      } else if (target.origin !== location.origin) { anchor.target = '_blank'; anchor.rel = 'noopener'; }
      else { anchor.target = '_top'; }
    }
  }

  onMount(() => {
    active = true;
    document.body.classList.add('viewing');
    readRoute();
    const hash = () => readRoute();
    const visible = () => { if (!document.hidden) void refresh(true); };
    window.addEventListener('hashchange', hash);
    document.addEventListener('visibilitychange', visible);
    const timer = poll ? window.setInterval(visible, 1_500) : undefined;
    return () => { active = false; document.body.classList.remove('viewing'); window.removeEventListener('hashchange', hash); document.removeEventListener('visibilitychange', visible); if (timer !== undefined) window.clearInterval(timer); };
  });

  $: if (fetcher !== activeFetcher) { activeFetcher = fetcher; loads.reset(); void load(); }
  $: available = !!run && !!step && ready(step);
  $: documentTitle = step?.slug || step?.name || title;
  $: url = run && step ? documentURL(`${kind === 'report' ? 'responses' : 'pages'}/${encodeURIComponent(run.id)}/${encodeURIComponent(stem(step.name))}.html`) : '';
  $: candidates = run?.steps.filter((item) => ready(item)) ?? [];
  $: views = (['report', 'page'] as StepView[]).filter((view) => !!step && ready(step, view));
  $: index = step ? candidates.findIndex((item) => item.name === step!.name) : -1;
  $: previous = index > 0 ? candidates[index - 1] : null;
  $: next = index >= 0 && index < candidates.length - 1 ? candidates[index + 1] : null;
  $: frameVersion = kind === 'report' ? step?.report_at
    : `${runID}/${stepName}/${kind}/${step?.status}/${step?.finished}/${step?.attempts}/${step?.page}/${step?.output?.state}/${step?.output?.at}`;
  $: { void frameVersion; void url; beforeAnswers = false; } // Another document says it again when it has loaded.
  // One button for one request: the line with its button takes the place of the one in the header, and only
  // when a new report can be made.
  $: offerNew = beforeAnswers && !!step?.attempts && isTerminal(step.status);
</script>

<section bind:this={pageElement} data-route={kind} aria-label={title} aria-busy={loading} class="min-w-0">
  {#if loading && !run}
    <h1 class="sr-only">{title}</h1><p class="py-12 text-center text-muted" role="status">Loading {title.toLocaleLowerCase()}</p>
  {:else if error && !run}
    <h1 class="sr-only">{title}</h1><Notice action="Try again" onclick={load}><p>{error}</p></Notice>
  {:else if !available && kind === 'report' && step}
    <h1 class="sr-only">{title}</h1><ReportMissing run={runID} {step} {fetcher} onchanged={refresh} />
  {:else if !available}
    <h1 class="sr-only">{title}</h1><Empty title={step && ['queued', 'generating'].includes(step.report ?? '') ? 'The report is being written' : 'Nothing to show here'} description="This view opens by itself as soon as it is ready."><a class="btn-quiet mt-3" href={`#run/${encodeURIComponent(runID)}`}>Back to the run</a></Empty>
  {:else}
    <div class="viewer min-w-0">
      <header class="flex flex-wrap items-center gap-3 border-b border-line pb-3" data-viewer-header>
        <div class="w-full min-w-0 tab:w-auto tab:flex-1"><h1 class="page-title [overflow-wrap:anywhere] tab:truncate">{documentTitle}</h1><p class="font-mono text-xs text-faint">{run?.id}</p></div>
        {#if step && views.length > 1}<nav class="tabs order-3 w-full overflow-x-auto tab:order-none tab:w-auto" aria-label="Views of this step">{#each views as view}<a class="tab" data-view={view} aria-current={kind === view ? 'page' : undefined} href={viewHash(view, step)} on:click={(event) => rememberViewFocus(event, view)}>{view === 'report' ? 'Report' : 'Page'}</a>{/each}</nav>{/if}
        <div class="flex w-full min-w-0 items-center gap-1 overflow-x-auto max-tab:[&>*]:flex-none max-tab:[&>*]:whitespace-nowrap tab:w-auto tab:flex-wrap tab:overflow-visible" data-viewer-links>{#if kind === 'report' && step && !offerNew}<ReportMissing run={runID} {step} {fetcher} onchanged={refresh} />{/if}{#if previous}<a class="btn-quiet" data-key="Previous" href={viewHash(kind, previous)}>Previous</a>{/if}{#if next}<a class="btn-quiet" data-key="Next" href={viewHash(kind, next)}>Next</a>{/if}{#if step}<a class="btn-quiet" href={`#step/${encodeURIComponent(run!.id)}/${encodeURIComponent(step.name)}`}>Step details</a>{/if}<a class="btn-quiet" href={`#run/${encodeURIComponent(run!.id)}/summary`}>Run summary</a><a class="btn-quiet" href={url} target="_blank" rel="noopener"><Icon name="open" />Open in new tab</a></div>
      </header>
      {#if kind === 'report' && step && offerNew}<ReportMissing run={runID} {step} {fetcher} onchanged={refresh} old />{/if}
      {#key frameVersion}
        <iframe use:sizeReport={kind === 'report'} class={`document mt-3 block w-full rounded-panel border border-line bg-ink-950 ${kind === 'report' ? 'min-h-0' : 'h-[calc(100vh-12rem)] min-h-[480px]'}`} src={url} title={`${title} for ${step?.name ?? run?.id}`} on:load={adoptLinks}></iframe>
      {/key}
    </div>
  {/if}
</section>
