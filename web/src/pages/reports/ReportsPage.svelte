<script lang="ts">
  import { onMount } from 'svelte';
  import { displayZone, instant, plural } from '../../lib/format';
  import { notify, resolve, resolveLoadsOnDestroy } from '../../lib/notices';
  import { readStatus } from '../../lib/page-reads';
  import Empty from '../../lib/ui/Empty.svelte';
  import Icon from '../../lib/ui/Icon.svelte';
  import Status from '../../lib/ui/Status.svelte';

  type StepState = 'running' | 'queued' | 'waiting' | 'done' | 'failed' | 'skipped' | 'canceled';
  type Step = { name: string; slug: string; chain: string; status: string; report: string; attempts: number; waits: number; report_at?: string; finished?: string };
  type Run = { id: string; started: string; finished?: string; steps: Step[] };
  type StatusResponse = { runs: Run[] };

  export let title = 'Reports';
  const pageActive = resolveLoadsOnDestroy('reports');
  let runs: Run[] = [];
  let loading = true;
  let error = '';
  let selectedRun = '';
  let selectedStep = '';
  let poll: ReturnType<typeof setInterval> | undefined;
  let activeLoad: Promise<void> | null = null;

  $: run = runs.find((item) => item.id === selectedRun) ?? runs[0];
  $: reports = run?.steps ?? [];
  $: step = reports.find((item) => item.name === selectedStep) ?? reports.find((item) => item.report === 'ready');

  const readyReports = (steps: Step[]) => plural(steps.filter((item) => item.report === 'ready').length, 'report');
  function stem(name: string) { return name.replace(/\.[^.]+$/, ''); }
  function uiState(state: string): StepState {
    if (['running', 'queued', 'waiting', 'done', 'failed', 'skipped', 'canceled'].includes(state)) return state as StepState;
    if (state === 'retrying' || state === 'paused') return 'waiting';
    return 'queued';
  }
  function reportURL(activeRun: Run, activeStep: Step) {
    const base = new URL('.', window.location.href);
    base.hash = '';
    return new URL(`responses/${encodeURIComponent(activeRun.id)}/${encodeURIComponent(stem(activeStep.name))}.html`, base).href;
  }
  function load(background = false, polling = false): Promise<void> {
    const previous = activeLoad;
    if (polling && previous) return previous;
    const current = (async () => {
      if (previous) await previous;
      if (!pageActive()) return;
      if (!background) loading = true;
      try {
        const result = await readStatus<StatusResponse>(undefined, 50);
        if (!pageActive()) return;
        runs = result.runs ?? [];
        if (!runs.some((item) => item.id === selectedRun)) selectedRun = runs[0]?.id ?? '';
        const selected = runs.find((item) => item.id === selectedRun);
        if (!selected?.steps.some((item) => item.name === selectedStep && item.report === 'ready')) {
          selectedStep = selected?.steps.find((item) => item.report === 'ready')?.name ?? '';
        }
        error = '';
        resolve('load:reports');
      } catch (reason) {
        if (!pageActive()) return;
        if (background && runs.length) notify({ tone: 'error', text: 'Reports could not be updated. Try again or check the Logs page.', key: 'load:reports' });
        else error = reason instanceof Error ? reason.message : String(reason);
      } finally {
        if (pageActive()) loading = false;
      }
    })();
    activeLoad = current;
    return current.finally(() => { if (activeLoad === current) activeLoad = null; });
  }

  function chooseRun(id: string) {
    selectedRun = id;
    selectedStep = runs.find((item) => item.id === id)?.steps.find((item) => item.report === 'ready')?.name ?? '';
  }

  onMount(() => {
    load();
    poll = setInterval(() => load(true, true), 1500);
    return () => { if (poll) clearInterval(poll); };
  });
</script>

