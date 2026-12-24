<script lang="ts">
  import { onMount } from 'svelte';
  import ChainGraph from '../../lib/flow/ChainGraph.svelte';
  import { actionErrorDetail, notify, resolve, resolveLoadsOnDestroy } from '../../lib/notices';
  import { readStatus } from '../../lib/page-reads';
  import { startProblem } from '../../lib/runs';
  import StartReason from '../../lib/runs/StartReason.svelte';
  import { clock, duration, elapsed, instant, nightly } from '../../lib/format';
  import Button from '../../lib/ui/Button.svelte';
  import Empty from '../../lib/ui/Empty.svelte';
  import Icon from '../../lib/ui/Icon.svelte';
  import Status from '../../lib/ui/Status.svelte';
  import {
    controlRun, controlStep, isTime,
    runState, startRun, stepState, type Fetcher, type Run, type StatusResponse
  } from '../../lib/timeline/run-data';
  import { graphForRun } from '../run/graph';
  import { inPlaceTiming, runTriggerLabel } from '../run/presentation';

  type QueueStatus = { entries: number; chains: number; joins: number };
  type TonightStatus = StatusResponse & { queue?: QueueStatus };

  export let title = 'Tonight';
  export let fetcher: Fetcher | undefined = undefined;
  export let poll = true;
  const pageActive = resolveLoadsOnDestroy('tonight');

  let status: TonightStatus | null = null;
  let loading = true;
  let error = '';
  let busy = '';
  let activeFetcher: Fetcher | null = null;
  let activeLoad: Promise<void> | null = null;
  let fetcherVersion = 0;

  function load(polling = false): Promise<void> {
    const version = fetcherVersion;
    const previous = activeLoad;
    if (polling && previous) return previous;
    const current = (async () => {
      if (previous) await previous;
      if (!pageActive()) return;
      if (!status) loading = true;
      try {
        const next = await readStatus(fetcher);
        if (!pageActive() || version !== fetcherVersion) return;
        status = next as TonightStatus;
        error = '';
        resolve('load:tonight');
      } catch (caught) {
        if (!pageActive() || version !== fetcherVersion) return;
        if (status) notify({ tone: 'error', text: 'Tonight could not be updated. Try again or check the Logs page.', key: 'load:tonight' });
        else error = caught instanceof Error ? caught.message : String(caught);
      } finally {
        if (pageActive() && version === fetcherVersion) loading = false;
      }
    })();
    activeLoad = current;
    return current.finally(() => { if (activeLoad === current) activeLoad = null; });
  }

  function actionNotice(kind: 'start' | 'pause' | 'retry', key: string) {
    if (kind === 'start') return { key: 'start-run', text: '' };
    if (kind === 'pause') return { key: `pause-run:${run?.id ?? ''}`, text: 'The run could not be paused or resumed. Try again or check the Logs page.' };
    return { key: `retry-step:${run?.id ?? ''}:${key}`, text: 'The step could not be retried. Try again or check the Logs page.' };
  }

  async function runAction(key: string, kind: 'start' | 'pause' | 'retry', action: () => Promise<unknown>) {
    const notice = actionNotice(kind, key);
    busy = key;
    try { await action(); resolve(notice.key); await load(); }
    catch (caught) { notify({ tone: 'error', text: kind === 'start' ? startProblem(caught).text : notice.text, detail: kind === 'start' ? undefined : actionErrorDetail(caught), key: notice.key }); }
    finally { busy = ''; }
  }

  onMount(() => {
    const timer = poll ? window.setInterval(() => load(true), 1_500) : undefined;
    return () => { if (timer !== undefined) window.clearInterval(timer); };
  });

  $: if (fetcher !== activeFetcher) { activeFetcher = fetcher ?? null; fetcherVersion += 1; activeLoad = null; void load(); }
  $: run = status?.runs.filter((item) => !isTime(item.finished)).at(-1) ?? status?.runs[0] ?? null;
  $: graph = run ? graphForRun(run) : { nodes: [], edges: [], lanes: [] };
  $: attention = run?.steps.filter((step) => ['failed', 'waiting_for_budget', 'retrying', 'canceled', 'not_started'].includes(step.status)) ?? [];
  $: latestEvents = run ? run.steps.flatMap((step) => step.events.map((event) => ({ ...event, step: step.name }))).sort((a, b) => new Date(b.at).valueOf() - new Date(a.at).valueOf()).slice(0, 5) : [];
  $: finished = run?.steps.filter((step) => ['done', 'failed', 'skipped', 'not_started', 'canceled'].includes(step.status)).length ?? 0;
  $: statusCounts = run ? ['done', 'failed', 'skipped', 'running', 'waiting_for_budget', 'retrying'].map((state) => ({ state, count: run!.steps.filter((step) => step.status === state || (state === 'skipped' && step.status === 'not_started')).length })) : [];
  $: startUnavailable = status?.start?.ok === false;

  const stateColor = (state: string) => ({ done: 'bg-ok', failed: 'bg-bad', skipped: 'bg-faint/60', running: 'bg-info', waiting_for_budget: 'bg-warn', retrying: 'bg-warn' })[state] ?? 'bg-line-strong';
  const describe = (state: string) => state === 'waiting_for_budget' ? 'waiting' : state;
  const live = (run: Run) => !isTime(run.finished);
