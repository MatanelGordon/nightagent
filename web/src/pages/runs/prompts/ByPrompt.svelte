<script lang="ts">
  // The "By prompt" view of Runs: one row for each prompt that ran.
  // params: the route's params of #runs/prompts. q, status and source are the search and the filters, in lists only
  // that run's prompts (Choose… on the Run page); run and step open one prompt's details over the list.
  // onschedule: opens Add a prompt at step 2 with these kept copies as the file
  // (scheduling S13; several steps go to history_steps).
  import { onDestroy, onMount } from 'svelte';
  import { plural, relative } from '../../../lib/format';
  import { notify, resolve, resolveLoadsOnDestroy } from '../../../lib/notices';
  import { storedSource, sourceLabel } from '../../../lib/queue';
  import { navigateHash, parseHash, runsHash } from '../../../lib/router';
  import { scheduleOf, triggerOf } from '../../../lib/runs/trigger';
  import type { Source } from '../../../lib/sources';
  import FilterChoice from '../../../lib/ui/FilterChoice.svelte';
  import Button from '../../../lib/ui/Button.svelte';
  import Empty from '../../../lib/ui/Empty.svelte';
  import Icon from '../../../lib/ui/Icon.svelte';
  import IconButton from '../../../lib/ui/IconButton.svelte';
  import SearchField from '../../../lib/ui/SearchField.svelte';
  import { draftNotices } from '../../prompts/drafts';
  import HistoryDetails from './HistoryDetails.svelte';
  import ProjectChip from '../ProjectChip.svelte';
  import HistoryState from './HistoryState.svelte';
  import {
    enqueueHistory, historyKey, historyNeedsName, historyProblem, historyRetryRefs, listHistory, readHistory,
    type HistoryDetail, type HistoryEntry, type HistoryProblem, type HistoryRef
  } from './api';
  import { removesIn, triggerDetail } from './format';

  export let params: Record<string, string> = {};
  export let onschedule: (pick: { run: string; steps: string[]; content?: string }) => void = () => {};

  // sources is empty when only the Inbox is configured, and also when they could not be read.
  export let sources: Source[] = [];
  const pageActive = resolveLoadsOnDestroy('history');
  // The search is answered by the service: a short wait after a key keeps the whole answer under 300 ms.
  const typingDelay = 150;

  let items: HistoryEntry[] = [];
  let cursor = '';
  let keepDays = 7;
  let retentionIssue = '';
  let loading = true;
  let loadingMore = false;
  let listError = '';
  let listRequest = 0;
  let queryDraft = '';
  let query = '';
  let typing: ReturnType<typeof setTimeout> | undefined;
  let status: '' | 'failed' | 'done' = '';
  // sourceFilter: null shows every source, '' the Inbox. seenSources keeps the choices when a search finds nothing.
  let sourceFilter: string | null = null;
  let seenSources: string[] = [];
  let runFilter = '';
  let selected = new Set<string>();
  let detailRef: HistoryRef | null = null;
  let detail: HistoryDetail | null = null;
  let detailProblem: HistoryProblem | null = null;
  let detailLoading = false;
  let detailRequest = 0;
  let adopted: string | null = null;
  let mounted = false;
  let busy = false;
  let actionProblem: HistoryProblem | null = null;
  let retryRefs: HistoryRef[] = [];
  let rename = '';
  let retryUsesInbox = false;

  const sourceOf = (entry: Pick<HistoryEntry, 'source'>) => storedSource(entry.source);
  const from = (entry: Pick<HistoryEntry, 'source'>, known: Source[]) => sourceLabel(sourceOf(entry), known);
  const visible = (all: HistoryEntry[], source: string | null) => source === null ? all : all.filter((entry) => sourceOf(entry) === source);
  const unique = (values: string[]) => [...new Set(values)];

  $: shown = visible(items, sourceFilter);
  $: selectable = shown.filter((entry) => entry.prompt === 'kept');
  // Only rows on the page count as selected, so an action never reaches a prompt that a filter hides.
  $: selectedEntries = selectable.filter((entry) => selected.has(historyKey(entry)));
  $: selectedRuns = new Set(selectedEntries.map((entry) => entry.run));
  $: allSelected = selectable.length > 0 && selectedEntries.length === selectable.length;
  $: picking = selectedEntries.length > 0;
  $: sourceChoices = sources.length || sourceFilter !== null ? seenSources : [];
  $: showFrom = sources.length > 0 || items.some((entry) => entry.source);
  $: filtered = Boolean(query || status || sourceFilter !== null);
  // A filter that finds nothing among the rows loaded may find something in the next ones.
  $: more = !shown.length && items.length > 0 && cursor !== '';
  $: if (mounted) adopt(params);
  $: if (mounted) typed(queryDraft);

  // What the address says: the search and the filters, and ref's details when it is given.
  const where = (ref: HistoryRef | null = detailRef, run = runFilter) => (
    { run: ref?.run, step: ref?.step, q: query, status, source: sourceFilter === null ? '' : sourceFilter || 'inbox', in: run }
  );
  const address = (ref?: HistoryRef | null, run?: string) => runsHash({ view: 'prompts', ...where(ref, run) });
  const addressKey = (of: Record<string, string | undefined>) => JSON.stringify([of.q, of.status, of.source, of.in, of.run, of.step].map((part) => part || ''));

  // adopt takes over what the address says. Typing replaces the address without a word to the router, so params
  // count only when they change.
  function adopt(next: Record<string, string>) {
    const key = addressKey(next);
    if (key === adopted) return;
    const first = adopted === null;
    adopted = key;
    const nextQuery = next.q ?? '';
    const nextStatus = next.status === 'failed' || next.status === 'done' ? next.status : '';
    const nextRun = next.in ?? '';
    const reload = first || nextQuery !== query || nextStatus !== status || nextRun !== runFilter;
    if (nextQuery !== query) { clearTimeout(typing); query = nextQuery; queryDraft = nextQuery; }
    status = nextStatus;
    runFilter = nextRun;
    showSource(next.source ? storedSource(next.source === 'inbox' ? '' : next.source) : null);
    if (reload) void load(true);
    const ref = next.run && next.step ? { run: next.run, step: next.step } : null;
    if ((ref && historyKey(ref)) !== (detailRef && historyKey(detailRef))) void showDetails(ref);
  }

  // A tick goes with its row: a prompt that is no longer on the page is not selected any more.
  function showSource(next: string | null) {
    sourceFilter = next;
    if (next !== null) seenSources = unique([...seenSources, next]);
    const keys = new Set(visible(items, next).map(historyKey));
    selected = new Set([...selected].filter((key) => keys.has(key)));
  }

  function merge(next: HistoryEntry[], reset: boolean) {
    if (reset) items = next;
    else {
      const byKey = new Map(items.map((item) => [historyKey(item), item]));
      next.forEach((item) => byKey.set(historyKey(item), item));
      items = [...byKey.values()];
    }
  }

  // An answer that a later search or filter has overtaken is dropped.
  async function load(reset = true) {
    const request = reset ? ++listRequest : listRequest;
    const current = () => pageActive() && request === listRequest;
    if (reset) loading = true;
    else loadingMore = true;
    try {
      const result = await listHistory({ q: query, status, run: runFilter, cursor: reset ? '' : cursor });
      if (!current()) return;
      // A reply without items (an older service, a proxy page) lists nothing rather than breaking the view.
      merge(Array.isArray(result.items) ? result.items : [], reset);
      cursor = result.next_cursor || '';
      keepDays = result.keep_days;
      retentionIssue = result.retention_issue || '';
      listError = '';
      resolve('load:history');
      seenSources = unique([...seenSources, ...items.map(sourceOf)]);
      showSource(sourceFilter);
    } catch (reason) {
      const message = (await historyProblem(reason)).message;
      if (!current()) return;
      if (items.length) notify({ tone: 'error', text: 'The prompts that ran could not be updated. Try again or check the Activity page.', key: 'load:history' });
      else listError = message;
    } finally {
      if (current()) {
        loading = false;
        loadingMore = false;
      }
    }
  }

  function typed(draft: string) {
    clearTimeout(typing);
    if (draft.trim() !== query) typing = setTimeout(search, typingDelay);
  }

  // Typing replaces the entry of the browser history: Back leaves the list and does not walk through the letters.
  // Not after the person has left: a page that is still loading keeps this one mounted, and its address is not ours.
  function search() {
    clearTimeout(typing);
    if (parseHash(location.hash).params.view !== 'prompts') return;
    if (queryDraft.trim() === query) return;
    query = queryDraft.trim();
    history.replaceState(history.state, '', address());
    adopted = addressKey(where());
    void load(true);
  }

  function setStatus(next: typeof status) {
    status = next;
    void load(true);
    navigateHash(address());
  }

  function filterSource(next: string | null) {
    showSource(next);
    navigateHash(address());
  }

  function clearSearch() {
    clearTimeout(typing);
    query = '';
    queryDraft = '';
    status = '';
    showSource(null);
    void load(true);
    navigateHash(address());
  }

  function toggle(entry: HistoryEntry) {
    const key = historyKey(entry);
    const next = new Set(selected);
    if (next.has(key)) next.delete(key); else next.add(key);
    selected = next;
    actionProblem = null;
  }

  // Select all means the rows shown.
  function toggleAll() {
    selected = new Set(allSelected ? [] : selectable.map(historyKey));
    actionProblem = null;
  }

  async function showDetails(ref: HistoryRef | null) {
    const request = ++detailRequest;
    detailRef = ref;
    detail = null;
    detailProblem = null;
    detailLoading = ref !== null;
    if (!ref) return;
    actionProblem = null;
    const current = () => pageActive() && request === detailRequest;
    try {
      const loaded = await readHistory(ref);
      if (current()) detail = loaded;
    } catch (reason) {
      const problem = await historyProblem(reason);
      if (current()) detailProblem = problem;
    } finally {
      if (current()) detailLoading = false;
    }
  }

  function openDetails(ref: HistoryRef) {
    search();
    void showDetails(ref);
    navigateHash(address(ref));
  }

  function closeDetails() {
    void showDetails(null);
    navigateHash(address(null));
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
        draftNotices(result.items, sources).forEach(notify);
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

  onMount(() => { mounted = true; });
  onDestroy(() => clearTimeout(typing));
</script>

<!-- Shown where the person is: in the open details, otherwise on the page. -->
{#snippet putBackProblem()}
  {#if actionProblem}
    <div class="mt-4 rounded-ctl border border-bad/30 bg-bad/10 p-3 text-bad" role="alert">
      <p>{actionProblem.message}</p>
      {#if historyNeedsName(actionProblem.code)}
        <div class="mt-3 flex flex-wrap items-end gap-2">
          <label class="field min-w-48 flex-1"><span class="label">Another name</span><input class="input mt-1 font-mono" bind:value={rename} placeholder="prompt-2.md" /></label>
          <Button label="Try this name" disabled={!rename || busy} onclick={() => putBack(retryRefs, 'fail', retryUsesInbox)} />
          {#if actionProblem.code === 'name_taken'}<Button label="Use a free name" disabled={busy} onclick={() => putBack(retryRefs, 'rename', retryUsesInbox)} />{/if}
        </div>
      {:else if inboxHelps}
        <Button label={retryRefs.length > 1 ? 'Save them in Drafts instead' : 'Save it in Drafts instead'} disabled={busy} onclick={retryInInbox} />
      {/if}
    </div>
  {/if}
{/snippet}

<!-- Not while a search is loading: its answer would get the cursor of the search before it. -->
{#snippet showMore()}
  <Button label={loadingMore ? 'Loading…' : 'Show 50 more'} variant="quiet" disabled={loadingMore || loading} onclick={() => load(false)}><Icon name="chevron" /></Button>
{/snippet}

<section class="min-w-0" aria-busy={loading} aria-label="By prompt">
  <!-- The actions for the ticked rows stand where the filters were: nothing floats over the rows. Both are always
       laid out in one cell and one of them shows, so the table stays where it is when a box is ticked or cleared. -->
  <div class="relative grid [&>*]:col-start-1 [&>*]:row-start-1">
    <div class={`flex min-h-9 flex-wrap items-center content-start gap-2 self-start max-tab:[&_button]:min-h-11 ${picking ? '' : 'invisible'}`} role="region" aria-label="Selected prompt actions" aria-hidden={!picking} inert={!picking}>
      <span class="px-1 text-muted">{selectedEntries.length} selected</span>
      <Button label="Run again" variant="primary" disabled={busy || selectedRuns.size !== 1} onclick={() => schedule(selectedEntries)}><Icon name="play" /></Button>
      <Button label="Put back as a draft" disabled={busy} onclick={() => putBack(selectedEntries)}><Icon name="copy" /></Button>
      <IconButton label="Clear selection" icon="x" onclick={() => selected = new Set()} />
    </div>
    <div class={picking ? 'invisible' : ''} aria-hidden={picking} inert={picking}>
    <div class="flex min-h-9 flex-wrap items-center gap-2" role="search">
      <SearchField class="min-w-[min(100%,260px)] flex-1 tab:max-w-[420px]" label="Search prompts" placeholder="Run, prompt, schedule or share…" bind:value={queryDraft} />
      <div class="flex gap-1.5" role="group" aria-label="Filter by status">
        <button type="button" class="chip" aria-pressed={status === ''} on:click={() => setStatus('')}>All</button>
        <button type="button" class="chip" aria-pressed={status === 'failed'} on:click={() => setStatus('failed')}><i class="dot bg-bad"></i>Failed</button>
        <button type="button" class="chip" aria-pressed={status === 'done'} on:click={() => setStatus('done')}><i class="dot bg-ok"></i>Done</button>
      </div>
      {#if runFilter}
        <span class="chip" aria-pressed="true">Run <span class="font-mono">{runFilter}</span><a class="-my-px -mr-1 grid size-control-compact place-items-center text-faint max-tab:size-11 hover:text-fg" href={address(null, '')} aria-label="Show every run"><Icon name="x" /></a></span>
      {/if}
    </div>
    {#if sourceChoices.length > 1 || sourceFilter !== null}
      <FilterChoice class="mt-3" label="Filter by where it came from" value={sourceFilter} onchange={filterSource}
        options={[{ value: null, label: 'From anywhere' }, ...sourceChoices.map((id) => ({ value: id, label: sourceLabel(id, sources) }))]} />
    {/if}
    </div>
    <!-- In the gap above the table, which is as high as this line. -->
    {#if selectedRuns.size > 1}<p class="absolute left-1 top-full max-w-full truncate text-xs leading-4 text-warn">Choose prompts from one run to run them again.</p>{/if}
  </div>

  {#if retentionIssue}<p class="mt-4 rounded-ctl border border-warn/30 bg-warn/10 p-3 text-warn" role="alert">Prompt retention is paused: {retentionIssue}</p>{/if}
  {#if !detail}{@render putBackProblem()}{/if}

  {#if loading && !items.length}
    <p class="py-12 text-center text-muted" role="status">Loading prompts…</p>
  {:else if listError && !items.length}
    <div class="mt-3 rounded-ctl border border-bad/30 bg-bad/10 p-3" role="alert"><p class="text-bad">{listError}</p><Button label="Try again" variant="quiet" onclick={() => load(true)} /></div>
  {:else}
    {#if !shown.length}
      <Empty title={more ? `None among the ${plural(items.length, 'prompt')} loaded` : filtered || runFilter ? 'No matching prompts' : 'No prompts here yet'} description={more ? 'Older prompts may match. Show more of them, or try another filter.' : filtered || runFilter ? 'Try another search or filter.' : keepDays === 0 ? 'Prompts appear here after a run takes them, for as long as you keep them.' : `Prompts appear here after a run takes them, for ${plural(keepDays, 'day')} (Settings › Folders & history).`}>
        {#if filtered}<div class="mt-3 flex flex-wrap justify-center gap-2">{#if more}{@render showMore()}{/if}<Button label="Clear search" onclick={clearSearch} /></div>{/if}
      </Empty>
    {:else}
      <!-- Below the tablet width each row is a card: tick, prompt and status, then the run under them. -->
      <div class="mt-4 max-w-full overflow-x-auto max-tab:overflow-x-visible">
        <!-- The roles are said aloud because a card is no table to the browser, and it is still one to a screen reader. -->
        <!-- svelte-ignore a11y_no_redundant_roles -->
        <table role="table" class="tbl max-tab:block" aria-label="Prompts that ran" data-cards>
          <thead role="rowgroup" class="max-tab:block"><tr role="row" class="max-tab:flex max-tab:[&>th:not(:first-child)]:sr-only"><th role="columnheader" scope="col" class="max-tab:px-0"><label class="flex cursor-pointer items-center"><span class="grid size-11 place-items-center"><input class="size-4 accent-accent" type="checkbox" aria-label="Select all" checked={allSelected} indeterminate={!allSelected && selectedEntries.length > 0} disabled={!selectable.length} on:change={toggleAll} /></span><span class="pr-2 text-sm font-normal normal-case tracking-normal text-muted tab:hidden" data-select-all-words>Select all</span></label></th><th role="columnheader" scope="col">Prompt</th><th role="columnheader" scope="col">Run</th><th role="columnheader" scope="col">Status</th><th role="columnheader" scope="col" class="hidden tab:table-cell">Trigger</th>{#if showFrom}<th role="columnheader" scope="col" class="hidden tab:table-cell">From</th>{/if}<th role="columnheader" scope="col" class="hidden tab:table-cell">Retention</th></tr></thead>
          <tbody role="rowgroup" class="max-tab:block">
            {#each shown as entry (historyKey(entry))}
              <tr role="row" class="max-tab:grid max-tab:grid-cols-[44px_minmax(0,1fr)_auto] max-tab:items-start max-tab:gap-x-2 max-tab:border-b max-tab:border-line/60 max-tab:py-1 max-tab:[&>td]:h-auto max-tab:[&>td]:border-0 max-tab:[&>td]:px-0" aria-selected={selected.has(historyKey(entry))}>
                <td role="cell" class="max-tab:row-span-2"><label class="grid size-11 cursor-pointer place-items-center"><input class="size-4 accent-accent" type="checkbox" checked={selected.has(historyKey(entry))} disabled={entry.prompt !== 'kept'} aria-label={`Select ${entry.step} from ${entry.run}`} on:change={() => toggle(entry)} /></label></td>
                <td role="cell" class="min-w-0 py-2 tab:min-w-44"><button type="button" class="block max-w-full text-left tab:max-w-[28ch]" on:click={() => openDetails(entry)}><span class="block truncate font-mono link">{entry.step}</span><span class="block truncate text-xs text-muted">{entry.title}</span></button>{#if entry.project}<ProjectChip projects={[entry.project]} />{/if}{#if entry.prompt !== 'kept'}<span class="mt-1 block text-xs text-bad">Its copy is missing, so it cannot run again.</span>{/if}</td>
                <td role="cell" class="min-w-0 whitespace-nowrap max-tab:col-span-2 max-tab:col-start-2 max-tab:row-start-2 max-tab:whitespace-normal max-tab:pb-2 max-tab:[overflow-wrap:anywhere]"><a class="whitespace-nowrap font-mono link max-tab:inline-flex max-tab:min-h-11 max-tab:items-center" href={`#run/${encodeURIComponent(entry.run)}`}>{entry.run}</a><span class="mt-1 block text-xs text-faint">{relative(entry.run_finished) || 'Not finished'}</span><span class="mt-1 block text-xs text-muted tab:hidden">{triggerOf(entry)}{#if scheduleOf(entry)}{' · '}{scheduleOf(entry)}{/if}{#if showFrom}{' · '}{from(entry, sources)}{/if}</span><span class="mt-1 block text-xs text-faint tab:hidden">{removesIn(entry.removes_at)}</span></td>
                <td role="cell" class="max-tab:col-start-3 max-tab:row-start-1 max-tab:py-2 max-tab:pr-1"><HistoryState state={entry.status} /></td>
                <td role="cell" class="hidden tab:table-cell"><span class="block whitespace-nowrap">{triggerOf(entry)}</span>{#if triggerDetail(entry)}<span class="mt-1 block max-w-28 truncate text-xs text-faint" title={triggerDetail(entry)}>{triggerDetail(entry)}</span>{/if}</td>
                {#if showFrom}<td role="cell" class="hidden tab:table-cell"><span class="block max-w-28 truncate" title={from(entry, sources)}>{from(entry, sources)}</span></td>{/if}
                <td role="cell" class="hidden whitespace-nowrap text-xs text-faint tab:table-cell">{removesIn(entry.removes_at)}</td>
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
    {/if}
    {#if items.length}<div class="mt-3 flex items-center justify-between gap-3"><p class="text-xs text-faint">Showing {shown.length}{shown.length < items.length ? ` of the ${items.length} loaded` : ''} {items.length === 1 ? 'prompt' : 'prompts'}</p>{#if cursor && shown.length}{@render showMore()}{/if}</div>{/if}
  {/if}
</section>

<HistoryDetails
  ref={detailRef} {detail} {sources} problem={detailProblem} loading={detailLoading} {busy}
  onclose={closeDetails} onschedule={(ref, content) => schedule([ref], content)} onputback={(ref) => putBack([ref])}
>{@render putBackProblem()}</HistoryDetails>
