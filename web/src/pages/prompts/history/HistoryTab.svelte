<script lang="ts">
  // The History tab of Prompts. Owner: p2-history-ui (.plan/svelte-ui/plan.md, history U1–U4, U9).
  // The Prompts page renders it for #prompts/history and #prompts/history/<run>/<step>.
  // params: the route's params: run alone lists only that run's prompts (Choose… on the Run page);
  // run and step open one entry's details.
  // onschedule: opens Add a prompt at step 2 with these kept copies as the file
  // (scheduling S13; several steps go to history_steps).
  import { onMount } from 'svelte';
  import { notify, resolve, resolveLoadsOnDestroy } from '../../../lib/notices';
  import { storedSource, sourceLabel } from '../../../lib/queue';
  import type { Source } from '../../../lib/sources';
  import Button from '../../../lib/ui/Button.svelte';
  import Empty from '../../../lib/ui/Empty.svelte';
  import Icon from '../../../lib/ui/Icon.svelte';
  import HistoryDetails from './HistoryDetails.svelte';
  import HistoryState from './HistoryState.svelte';
  import {
    enqueueHistory, historyKey, historyNeedsName, historyProblem, historyRetryRefs, listHistory, readHistory,
    type HistoryDetail, type HistoryEntry, type HistoryProblem, type HistoryRef
  } from './api';
  import { origin, relative, removesIn } from './format';

  export let params: Record<string, string> = {};
  export let onschedule: (pick: { run: string; steps: string[]; content?: string }) => void = () => {};

  // sources is empty when only the Inbox is configured, and also when the sources could not be read.
  export let sources: Source[] = [];
  const pageActive = resolveLoadsOnDestroy('history');

  let items: HistoryEntry[] = [];
  let cursor = '';
  let keepDays = 7;
  let retentionIssue = '';
  let loading = true;
  let loadingMore = false;
  let listError = '';
  let queryDraft = '';
  let query = '';
  let status: '' | 'failed' | 'done' = '';
  let selected = new Set<string>();
  let detailRef: HistoryRef | null = null;
  let detail: HistoryDetail | null = null;
  let detailProblem: HistoryProblem | null = null;
  let detailLoading = false;
  let detailRequest = 0;
  let loadedRoute = '';
  let mounted = false;
  let busy = false;
  let actionProblem: HistoryProblem | null = null;
  let retryRefs: HistoryRef[] = [];
  let rename = '';
  let retryUsesInbox = false;
  let sourceFilter: string | null = null;
  // runFilter: #prompts/history/<run> lists only that run (Choose… under Run again). A details
  // route (run and step) keeps the filter it was opened from.
  let runFilter = '';

  $: sourceOf = (entry: Pick<HistoryEntry, 'source'>) => storedSource(entry.source);
  $: itemSources = sources.length ? [...new Set(items.map(sourceOf))] : [];
  $: if (sourceFilter !== null && !itemSources.includes(sourceFilter)) sourceFilter = null;
  $: shown = sourceFilter === null ? items : items.filter((entry) => sourceOf(entry) === sourceFilter);
  $: selectedEntries = items.filter((entry) => selected.has(historyKey(entry)));
  $: selectedRuns = new Set(selectedEntries.map((entry) => entry.run));
  $: routeKey = params.run && params.step ? historyKey({ run: params.run, step: params.step }) : '';
  $: if (mounted && routeKey !== loadedRoute) syncRoute();
  $: routeRun = params.run && params.step ? null : params.run || '';
  $: if (mounted && routeRun !== null && routeRun !== runFilter) { runFilter = routeRun; void load(true); }

  function merge(next: HistoryEntry[], reset: boolean) {
    if (reset) items = next;
    else {
      const byKey = new Map(items.map((item) => [historyKey(item), item]));
      next.forEach((item) => byKey.set(historyKey(item), item));
      items = [...byKey.values()];
    }
  }

  async function load(reset = true) {
    if (reset) loading = true;
    else loadingMore = true;
    try {
      const result = await listHistory({ q: query, status, run: runFilter, cursor: reset ? '' : cursor });
      if (!pageActive()) return;
      // A reply without items (an older service, a proxy page) lists nothing rather than breaking the tab.
      merge(Array.isArray(result.items) ? result.items : [], reset);
      cursor = result.next_cursor || '';
      keepDays = result.keep_days;
      retentionIssue = result.retention_issue || '';
      listError = '';
      resolve('load:history');
      selected = new Set([...selected].filter((key) => items.some((item) => historyKey(item) === key && item.prompt === 'kept')));
    } catch (reason) {
      const message = (await historyProblem(reason)).message;
      if (!pageActive()) return;
      if (items.length) notify({ tone: 'error', text: 'Prompt history could not be updated. Try again or check the Logs page.', key: 'load:history' });
      else listError = message;
    } finally {
      if (pageActive()) {
        loading = false;
        loadingMore = false;
      }
    }
  }

  function applySearch() {
    query = queryDraft.trim();
    void load(true);
  }

  function setStatus(next: typeof status) {
    status = next;
    void load(true);
  }

  // A prompt that the filter hides must not stay selected.
  function filterSource(next: string | null) {
    sourceFilter = next;
    if (next !== null) selected = new Set(items.filter((entry) => sourceOf(entry) === next && selected.has(historyKey(entry))).map(historyKey));
  }

  function toggle(entry: HistoryEntry) {
    const key = historyKey(entry);
    const next = new Set(selected);
    if (next.has(key)) next.delete(key); else next.add(key);
    selected = next;
    actionProblem = null;
  }

  async function openDetails(ref: HistoryRef, updateRoute = true) {
    const request = ++detailRequest;
    const key = historyKey(ref);
    detailRef = ref;
    detail = null;
    detailProblem = null;
    detailLoading = true;
    if (updateRoute) {
      loadedRoute = historyKey(ref);
      location.hash = `#prompts/history/${encodeURIComponent(ref.run)}/${encodeURIComponent(ref.step)}`;
    }
    try {
      const loaded = await readHistory(ref);
      if (pageActive() && request === detailRequest && detailRef && historyKey(detailRef) === key) detail = loaded;
    } catch (reason) {
      const problem = await historyProblem(reason);
      if (pageActive() && request === detailRequest && detailRef && historyKey(detailRef) === key) detailProblem = problem;
    } finally {
      if (pageActive() && request === detailRequest && detailRef && historyKey(detailRef) === key) detailLoading = false;
    }
  }

  function closeDetails() {
    detailRequest += 1;
    detailRef = null;
    detail = null;
    detailProblem = null;
    loadedRoute = routeKey;
    location.hash = runFilter ? `#prompts/history/${encodeURIComponent(runFilter)}` : '#prompts/history';
  }

  function syncRoute() {
    loadedRoute = routeKey;
    if (params.run && params.step) void openDetails({ run: params.run, step: params.step }, false);
    else if (detailRef) { detailRequest += 1; detailRef = null; detail = null; detailProblem = null; detailLoading = false; }
  }

  function schedule(refs: HistoryRef[], content?: string) {
    if (!refs.length) return;
    const runs = new Set(refs.map((ref) => ref.run));
    if (runs.size !== 1) {
      actionProblem = { message: 'Run again can combine steps from one run. Keep one run selected.', code: 'different_runs', status: 0, fields: {} };
      return;
    }
    onschedule({ run: refs[0].run, steps: refs.map((ref) => ref.step), ...(content !== undefined ? { content } : {}) });
  }

  async function putBack(refs: HistoryRef[], onConflict: 'fail' | 'rename' = 'fail', inInbox = false) {
    if (!refs.length) return;
    busy = true;
    const retryName = historyNeedsName(actionProblem?.code ?? '') ? rename : '';
    actionProblem = null;
    retryRefs = refs;
    retryUsesInbox = inInbox;
    try {
      const request = historyRetryRefs(refs, retryName, inInbox ? '' : undefined);
      const result = await enqueueHistory(request, onConflict);
      if (result.items.length) {
        const completed = new Set(result.items.map(historyKey));
        selected = new Set([...selected].filter((key) => !completed.has(key)));
        const places = new Map<string, string[]>();
        for (const item of result.items) {
          const place = storedSource(item.source);
          places.set(place, [...places.get(place) ?? [], item.name || item.step]);
        }
        for (const [source, names] of places) {
          const label = sourceLabel(source, sources);
          notify({
            tone: 'success',
            text: `${names.join(', ')} ${names.length === 1 ? 'is' : 'are'} waiting${sources.length || source ? ` in ${label}` : ''}.`,
            key: `history-put-back:${source}`,
            link: {
              href: sources.length || source ? `#prompts/waiting${source ? `/${encodeURIComponent(source)}` : ''}` : '#prompts',
              label: places.size > 1 ? `Open ${label}` : 'Open waiting prompts'
            }
          });
        }
      }
      if (result.failed) {
        retryRefs = refs.slice(result.failed.index);
        if (!retryRefs.length) retryRefs = refs;
        actionProblem = { message: `${result.items.length} of ${refs.length} put back. ${result.failed.error}`, code: result.failed.code, status: 200, fields: result.failed.fields || {} };
      }
    } catch (reason) {
      actionProblem = await historyProblem(reason);
    } finally { busy = false; }
  }

  // A prompt goes back to its own source. Only when that one cannot take it, the person may choose the Inbox.
  $: inboxHelps = !retryUsesInbox && (actionProblem?.code === 'source_gone' || actionProblem?.code === 'source_unavailable'
    && retryRefs.some((ref) => sourceOf(items.find((item) => historyKey(item) === historyKey(ref)) ?? detail ?? { source: '' }) !== ''));

  function retryInInbox() {
    void putBack(retryRefs, 'fail', true);
  }

  onMount(() => {
    runFilter = routeRun ?? '';
    mounted = true;
    void load(true);
    syncRoute();
  });