</script>

<section data-route="tonight" aria-label={title} aria-busy={loading} class="min-w-0">
  <h1 class="sr-only">{title}</h1>
  {#if loading && !status}
    <p class="py-12 text-center text-muted" role="status">Loading tonight</p>
  {:else if error && !status}
    <div class="panel p-5" role="alert"><p class="text-bad">{error}</p><div class="mt-3"><Button label="Try again" onclick={() => load()} /></div></div>
  {:else if status && !run}
    <div data-run-actions class="flex w-full flex-wrap items-center justify-end gap-x-3 gap-y-1 desk:w-auto"><StartReason state={status.start} /><Button label="Run now" variant="primary" disabled={busy === 'start' || startUnavailable} onclick={() => runAction('start', 'start', () => startRun(fetcher))}><Icon name="play" /></Button></div>
    <Empty title="Ready for the first run" description="Add prompts to the shared inbox. They will appear here as soon as the run starts."><a class="btn-quiet mt-3" href="#prompts">Open prompts</a></Empty>
  {:else if run}
    <section aria-label="Tonight's run" class="border-b border-line pb-6">
      <div class="flex flex-wrap items-center gap-x-4 gap-y-3">
        <div data-run-summary class="flex w-full min-w-0 flex-wrap items-center gap-x-3 gap-y-1 desk:w-auto desk:flex-1">
          <Status state={runState(run)} detail={run.paused ? 'Paused' : ''} />
          <a href={`#run/${encodeURIComponent(run.id)}`} class="font-mono text-[13px] text-fg underline decoration-line-strong underline-offset-4 hover:decoration-accent">{run.id}</a>
          <span class="text-[12px] text-faint">{runTriggerLabel(run)} · {run.steps.length} {run.steps.length === 1 ? 'step' : 'steps'} in {graph.lanes.length} {graph.lanes.length === 1 ? 'chain' : 'chains'}</span>
        </div>
        <div data-run-actions class="flex w-full flex-wrap items-center justify-end gap-x-3 gap-y-1 desk:w-auto">
          {#if live(run)}
            <Button label={run.paused ? 'Resume' : 'Pause'} disabled={busy === 'pause'} onclick={() => runAction('pause', 'pause', () => controlRun(run!.id, run!.paused ? 'resume' : 'pause', fetcher))}><Icon name={run.paused ? 'play' : 'pause'} /></Button>
          {:else}
            <StartReason state={status?.start} /><Button label="Run now" variant="primary" disabled={busy === 'start' || startUnavailable} onclick={() => runAction('start', 'start', () => startRun(fetcher))}><Icon name="play" /></Button>
          {/if}
        </div>
      </div>
      <div class="mt-5 grid gap-6 tab:grid-cols-2 tab:gap-10">
        <div>
          <div class="flex items-baseline justify-between gap-3 text-[12px] text-muted"><span>Since <span class="whitespace-nowrap font-mono text-fg">{clock(run.started)}</span></span><span><span class="font-mono text-fg">{elapsed(run.started, run.finished)}</span> elapsed</span></div>
          <div class="mt-2.5 h-1.5 overflow-hidden rounded-full bg-ink-700" role="img" aria-label={`Run started ${instant(run.started)}`}><div class="h-full bg-muted/35" style={`width:${Math.min(100, Math.max(4, (Date.now() - new Date(run.started).valueOf()) / (8 * 60 * 60 * 10)))}%`}></div></div>
        </div>
        <div>
          <div class="flex items-baseline justify-between gap-3 text-[12px] text-muted"><span><span class="font-mono text-fg">{finished}</span> of <span class="font-mono text-fg">{run.steps.length}</span> steps finished</span><span>{run.paused ? 'paused' : runState(run)}</span></div>
          <div class="mt-2.5 flex h-1.5 gap-[3px]" role="img" aria-label={statusCounts.filter((item) => item.count).map((item) => `${item.count} ${describe(item.state)}`).join(', ')}>
            {#each run.steps as step}<span class={`flex-1 ${stateColor(step.status)}`}></span>{/each}
          </div>
          <ul class="mt-2.5 flex flex-wrap gap-x-4 gap-y-1" aria-hidden="true">
            {#each statusCounts.filter((item) => item.count) as item}<li class="st"><i class={`dot ${stateColor(item.state)}`}></i>{item.count} {describe(item.state)}</li>{/each}
          </ul>
        </div>
      </div>
    </section>

    <div class="mt-6 grid min-w-0 gap-9 desk:grid-cols-[minmax(0,1fr)_340px] desk:grid-rows-[auto_auto_1fr] desk:gap-x-10">
      <section aria-labelledby="chains-heading" class="min-w-0 desk:col-span-2 desk:row-start-1">
        <div class="mb-2 flex flex-wrap items-baseline gap-x-3"><h2 id="chains-heading" class="text-[11px] font-semibold uppercase tracking-wider text-faint">Chains</h2><p class="text-[12px] text-faint">Steps run in order</p></div>
        <ChainGraph label={`Tonight's run ${run.id}`} nodes={graph.nodes} edges={graph.edges} lanes={graph.lanes} wide />
      </section>

      <section aria-labelledby="attention-heading" class="desk:col-start-2 desk:row-start-2">
        <h2 id="attention-heading" class="flex items-center gap-2 text-[11px] font-semibold uppercase tracking-wider text-faint">Needs attention <span class="font-mono text-muted">{attention.length}</span></h2>
        {#if attention.length}
          <ul class="mt-2 divide-y divide-line/60 border-y border-line/60">
            {#each attention as step (step.name)}
              <li class="py-3">
                <div class="flex items-center justify-between gap-3"><a href={`#step/${encodeURIComponent(run.id)}/${encodeURIComponent(step.name)}`} class="min-w-0 truncate font-mono text-fg hover:text-accent">{step.name}</a><Status state={stepState(step.status)} detail={['waiting_for_budget', 'retrying'].includes(step.status) && isTime(step.next) ? `retries in ${duration(new Date(step.next).valueOf() - Date.now())}` : ''} /></div>
                <p class="mt-1 text-[12.5px] text-muted">{step.events.at(-1)?.note ?? 'Open the step to see what happened.'}</p>
                <div class="mt-1 -ml-2.5 flex flex-wrap items-start"><a class="btn-quiet" href={`#step/${encodeURIComponent(run.id)}/${encodeURIComponent(step.name)}`}>Log</a>{#if step.report === 'ready'}<a class="btn-quiet" href={`#report/${encodeURIComponent(run.id)}/${encodeURIComponent(step.name)}`}>Report</a>{/if}{#if ['failed', 'skipped', 'not_started', 'canceled'].includes(step.status)}<div class="inline-flex flex-col items-start"><Button label="Retry" variant="quiet" disabled={busy === step.name} onclick={() => runAction(step.name, 'retry', () => controlStep(run!.id, step.name, 'retry', fetcher))}><Icon name="retry" /></Button><span class="px-2.5 text-[11px] text-faint">{inPlaceTiming}</span></div>{/if}</div>
              </li>
            {/each}
          </ul>
        {:else}<p class="mt-2 text-[12.5px] text-muted">Nothing needs attention.</p>{/if}
      </section>

      <section aria-labelledby="events-heading" class="min-w-0 desk:col-start-1 desk:row-start-2 desk:row-span-2">
        <div class="flex items-baseline justify-between gap-3"><h2 id="events-heading" class="text-[11px] font-semibold uppercase tracking-wider text-faint">Latest events</h2><a href={`#logs/run/${encodeURIComponent(run.id)}`} class="text-[12px] text-muted hover:text-fg">All in Logs</a></div>
        {#if latestEvents.length}<ol class="mt-2 divide-y divide-line/60 border-y border-line/60">{#each latestEvents as event (`${event.step}-${event.at}-${event.status}`)}<li class="grid grid-cols-[max-content_minmax(0,1fr)] gap-x-3 py-2 tab:grid-cols-[max-content_150px_minmax(0,1fr)]"><time class="whitespace-nowrap font-mono text-[12px] text-faint">{clock(event.at)}</time><span class="font-mono text-[12px] text-muted">{event.status}</span><span class="col-start-2 truncate text-muted tab:col-start-auto">{event.step}{#if event.note}: {event.note}{/if}</span></li>{/each}</ol>{:else}<p class="mt-2 text-muted" role="status">No events yet</p>{/if}
      </section>

      <section aria-labelledby="next-heading" class="desk:col-start-2 desk:row-start-3">
        <h2 id="next-heading" class="text-[11px] font-semibold uppercase tracking-wider text-faint">Next</h2>
        <ul class="mt-2 divide-y divide-line/60 border-y border-line/60 text-[12.5px]">
          <li class="flex items-start justify-between gap-4 py-2.5"><div><a href="#prompts" class="font-medium text-fg hover:text-accent">Scheduled prompts</a><p class="text-faint">{status?.queue ? `${status.queue.entries} ${status.queue.entries === 1 ? 'prompt' : 'prompts'} · ${status.queue.chains} ${status.queue.chains === 1 ? 'chain' : 'chains'} · ${status.queue.joins} ${status.queue.joins === 1 ? 'join' : 'joins'}` : 'Queue unavailable'}</p></div>{#if isTime(status?.next)}<p class="font-mono text-fg">{nightly(status?.next, { timeZone: status?.timezone })}</p>{:else}<div class="text-right"><p class="text-fg">No nightly run scheduled</p><a class="text-accent hover:underline" href="#settings">Set a schedule</a></div>{/if}</li>
          {#if status?.recurring?.next_at}<li class="flex items-start justify-between gap-4 py-2.5"><div><a href="#schedules" class="font-medium text-fg hover:text-accent">Recurring prompt</a><p class="text-faint">{status.recurring.waiting_count} waiting</p></div><p class="font-mono text-fg">{nightly(status.recurring.next_at, { timeZone: status.timezone })}</p></li>{/if}
        </ul>
      </section>
    </div>
  {/if}
</section>
