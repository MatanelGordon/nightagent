<script lang="ts">
  // The line above the chain: the run that works now, with how far it is and its controls, or what the working
  // hours do and the run that finished last, with Run now for a start outside the hours.
  import { near, plural } from '../../../lib/format';
  import { actionErrorDetail, notify, resolve } from '../../../lib/notices';
  import type { StartState } from '../../../lib/runs';
  import { hoursText, type NextRun } from '../../../lib/runs/hours';
  import RunNow from '../../../lib/runs/RunNow.svelte';
  import { cancelRun, controlRun, isTerminal, isTime, runState, type Run } from '../../../lib/timeline/run-data';
  import Button from '../../../lib/ui/Button.svelte';
  import Icon from '../../../lib/ui/Icon.svelte';
  import Status from '../../../lib/ui/Status.svelte';

  // runs: as the status lists them, the newest first.
  export let runs: Run[] = [];
  export let next: NextRun;
  export let start: StartState | undefined = undefined;
  // runNow: false where the page offers Run now already, beside prompts that nothing will run.
  export let runNow = true;
  // takes: what Run now would start, as far as the page knows.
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

  const stateColor = (status: string) => ({ done: 'bg-ok', failed: 'bg-bad', running: 'bg-info', waiting_for_budget: 'bg-warn', retrying: 'bg-warn' })[status]
    ?? (isTerminal(status) ? 'bg-faint/60' : 'bg-line-strong');

  async function act(key: 'pause' | 'stop', text: string, action: () => Promise<unknown>) {
    const notice = `${key}-run:${run?.id ?? ''}`;
    busy = key;
    try { await action(); resolve(notice); stopping = false; await onchanged(); }
    catch (caught) { notify({ tone: 'error', text, detail: actionErrorDetail(caught), key: notice }); }
    finally { busy = ''; }
  }
</script>

<div class="flex flex-col gap-3 max-tab:[&_.btn]:min-h-11 tab:flex-row tab:flex-wrap tab:items-center" data-chain-status>
  {#if run}
    <div class="flex min-w-0 flex-1 flex-wrap items-center gap-x-3 gap-y-1">
      <Status state={runState(run)} detail={run.paused ? 'Paused' : ''} />
      <a href={`#run/${encodeURIComponent(run.id)}`} class="font-mono text-[13px] text-fg underline decoration-line-strong underline-offset-4 hover:decoration-accent">{run.id}</a>
      <span class="text-[12px] text-muted">Since <span class="font-mono text-fg">{near(run.started, { timeZone: next.timezone })}</span> · <span class="font-mono text-fg">{finished}</span> of {plural(run.steps.length, 'step')} finished{#if unfinished.length > 1}{' · '}{plural(unfinished.length - 1, 'more run waits', 'more runs wait')} behind it{/if}</span>
      <span class="flex h-1.5 w-full max-w-[420px] gap-[3px]" aria-hidden="true">{#each run.steps as step (step.name)}<span class={`flex-1 rounded-full ${stateColor(step.status)}`}></span>{/each}</span>
    </div>
    <div class="flex flex-wrap items-center gap-2">
      <Button label={run.paused ? 'Resume' : 'Pause'} disabled={!!busy} onclick={() => act('pause', 'The run could not be paused or resumed. Try again or check the Logs page.', () => controlRun(run!.id, run!.paused ? 'resume' : 'pause'))}><Icon name={run.paused ? 'play' : 'pause'} /></Button>
      <Button label="Stop" disabled={!!busy || stopping} onclick={() => stopping = true}><Icon name="stop" /></Button>
    </div>
    {#if stopping}
      <div class="float flex w-full flex-wrap items-center gap-3 p-3" role="alertdialog" aria-label="Stop the run" aria-describedby="stop-run-help">
        <p id="stop-run-help" class="min-w-0 flex-1 text-muted">Stop every step of {run.id} that has not finished? Finished work is kept, and the chain goes on with the next prompt.</p>
        <Button label="Keep running" variant="quiet" onclick={() => stopping = false} />
        <Button label="Stop the run" disabled={busy === 'stop'} onclick={() => act('stop', 'The run could not be stopped. Try again or check the Logs page.', () => cancelRun(run!))} />
      </div>
    {/if}
  {:else}
    <p class="min-w-0 flex-1 text-[13px] text-muted" role="status">{hoursText(next)} <a class="text-info hover:underline" href="#settings">Open settings</a>{#if last}<span class="block text-[12px]">Last run <a class="font-mono text-fg underline decoration-line-strong underline-offset-4 hover:decoration-accent" href={`#run/${encodeURIComponent(last.id)}`}>{last.id}</a> finished {near(last.finished, { timeZone: next.timezone })}.</span>{/if}</p>
    <!-- Run now is for a start outside the working hours: inside them the chain starts by itself. With nothing to
         start there is nothing to say about it: the empty chain says it. The run then shows here. -->
    {#if runNow && !next.hours?.open && start?.code !== 'nothing_scheduled'}
      <div class="flex flex-col gap-1 tab:items-end">
        <div class="flex flex-wrap items-center gap-x-3 gap-y-1 tab:justify-end"><RunNow state={start} variant="outline" onstarted={async () => { await onchanged(); }} /></div>
        {#if start?.ok !== false && takes}<p class="text-[12px] text-muted tab:text-right">Starts {takes} now.</p>{/if}
      </div>
    {/if}
  {/if}
</div>