</script>

<section class="min-w-0" aria-busy={loading} aria-label="Prompt history">
  <form class="flex flex-wrap items-center gap-2" role="search" on:submit|preventDefault={applySearch}>
    <label class="relative min-w-[min(100%,260px)] flex-1 tab:max-w-[420px]">
      <span class="sr-only">Search prompt history</span>
      <span class="pointer-events-none absolute inset-y-0 left-2.5 grid place-items-center text-faint"><Icon name="search" /></span>
      <input class="input pl-8" type="search" aria-label="Search prompt history" placeholder="Run, prompt, schedule or source…" bind:value={queryDraft} />
    </label>
    <Button label="Search" type="submit" variant="quiet" />
    <div class="flex gap-1.5" role="group" aria-label="Filter prompt history">
      <button type="button" class="chip" aria-pressed={status === ''} on:click={() => setStatus('')}>All</button>
      <button type="button" class="chip" aria-pressed={status === 'failed'} on:click={() => setStatus('failed')}><i class="dot bg-bad"></i>Failed</button>
      <button type="button" class="chip" aria-pressed={status === 'done'} on:click={() => setStatus('done')}><i class="dot bg-ok"></i>Done</button>
    </div>
    {#if runFilter}
      <span class="chip" aria-pressed="true">Run <span class="font-mono">{runFilter}</span><a class="-mr-1 grid place-items-center text-faint hover:text-fg" href="#prompts/history" aria-label="Show every run"><Icon name="x" /></a></span>
    {/if}
  </form>
  {#if itemSources.length > 1}
    <div class="mt-3 flex flex-wrap gap-1.5" role="group" aria-label="Filter by source">
      <button type="button" class="chip" aria-pressed={sourceFilter === null} on:click={() => filterSource(null)}>All sources</button>
      {#each itemSources as id (id)}<button type="button" class="chip max-w-full" aria-pressed={sourceFilter === id} on:click={() => filterSource(id)}><span class="truncate">{sourceLabel(id, sources)}</span></button>{/each}
    </div>
  {/if}

  {#if retentionIssue}<p class="mt-3 rounded-ctl border border-warn/30 bg-warn/10 p-3 text-warn" role="alert">Prompt retention is paused: {retentionIssue}</p>{/if}
  {#if actionProblem}
    <div class="mt-3 rounded-ctl border border-bad/30 bg-bad/10 p-3 text-bad" role="alert">
      <p>{actionProblem.message}</p>
      {#if historyNeedsName(actionProblem.code)}
        <div class="mt-3 flex flex-wrap items-end gap-2">
          <label class="field min-w-48 flex-1"><span class="label">Another name</span><input class="input mt-1 font-mono" bind:value={rename} placeholder="1b-prompt.md" /></label>
          <Button label="Try this name" disabled={!rename || busy} onclick={() => putBack(retryRefs, 'fail', retryUsesInbox)} />
          {#if actionProblem.code === 'name_taken' || actionProblem.code === 'position_taken'}<Button label="Add as a new chain" disabled={busy} onclick={() => putBack(retryRefs, 'rename', retryUsesInbox)} />{/if}
        </div>
      {:else if inboxHelps}
        <Button label={retryRefs.length > 1 ? 'Put them in the inbox instead' : 'Put it in the inbox instead'} disabled={busy} onclick={retryInInbox} />
      {/if}
    </div>
  {/if}

  {#if loading}
    <p class="py-12 text-center text-muted" role="status">Loading prompt history…</p>
  {:else if listError && !items.length}
    <div class="mt-3 rounded-ctl border border-bad/30 bg-bad/10 p-3" role="alert"><p class="text-bad">{listError}</p><Button label="Try again" variant="quiet" onclick={() => load(true)} /></div>
  {:else if !items.length && !listError}
    <Empty title={query || status ? 'No matching prompts' : 'No prompt history yet'} description={query || status ? 'Try another search or filter.' : keepDays === 0 ? 'Prompts appear here after a run takes them, for as long as you keep them.' : `Prompts appear here after a run takes them, for ${keepDays} days (Settings › Folders & history).`} />
  {:else}
    <div class="mt-4 max-w-full overflow-x-auto">
      <table class="tbl" aria-label="Prompt history">
        <thead><tr><th scope="col"><span class="sr-only">Select</span></th><th scope="col">Prompt</th><th scope="col">Run</th><th scope="col">State</th><th scope="col" class="hidden tab:table-cell">From</th><th scope="col" class="hidden tab:table-cell">Retention</th></tr></thead>
        <tbody>
          {#each shown as entry (historyKey(entry))}
            <tr aria-selected={selected.has(historyKey(entry))}>
              <td><label class="grid size-11 cursor-pointer place-items-center"><input class="size-4 accent-accent" type="checkbox" checked={selected.has(historyKey(entry))} disabled={entry.prompt !== 'kept'} aria-label={`Select ${entry.step} from ${entry.run}`} on:change={() => toggle(entry)} /></label></td>
              <td class="min-w-52 py-2"><button type="button" class="block max-w-[36ch] text-left" on:click={() => openDetails(entry)}><span class="block truncate font-mono text-fg hover:text-accent">{entry.step}</span><span class="block truncate text-[12px] text-muted">{entry.title}</span></button>{#if entry.prompt !== 'kept'}<span class="mt-1 block text-[11px] text-bad">The kept copy is missing and cannot be scheduled.</span>{/if}</td>
              <td class="whitespace-nowrap"><a class="font-mono text-fg hover:text-accent" href={`#run/${encodeURIComponent(entry.run)}`}>{entry.run}</a><span class="mt-1 block text-[11px] text-faint">{relative(entry.run_finished)}</span><span class="mt-1 block text-[11px] text-muted tab:hidden">{origin(entry)}{#if sources.length}{' · '}{sourceLabel(sourceOf(entry), sources)}{:else if entry.source}{' · '}{entry.source}{/if}</span></td>
              <td><HistoryState state={entry.status} /></td>
              <td class="hidden max-w-64 tab:table-cell"><span class="block truncate">{origin(entry)}</span>{#if sources.length}<span class="mt-1 block truncate text-[11px] text-faint">{sourceLabel(sourceOf(entry), sources)}</span>{:else if entry.source}<span class="mt-1 block font-mono text-[11px] text-faint">{entry.source}</span>{/if}</td>
              <td class="hidden whitespace-nowrap text-[12px] text-faint tab:table-cell">{removesIn(entry.removes_at)}</td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
    <div class="mt-3 flex items-center justify-between gap-3"><p class="text-[12px] text-faint">Showing {shown.length}{shown.length < items.length ? ` of the ${items.length} loaded` : ''} {items.length === 1 ? 'prompt' : 'prompts'}</p>{#if cursor}<Button label={loadingMore ? 'Loading…' : 'Show 50 more'} variant="quiet" disabled={loadingMore} onclick={() => load(false)}><Icon name="chevron" /></Button>{/if}</div>
  {/if}
</section>

{#if selected.size}
  <div class="float fixed inset-x-4 bottom-20 z-30 flex max-w-[calc(100vw-2rem)] flex-wrap items-center gap-2 p-2.5 tab:bottom-4 tab:left-auto tab:right-6" role="region" aria-label="Selected prompt actions">
    <span class="px-1 text-[12px] text-muted">{selected.size} selected</span>
    <Button label="Run again" variant="primary" disabled={busy || selectedRuns.size !== 1} onclick={() => schedule(selectedEntries)}><Icon name="play" /></Button>
    <Button label="Put back as a waiting file" disabled={busy} onclick={() => putBack(selectedEntries)}><Icon name="copy" /></Button>
    <button class="btn-icon" type="button" aria-label="Clear selection" on:click={() => selected = new Set()}><Icon name="x" /></button>
    {#if selectedRuns.size > 1}<p class="basis-full px-1 text-[11px] text-warn">Choose prompts from one run to run them again.</p>{/if}
  </div>
{/if}

<HistoryDetails
  ref={detailRef} {detail} {sources} problem={detailProblem} loading={detailLoading} {busy}
  onclose={closeDetails} onschedule={(ref, content) => schedule([ref], content)} onputback={(ref) => putBack([ref])}
/>
