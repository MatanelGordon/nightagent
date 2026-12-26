<script lang="ts">
  import { bytes, relative } from '../../../lib/format';
  import { apiURL } from '../../../lib/api';
  import { storedSource, sourceLabel } from '../../../lib/queue';
  import type { Source } from '../../../lib/sources';
  import Button from '../../../lib/ui/Button.svelte';
  import Icon from '../../../lib/ui/Icon.svelte';
  import Sheet from '../../../lib/ui/Sheet.svelte';
  import HistoryState from './HistoryState.svelte';
  import type { HistoryDetail, HistoryProblem, HistoryRef } from './api';
  import { historyPath } from './api';
  import { origin } from './format';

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
</script>

<Sheet open={ref !== null} title={ref?.step || 'Prompt history'} {onclose}>
  {#if loading}
    <p class="py-12 text-center text-muted" role="status">Loading kept prompt…</p>
  {:else if problem}
    <div class="rounded-ctl border border-bad/40 bg-bad/10 p-3 text-bad" role="alert">
      <p class="font-medium">This kept copy is unavailable</p>
      <p class="mt-1 text-xs">{problem.message}</p>
    </div>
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
          <dt>Run</dt><dd><a class="font-mono text-link hover:underline" href={`#run/${encodeURIComponent(detail.run)}`}>{detail.run}</a></dd>
          <dt>Ran from</dt><dd>{origin(detail)}{#if sources.length}{' · '}{sourceLabel(storedSource(detail.source), sources)}{:else if detail.source}{' · '}<span class="font-mono">{detail.source}</span>{/if}</dd>
          <dt>Attempts</dt><dd>{detail.attempts}</dd>
          <dt>Original</dt><dd>{bytes(detail.bytes)} · <span class="font-mono">{detail.digest.slice(0, 12)}</span></dd>
        </dl>
        {#if detail.issue}
          <p class="mt-4 rounded-ctl border border-bad/30 bg-bad/10 p-3 text-bad" role="alert">{detail.issue}</p>
        {/if}
        <div class="mt-4 flex flex-wrap gap-2" aria-label="Run outputs">
          {#if detail.links.answer}<a class="btn" href={detail.links.answer}>Answer</a>{/if}
          {#if detail.links.report}<a class="btn" href={detail.links.report}>Report</a>{/if}
          {#if detail.links.page}<a class="btn" href={detail.links.page}>Page</a>{/if}
        </div>
        <h3 class="mt-5 text-xs font-semibold uppercase tracking-wider text-faint">Original prompt</h3>
        {#if detail.content !== null}
          <pre class="mt-2 min-h-52 overflow-auto whitespace-pre-wrap break-words rounded-panel border border-line bg-ink-950 p-3 font-mono text-xs leading-5">{detail.content}</pre>
        {:else}
          <p class="mt-2 rounded-panel border border-line bg-ink-950 p-3 text-muted">{detail.too_large ? 'The original is too large to show here. Download it instead.' : 'The original is not UTF-8 text. Download it to inspect its exact bytes.'}</p>
        {/if}
      </div>
      <slot />
      <div class="mt-3 flex flex-wrap gap-2 border-t border-line pt-3">
        <Button label="Run again" variant="primary" disabled={cannotSchedule || busy} onclick={() => onschedule(ref)}><Icon name="play" /></Button>
        <Button label="Put back as a draft" disabled={unavailable || busy} onclick={() => onputback(ref)}><Icon name="copy" /></Button>
        <Button label="Edit, then run" variant="quiet" disabled={cannotSchedule || !detail.utf8 || detail.too_large || busy} onclick={() => onschedule(ref, detail.content ?? undefined)}><Icon name="edit" /></Button>
        <a class="btn-quiet" download href={apiURL(historyPath(ref, 'raw'))}><Icon name="download" />Download original</a>
      </div>
    </div>
  {/if}
</Sheet>
