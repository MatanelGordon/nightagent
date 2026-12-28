<script lang="ts">
  // The steps of the shown runs that a person should look at, each with what can be done about it.
  import { duration } from '../../../lib/format';
  import { actionErrorDetail, notify, resolve } from '../../../lib/notices';
  import { reportHash } from '../../../lib/router';
  import { words } from '../../../lib/words';
  import { controlStep, isTime, stepState, type Run } from '../../../lib/timeline/run-data';
  import Button from '../../../lib/ui/Button.svelte';
  import HintedAction from '../../../lib/ui/HintedAction.svelte';
  import Icon from '../../../lib/ui/Icon.svelte';
  import Status from '../../../lib/ui/Status.svelte';
  import { inPlaceTiming } from '../../run/presentation';

  export let runs: Run[] = [];
  export let onchanged: () => void | Promise<unknown> = () => undefined;

  let busy = '';

  $: attention = runs.flatMap((run) => run.steps
    .filter((step) => ['failed', 'waiting_for_budget', 'retrying', 'canceled', 'not_started'].includes(step.status))
    .map((step) => ({ run, step, key: `${run.id}/${step.name}`, path: `${encodeURIComponent(run.id)}/${encodeURIComponent(step.name)}` })));

  async function retry(run: Run, step: string, key: string) {
    const notice = `retry-step:${run.id}:${step}`;
    busy = key;
    try { await controlStep(run.id, step, 'retry'); resolve(notice); await onchanged(); }
    catch (caught) { notify({ tone: 'error', text: 'The step could not be retried. Try again or check the Activity page.', detail: actionErrorDetail(caught), key: notice }); }
    finally { busy = ''; }
  }
</script>

{#if attention.length}
  <section class="mt-6" aria-labelledby="attention-heading">
    <h3 id="attention-heading" class="flex items-center gap-2 text-xs font-semibold uppercase tracking-wider text-faint">Needs attention <span class="font-mono text-muted">{attention.length}</span></h3>
    <ul class="mt-2 divide-y divide-line/60 border-y border-line/60">
      {#each attention as { run, step, key, path } (key)}
        <li class="py-3">
          <div class="flex items-center justify-between gap-3"><a href={`#step/${path}`} class="min-w-0 truncate font-mono text-fg hover:text-link">{step.name}</a><Status live="off" state={stepState(step.status)} detail={['waiting_for_budget', 'retrying'].includes(step.status) && isTime(step.next) ? `retries in ${duration(new Date(step.next).valueOf() - Date.now())}` : ''} /></div>
          <p class="mt-1 text-xs text-muted">{step.events.at(-1)?.note ?? 'Open the step to see what happened.'}</p>
          <div class="mt-1 -ml-2.5 flex flex-wrap items-start max-tab:[&_.btn-quiet]:min-h-11"><a class="btn-quiet" href={`#step/${path}`}>{words.outputLog}</a>{#if step.report === 'ready'}<a class="btn-quiet" href={reportHash(run.id, step.name)}>Report</a>{/if}{#if ['failed', 'not_started', 'canceled'].includes(step.status)}<HintedAction hint={inPlaceTiming}><Button label="Retry" variant="quiet" disabled={busy === key} onclick={() => retry(run, step.name, key)}><Icon name="retry" /></Button></HintedAction>{/if}</div>
        </li>
      {/each}
    </ul>
  </section>
{/if}
