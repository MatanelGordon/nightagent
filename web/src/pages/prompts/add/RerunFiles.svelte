<script lang="ts">
  import { apiURL } from '../../../lib/api';
  import { resolveLoadsOnDestroy } from '../../../lib/notices';
  import { sourceLabel } from '../../../lib/queue';
  import type { Source } from '../../../lib/sources';
  import { bytes } from '../history/format';
  import { historyPath, historyProblem, readHistory, type HistoryDetail } from '../history/api';
  import type { StepSource } from './form';

  export let run = '';
  export let steps: string[] = [];
  export let editable = false;
  export let editContent = '';
  export let sources: Source[] = [];
  export let stepSources: Record<string, StepSource> | null = null;
  export let onedit: (content: string) => void = () => undefined;
  const pageActive = resolveLoadsOnDestroy();

  let loadedFor = '';
  let details: Record<string, HistoryDetail> = {};
  let problems: Record<string, string> = {};
  let open = new Set<string>();

  $: signature = JSON.stringify([run, steps]);
  $: if (signature !== loadedFor) void load(signature);

  async function load(signature: string) {
    loadedFor = signature;
    details = {};
    problems = {};
    open = new Set();
    await Promise.all(steps.map(async (step) => {
      try {
        const detail = await readHistory({ run, step });
        if (pageActive() && loadedFor === signature) details = { ...details, [step]: detail };
      } catch (caught) {
        const problem = await historyProblem(caught);
        if (pageActive() && loadedFor === signature) problems = { ...problems, [step]: problem.message };
      }
    }));
  }

  function toggle(step: string) {
    const next = new Set(open);
    next.has(step) ? next.delete(step) : next.add(step);
    open = next;
  }

  function fileCount(detail: HistoryDetail) {
    const count = detail.files?.count ?? 0;
    return count ? `${count} ${count === 1 ? 'file' : 'files'}` : 'No files';
  }
</script>

<section class="panel mt-5" aria-labelledby="add-file">
  <header class="flex items-center gap-2 border-b border-line px-4 py-3">
    <span class="grid size-5 place-items-center rounded-full bg-ink-700 font-mono text-[11px]">1</span>
    <h3 id="add-file" class="text-[13px] font-semibold">The file</h3>
  </header>
  <ul class="divide-y divide-line/60">
    {#each steps as step}
      {@const detail = details[step]}
      <li class="p-4" aria-label={step}>
        <div class="flex flex-wrap items-start gap-3">
          <div class="min-w-0 flex-1">
            <p class="truncate font-mono text-[13px]">{step}</p>
            {#if stepSources}
              <p class="mt-0.5 text-[12px] text-muted">From {sourceLabel(stepSources[step]?.id ?? '', sources, stepSources[step]?.detached)}</p>
            {/if}
            {#if detail}
              <p class="mt-0.5 text-[12px] text-muted">{detail.title || 'No title'}</p>
              <p class="mt-1 text-[11px] text-faint">{bytes(detail.bytes ?? 0)} · {fileCount(detail)}</p>
            {:else if problems[step]}
              <p class="mt-1 text-[12px] text-bad" role="alert">{problems[step]}</p>
            {:else}
              <p class="mt-1 text-[12px] text-muted" role="status">Reading kept copy…</p>
            {/if}
          </div>
          {#if detail}
            <button type="button" class="btn-quiet" aria-expanded={open.has(step)} on:click={() => toggle(step)}>{open.has(step) ? 'Hide text' : 'View text'}</button>
          {/if}
        </div>
        {#if detail && open.has(step)}
          {#if detail.content !== null}
            <pre class="mt-3 max-h-72 overflow-auto whitespace-pre-wrap break-words rounded-panel border border-line bg-ink-950 p-3 font-mono text-[12px] leading-5">{detail.content}</pre>
          {:else}
            <p class="mt-3 rounded-panel border border-line bg-ink-950 p-3 text-[12px] text-muted">{detail.too_large ? 'The text is too large to show here.' : 'The text is not UTF-8.'}</p>
          {/if}
          <a class="btn-quiet mt-2" download href={apiURL(historyPath({ run, step }, 'raw'))}>Download original</a>
        {/if}
      </li>
    {/each}
  </ul>
  {#if editable}
    <label class="block border-t border-line p-4">
      <span class="label">Prompt text</span>
      <textarea
        class="input mt-1 min-h-[300px] resize-y bg-ink-950 py-3 font-mono text-[12px] leading-[1.65]"
        value={editContent}
        on:input={(event) => onedit(event.currentTarget.value)}
      ></textarea>
    </label>
  {/if}
</section>