<section data-route="responses" aria-label={title} class="min-w-0">
  <h1 class="sr-only">{title}</h1>
  {#if loading}
    <p class="py-12 text-center text-muted" role="status">Loading reports…</p>
  {:else if error && !runs.length}
    <div class="m-4 rounded-panel border border-bad/40 bg-bad/10 px-4 py-3 tab:m-6" role="alert"><p class="text-bad">{error}</p><button type="button" class="btn mt-3" on:click={() => load()}>Try again</button></div>
  {:else if runs.length === 0}
    <Empty title="No reports yet" description="Reports appear here after prompts finish." />
  {:else}
    <div class="desk:grid desk:h-[calc(100dvh-100px)] desk:grid-cols-[212px_292px_minmax(0,1fr)]">
      <nav class="hidden min-h-0 overflow-y-auto border-r border-line desk:block" aria-label="Nights">
        <h2 class="flex h-12 items-center px-4 text-xs font-semibold uppercase tracking-wider text-faint">Nights</h2>
        <ul class="space-y-0.5 px-2 pb-6">
          {#each runs as item (item.id)}
            <li><button type="button" class={`block w-full rounded-ctl px-2.5 py-2 text-left hover:bg-ink-800 ${item.id === run?.id ? 'bg-ink-700 shadow-[inset_2px_0_0_var(--color-accent)]' : ''}`} aria-current={item.id === run?.id ? 'true' : undefined} on:click={() => chooseRun(item.id)}>
              <span class="flex items-baseline justify-between gap-2"><span class="text-sm font-medium">{instant(item.started, { timeZone: $displayZone })}</span><span class="font-mono text-xs text-faint">{readyReports(item.steps)}</span></span>
              <span class="block truncate font-mono text-xs text-faint">{item.id}</span>
            </button></li>
          {/each}
        </ul>
      </nav>

      <section class:hidden={selectedStep !== ''} class="min-h-0 overflow-y-auto border-r border-line pb-8 desk:!block" aria-labelledby="reports-night">
        <div class="px-4 pt-4 tab:px-6 desk:hidden">
          <label class="label" for="report-night">Night</label>
          <select id="report-night" class="input mt-1" value={run?.id} on:change={(event) => chooseRun(event.currentTarget.value)}>
            {#each runs as item}<option value={item.id}>{instant(item.started, { timeZone: $displayZone })} · {item.id}</option>{/each}
          </select>
        </div>
        {#if run}
          <div class="flex h-12 items-center justify-between gap-3 px-4 tab:px-6">
            <h2 id="reports-night" class="font-mono text-xs">{run.id}</h2>
            <a href={`#run/${encodeURIComponent(run.id)}`} class="btn-quiet">Open run<Icon name="chevron-right" size="size-3.5" /></a>
          </div>
          <p class="px-4 text-xs text-muted tab:px-6">Started {instant(run.started, { timeZone: $displayZone })} · {readyReports(reports)}</p>
          {#each Object.entries(reports.reduce<Record<string, Step[]>>((all, item) => { (all[item.chain || 'default'] ||= []).push(item); return all; }, {})) as [chain, items]}
            <h3 class="px-4 pb-1 pt-5 text-xs font-semibold uppercase tracking-wider text-faint tab:px-6">Chain {chain}</h3>
            <ul>
              {#each items as item (item.name)}
                <li>
                  {#if item.report === 'ready'}
                    <button type="button" class={`block min-h-16 w-full px-4 py-2.5 text-left hover:bg-ink-800 tab:px-6 ${item.name === step?.name ? 'bg-ink-700 shadow-[inset_2px_0_0_var(--color-accent)]' : ''}`} aria-current={item.name === step?.name ? 'true' : undefined} on:click={() => selectedStep = item.name}>
                      <span class="block truncate font-mono text-sm">{item.name}</span><Status state={uiState(item.status)} /><span class="mt-1 block truncate text-xs text-muted">Attempt {item.attempts || 1} · {instant(item.report_at || item.finished, { timeZone: $displayZone })}</span>
                    </button>
                  {:else}
                    <div class="min-h-16 px-4 py-2.5 tab:px-6"><span class="block truncate font-mono text-sm text-muted">{item.name}</span><Status state={uiState(item.status)} /><span class="ml-2 text-xs text-faint">{item.report === 'generating' ? 'Generating' : 'No report yet'}</span></div>
                  {/if}
                </li>
              {/each}
            </ul>
          {/each}
        {/if}
      </section>

      {#if run && step}
        <article class="min-w-0 desk:min-h-0" aria-label={`${step.slug} report`}>
          <header class="flex h-12 items-center gap-2 border-b border-line px-4 tab:px-6">
            <button type="button" class="btn-icon desk:hidden" aria-label="Back to reports" on:click={() => selectedStep = ''}><Icon name="back" /></button>
            <p class="min-w-0 flex-1 truncate font-mono text-sm text-muted">{step.name}</p>
            <a class="btn-quiet" href={`#step/${encodeURIComponent(run.id)}/${encodeURIComponent(step.name)}`}><Icon name="step" />Step</a>
            <a class="btn-quiet" href={reportURL(run, step)} target="_blank" rel="noopener"><Icon name="open" />Full page</a>
          </header>
          <iframe class="h-[calc(100dvh-100px)] w-full border-0 bg-ink-950" title={`${step.slug} report`} src={reportURL(run, step)}></iframe>
        </article>
      {:else}
        <div class="hidden place-items-center text-muted desk:grid"><p>No finished report in this run yet.</p></div>
      {/if}
    </div>
  {/if}
</section>
