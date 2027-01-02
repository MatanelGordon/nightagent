<script lang="ts">
  import { bytes, relative } from '../../../lib/format';
  import { apiURL } from '../../../lib/api';
  import { storedSource, sourceLabel } from '../../../lib/queue';
  import { triggerOf } from '../../../lib/runs/trigger';
  import { projectHash } from '../../../lib/router';
  import type { Source } from '../../../lib/sources';
  import Button from '../../../lib/ui/Button.svelte';
  import Notice from '../../../lib/ui/Notice.svelte';
  import Icon from '../../../lib/ui/Icon.svelte';
  import Sheet from '../../../lib/ui/Sheet.svelte';
  import HistoryState from './HistoryState.svelte';
  import type { HistoryDetail, HistoryProblem, HistoryRef } from './api';
  import { historyPath } from './api';
  import { triggerDetail } from './format';

  export let ref: HistoryRef | null = null;
  export let detail: HistoryDetail | null = null;
  export let sources: Source[] = [];
  export let problem: HistoryProblem | null = null;
  export let loading = false;
  export let busy = false;
  export let onclose: () => void = () => {};
  export let onschedule: (ref: HistoryRef, content?: string) => void = () => {};
  export let onputback: (ref: HistoryRef) => void = () => {};

  $: unavailable = !detail || detail.prompt !== 'kept';
  $: cannotSchedule = unavailable || Boolean(detail?.issue);
  // What the step left behind, and how the three differ.
  $: outputs = [
    { label: 'Answer', href: detail?.links.answer, hint: 'what the agent returned' },
    { label: 'Report', href: detail?.links.report, hint: 'the summary made from the answer' },
    { label: 'Page', href: detail?.links.page, hint: 'the web page in the answer' }
  ].filter((output) => output.href);
</script>

<Sheet open={ref !== null} title={ref?.step ?? ''} {onclose}>
  {#if loading}
    <p class="py-12 text-center text-muted" role="status">Loading prompt…</p>
  {:else if problem}
    <Notice>
      <p class="font-medium">This prompt is unavailable</p>
      <p class="mt-1 text-xs">{problem.message}</p>
    </Notice>
    <div class="mt-4 flex flex-wrap gap-2">
      <Button label="Run again" disabled />
      <Button label="Put back as a draft" disabled />
    </div>
  {:else if detail && ref}
    <div class="flex h-[calc(100dvh-76px)] min-h-0 flex-col">
      <div class="min-h-0 flex-1 overflow-y-auto pr-1">
        <div class="flex flex-wrap items-center gap-x-3 gap-y-1">
          <HistoryState state={detail.status} />
          <span class="text-xs text-faint">{(relative(detail.finished || detail.run_finished) || 'Not finished')}</span>
        </div>
        <dl class="kv mt-4">
          <dt>Run</dt><dd><a class="font-mono link" href={`#run/${encodeURIComponent(detail.run)}`}>{detail.run}</a></dd>
          <dt>Trigger</dt><dd>{triggerOf(detail)}{#if triggerDetail(detail)}{' · '}{triggerDetail(detail)}{/if}</dd>
          {#if sources.length || detail.source}<dt>From</dt><dd>{sourceLabel(storedSource(detail.source), sources)}</dd>{/if}
          {#if detail.project}<dt>Project</dt><dd>{#if detail.project.name}<a class="link max-tab:-my-2.5 max-tab:inline-flex max-tab:min-h-11 max-tab:items-center" href={projectHash(detail.project.id)}>{detail.project.name}</a>{:else}<span class="font-mono">{detail.project.id}</span>{/if}{#if detail.project.problem}<span class="block text-xs text-muted">Could not be used: {detail.project.problem}</span>{/if}</dd>{/if}
          <dt>Attempts</dt><dd>{detail.attempts}</dd>
          <dt>Original</dt><dd>{bytes(detail.bytes)} · <span class="font-mono">{detail.digest.slice(0, 12)}</span></dd>
        </dl>
        {#if detail.issue}
          <Notice class="mt-4">{detail.issue}</Notice>
        {/if}
        {#if outputs.length}
          <ul class="mt-4 space-y-1 text-muted" aria-label="Run outputs">
            {#each outputs as output (output.label)}<li><a class="link" href={output.href}>{output.label}</a>: {output.hint}</li>{/each}
          </ul>
        {/if}
        <div class="mt-5 flex items-center justify-between gap-2">
          <h3 class="eyebrow">Original prompt</h3>
          <a class="btn-quiet" download href={apiURL(historyPath(ref, 'raw'))}><Icon name="download" />Download original</a>
        </div>
        {#if detail.content !== null}
          <pre class="mt-2 min-h-52 overflow-auto whitespace-pre-wrap break-words rounded-panel border border-line bg-ink-950 p-3 font-mono text-xs leading-5">{detail.content}</pre>
        {:else}
          <p class="mt-2 rounded-panel border border-line bg-ink-950 p-3 text-muted">{detail.too_large ? 'The original is too large to show here. Download it instead.' : 'The original is not UTF-8 text. Download it to inspect its exact bytes.'}</p>
        {/if}
      </div>
      <slot />
      <!-- Three actions: they stand in one row in the drawer and wrap only on a phone. -->
      <div class="mt-3 flex flex-wrap gap-2 border-t border-line pt-3 tab:flex-nowrap [&>*]:whitespace-nowrap" role="group" aria-label="Prompt actions">
        <Button label="Run again" variant="primary" disabled={cannotSchedule || busy} onclick={() => onschedule(ref)}><Icon name="play" /></Button>
        <Button label="Put back as a draft" disabled={unavailable || busy} onclick={() => onputback(ref)}><Icon name="copy" /></Button>
        <Button label="Edit, then run" variant="quiet" disabled={cannotSchedule || !detail.utf8 || detail.too_large || busy} onclick={() => onschedule(ref, detail.content ?? undefined)}><Icon name="edit" /></Button>
      </div>
    </div>
  {/if}
</Sheet>
