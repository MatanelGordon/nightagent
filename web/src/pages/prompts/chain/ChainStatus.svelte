<script lang="ts">
  import Dialog from '../../../lib/ui/Dialog.svelte';
  // The line above the chain: the run that works now, with how far it is and its controls, or what the working
  // hours do, what Run now on the page would start, and the run that finished last.
  import { near, plural } from '../../../lib/format';
  import { actionErrorDetail, notify, resolve } from '../../../lib/notices';
  import { hoursText, weekText, type NextRun } from '../../../lib/runs/hours';
  import { cancelRun, controlRun, isTerminal, isTime, runState, type Run } from '../../../lib/timeline/run-data';
  import Button from '../../../lib/ui/Button.svelte';
  import Icon from '../../../lib/ui/Icon.svelte';
  import Status from '../../../lib/ui/Status.svelte';

  // runs: as the status lists them, the newest first.
  export let runs: Run[] = [];
  export let next: NextRun;
  // takes: what Run now on the page would start; '' where the page does not offer it.
  export let takes = '';
  export let onchanged: () => void | Promise<unknown> = () => undefined;

  let busy = '';
  let stopping = false;

  $: unfinished = runs.filter((item) => !isTime(item.finished));
  // The oldest unfinished run works; the others wait behind it.
  $: run = unfinished.at(-1);
  $: last = runs.find((item) => isTime(item.finished));
  $: finished = run?.steps.filter((step) => isTerminal(step.status)).length ?? 0;
  $: if (!run) stopping = false;
  $: week = weekText(next);
  // Who paused a run decides when it goes on. Past its stop time, Resume sends the steps of a run of the chain
  // that made no attempt on in the chain; a recurring run keeps its own rule.
  $: hoursOver = !!run && isTime(run.stop) && Date.parse(run.stop) <= Date.now() && !run.origin;
  $: paused = !run?.paused ? '' : `Paused. Nothing starts until you resume it.${hoursOver ? ' The working hours of this run are over, so its steps that have not started then go on in the queue.' : ''}`;

  $: total = run?.steps.length || 1;
  $: percent = 100 * finished / total;
  $: failedPercent = 100 * (run?.steps.filter((step) => step.status === 'failed').length ?? 0) / total;
  $: inFlight = run?.steps.filter((step) => step.status === 'running').length ?? 0;

  let stopError = '';
  async function act(key: 'pause' | 'stop', text: string, action: () => Promise<unknown>) {
    const notice = `${key}-run:${run?.id ?? ''}`;
    busy = key;
    stopError = '';
    try { await action(); resolve(notice); stopping = false; await onchanged(); }
    catch (caught) {
      // The question covers the notices, so it says itself why it failed.
      const detail = actionErrorDetail(caught);
      if (key === 'stop') stopError = [text, detail].filter(Boolean).join(' ');
      else notify({ tone: 'error', text, detail, key: notice });
    }
    finally { busy = ''; }
  }
</script>

<div class="flex flex-col gap-3 max-tab:[&_.btn]:min-h-11 tab:flex-row tab:flex-wrap tab:items-center" data-chain-status>
  {#if run}
    <div class="flex min-w-0 flex-1 flex-wrap items-center gap-x-3 gap-y-1">
      <Status state={runState(run)} detail={run.paused ? 'Paused' : ''} />
      <a href={`#run/${encodeURIComponent(run.id)}`} class="font-mono text-sm text-fg underline decoration-line-strong underline-offset-4 hover:decoration-link">{run.id}</a>
      <span class="text-xs text-muted">Since <span class="font-mono text-fg">{near(run.started, { timeZone: next.timezone })}</span> · <span class="font-mono text-fg">{finished}</span> of {plural(run.steps.length, 'step')} finished{#if unfinished.length > 1}{' · '}{plural(unfinished.length - 1, 'more run waits', 'more runs wait')} behind it{/if}</span>
      {#if paused}<p class="w-full text-xs text-warn">{paused}</p>{/if}
      <div class="relative h-1.5 w-full max-w-[420px] overflow-hidden rounded-full bg-line-strong" role="progressbar" aria-label="Steps finished" aria-valuemin={0} aria-valuemax={total} aria-valuenow={finished}>
        <span data-finished class="absolute inset-y-0 left-0 rounded-full bg-ok" style:width={`${percent}%`}></span>
        {#if failedPercent}<span data-failed class="absolute inset-y-0 bg-bad" style:left={`${percent - failedPercent}%`} style:width={`${failedPercent}%`}></span>{/if}
        {#if inFlight}<span data-in-flight class="absolute inset-y-0 rounded-full bg-running motion-safe:animate-pulse" style:left={`${percent}%`} style:width={`${50 * inFlight / total}%`}></span>{/if}
      </div>
    </div>
    <div class="flex flex-wrap items-center gap-2">
      <Button label={run.paused ? 'Resume' : 'Pause'} disabled={!!busy} onclick={() => act('pause', 'The run could not be paused or resumed. Try again or check the Activity page.', () => controlRun(run!.id, run!.paused ? 'resume' : 'pause'))}><Icon name={run.paused ? 'play' : 'pause'} /></Button>
      <Button label="Stop" disabled={!!busy || stopping} onclick={() => stopping = true}><Icon name="stop" /></Button>
    </div>
    {#if stopping}
      <Dialog title="Stop the run" cancel="Keep running" confirm="Stop the run" danger busy={busy === 'stop'} error={stopError} onclose={() => { stopping = false; stopError = ''; }} onconfirm={() => act('stop', 'The run could not be stopped. Try again or check the Activity page.', () => cancelRun(run!))}>
        <p class="mt-2 text-muted">Stop every step of {run.id} that has not finished? Finished work is kept, and the queue goes on with the next prompt.</p>
      </Dialog>
    {/if}
  {:else}
    <p class="min-w-0 flex-1 text-sm text-muted" role="status">{hoursText(next)} {#if week}<span data-week-words>{week}.</span>{' '}{/if}{#if takes}Run now starts {takes}.{' '}{/if}<a class="text-link hover:underline" href="#settings">Open settings</a>{#if last}<span class="block text-xs">Last run <a class="font-mono text-fg underline decoration-line-strong underline-offset-4 hover:decoration-link" href={`#run/${encodeURIComponent(last.id)}`}>{last.id}</a> finished {near(last.finished, { timeZone: next.timezone })}.</span>{/if}</p>
  {/if}
</div>
