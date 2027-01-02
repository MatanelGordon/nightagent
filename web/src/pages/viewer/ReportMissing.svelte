<script lang="ts">
  import { actionErrorDetail, notify, resolve } from '../../lib/notices';
  import { controlStep, isTerminal, isTime, type Fetcher, type RunStep } from '../../lib/timeline/run-data';
  import Button from '../../lib/ui/Button.svelte';
  import Empty from '../../lib/ui/Empty.svelte';
  import { reportState } from './report-state';

  export let run: string;
  export let step: RunStep;
  export let fetcher: Fetcher | undefined = undefined;
  export let onchanged: () => Promise<void>;
  // old: the report is shown, but was made before answers were included. One line says so and offers a new one.
  export let old = false;

  let busy = false;
  $: failed = step.report === 'queued' && isTime(step.report_next);
  $: pending = !failed && ['queued', 'generating'].includes(step.report ?? '');
  $: finished = isTerminal(step.status);
  $: reason = failed ? 'Report generation failed' : pending ? 'The report is being written' : !finished ? 'The step has not finished' : reportState(step);

  async function generate() {
    busy = true;
    const key = `report-step:${run}:${step.name}`;
    try {
      await controlStep(run, step.name, 'report', fetcher);
      resolve(key);
      await onchanged();
    } catch (caught) {
      notify({ tone: 'error', text: 'The report could not be generated. Try again or check the Activity page.', detail: actionErrorDetail(caught), key });
    } finally { busy = false; }
  }
</script>

{#if old}
  <p class="mt-3 flex flex-wrap items-center gap-3 text-sm text-muted" role="status" data-report-old>This report was made before answers were included.<Button label="Generate report" disabled={busy || !step.attempts || !finished} onclick={generate} /></p>
{:else if step.report === 'ready'}
  <Button label="Regenerate report" disabled={busy || !step.attempts || !finished} onclick={generate} />
{:else}
<Empty title={reason} description={failed ? 'Try generating the report again.' : ''}>
  {#if finished && step.attempts && !pending}
    <div class="mt-3"><Button label="Generate report" disabled={busy} onclick={generate} /></div>
  {/if}
</Empty>
{/if}
