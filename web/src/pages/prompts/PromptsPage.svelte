<script lang="ts">
  import { onMount, tick } from 'svelte';
  import { notify, resolve, resolveLoadsOnDestroy } from '../../lib/notices';
  import { readQueue, readStatus } from '../../lib/page-reads';
  import { navigateHash, parseHash } from '../../lib/router';
  import {
    addressedSource, configuredSources, getWaiting, importWaiting, QueueClientError, relistSource,
    sourceBlocked, storedSource, usableSources, waitingTotal, type QueueState, type WaitingItem, type WaitingList
  } from '../../lib/queue';
  import { getSources, type Source, type SourceList } from '../../lib/sources';
  import type { StartState } from '../../lib/runs';
  import { isTime } from '../../lib/timeline/run-data';
  import { guardLeave } from '../../lib/ui/leave-guard';
  import Tabs from '../../lib/ui/Tabs.svelte';
  import AddPrompt from './add/AddPrompt.svelte';
  import HistoryTab from './history/HistoryTab.svelte';
  import QueueTab from './queue/QueueTab.svelte';
  import WaitingTab from './waiting/WaitingTab.svelte';
  import { runAgainHash } from '../run/presentation';

  export let title = 'Prompts';
  export let params: Record<string, string> = {};
  export let poll = true;
  const pageActive = resolveLoadsOnDestroy('prompts-status');

  let queue: QueueState | null = null;
  let waiting: WaitingList | null = null;
  let nextStart = '';
  let start: StartState | undefined;
  let timezone = '';
  let activeRun = '';
  let statusRead = false;
  let loading = true;
  let queueError = '';
  let waitingError = '';
  let waitingCode = '';
  let waitingLoading = true;
  let waitingVersion = 0;
  let waitingFor: string | null = null;
  let sourceList: SourceList | null = null;
  let sourcesError = '';
  let sourcesVersion = 0;
  // chosen is the source last shown: the Waiting tab and Add a prompt come back to it.
  let chosen = '';
  // addSource is the source picked inside Add a prompt; its address keeps the prompt it was opened with.
  let addSource: string | null = null;
  let shownSource: string | null = null;
  // addressSource is the source shown at the last address: a new one was read when it changed, not again after.
  let addressSource = '';
  let mounted = false;
  // settled is the source an address without a name came to. A poll that reads the sources again never changes it;
  // only a new address or a click does. editing: a prompt is open in the Waiting tab.
  let settled: { address: string; id: string } | null = null;
  let editing = false;
  let routeParams: Record<string, string> = { ...params };
  let receivedParams = params;
  let explicitParams = Object.keys(params).length > 0;
  let pendingFile: File | null = null;
  let initialHistoryContent: string | null = null;
  let waitingTab: WaitingTab | undefined;
  let queueTab: QueueTab | undefined;
  let timer: ReturnType<typeof setInterval> | undefined;
  let activeLoad: Promise<QueueState | undefined> | null = null;

  $: if (params !== receivedParams) { receivedParams = params; explicitParams = Object.keys(params).length > 0; routeParams = { ...params }; addSource = null; }
  $: tab = routeParams.tab === 'waiting' || routeParams.tab === 'history' || routeParams.tab === 'add' ? routeParams.tab : 'queue';
  $: sources = configuredSources(sourceList);
  $: source = sourceToShow(routeParams, tab, addSource, chosen, sources, editing);
  $: block = sourceBlocked(source, sources);
  $: showSource(source);
  $: waitingCount = sources.length ? waitingTotal(sources, source, waiting?.items.length) : waiting?.items.length ?? queue?.by_name.waiting;

  // An address that names a source shows that one, also when it is off. Only without a name may the first source
  // that is on stand in for a share that is off: a file name must never be looked up in another source.
  function sourceToShow(route: Record<string, string>, view: string, picked: string | null, last: string, all: Source[], open: boolean) {
    if (view === 'add' && picked !== null) return picked;
    if (route.source !== undefined) return view === 'add' ? addressedSource(route.source, all) : storedSource(route.source);
    const address = JSON.stringify([view, route]);
    if (settled?.address === address) return settled.id;
    const wanted = view === 'waiting' ? '' : last;
    const first = sourceBlocked(wanted, all) && !open ? usableSources(all)[0] : undefined;
    const id = first ? storedSource(first.id) : wanted;
    if (all.length) settled = { address, id };
    return id;
  }

  function showSource(next: string) {
    if (next === shownSource) return;
    shownSource = next;
    chosen = next;
    waiting = null;
    waitingError = '';
    waitingCode = '';
    if (mounted) void loadWaiting();
  }

  function friendlyError(caught: unknown) {
    if (caught instanceof QueueClientError && caught.status === 503 && caught.code !== 'source_unavailable') return `${caught.message} Fix the problem and restart NightAgent.`;
    return caught instanceof Error ? caught.message : String(caught);
  }

  async function loadSources() {
    const version = ++sourcesVersion;
    try {
      const next = await getSources();
      if (!pageActive() || version !== sourcesVersion) return;
      sourceList = next;
      sourcesError = '';
    } catch (caught) {
      if (pageActive() && version === sourcesVersion) sourcesError = friendlyError(caught);
    }
  }

  // fresh asks the source itself, not the service's kept list.
  async function loadWaiting(fresh = false) {
    const id = source;
    if (sourceBlocked(id, sources)) { waitingVersion += 1; waitingFor = null; waitingLoading = false; waiting = null; return; }
    const version = ++waitingVersion;
    waitingFor = id;
    waitingLoading = true;
    try {
      if (fresh && id) await relistSource(id);
      const next = await getWaiting(id);
      if (!pageActive() || version !== waitingVersion) return;
      waiting = next;
      waitingError = '';
      waitingCode = '';
    } catch (caught) {
      if (!pageActive() || version !== waitingVersion) return;
      waitingError = friendlyError(caught);
      waitingCode = caught instanceof QueueClientError ? caught.code : '';
    }
    waitingFor = null;
    waitingLoading = false;
    // The read may have changed the source's health and the age of its list.
    if (sources.length) await loadSources();
  }

  // Polls never queue up behind a slow source, and leave a source that failed to Try again, or to the next
  // time the service itself reached it.
  function pollWaiting() {
    if (waitingFor === source) return;
    if (source && tab !== 'waiting' && tab !== 'add') return;
    if (source && waitingError && !['ok', 'slow'].includes(sources.find((item) => item.id === source)?.status.health ?? '')) return;
    void loadWaiting();
  }

  // load answers when the queue is read: a slow source never holds up the rest of the page.
  function load(background = false, withWaiting = true, polling = false): Promise<QueueState | undefined> {
    const previous = activeLoad;
    if (polling && previous) return previous;
    const current = (async () => {
      if (previous) await previous;
      if (!pageActive()) return undefined;
      if (!background) loading = true;
      if (withWaiting) pollWaiting();
      void loadSources();
      const [queueResult, statusResult] = await Promise.allSettled([readQueue(), readStatus(undefined, null)]);
      if (!pageActive()) return undefined;
      if (queueResult.status === 'fulfilled') { queue = queueResult.value; queueError = ''; }
      else queueError = friendlyError(queueResult.reason);
      if (statusResult.status === 'fulfilled') {
        nextStart = statusResult.value.next ?? '';
        start = statusResult.value.start;
        timezone = statusResult.value.timezone ?? '';
        activeRun = statusResult.value.runs?.filter((run) => !isTime(run.finished)).at(-1)?.id ?? '';
        statusRead = true;
        resolve('load:prompts-status');
      } else notify({ tone: 'error', text: 'Prompt timing could not be updated. Try again or check the Logs page.', key: 'load:prompts-status' });
      loading = false;
      return queueResult.status === 'fulfilled' ? queueResult.value : undefined;
    })();
    activeLoad = current;
    return current.finally(() => { if (activeLoad === current) activeLoad = null; });
  }

  function readRoute() {
    const route = parseHash(window.location.hash);
    if (route.id === 'prompts') { routeParams = route.params; addSource = null; }
  }

  function requestCurrentLeave(action: () => void) {
    if (tab === 'waiting' && waitingTab) waitingTab.requestLeave(action);
    else if (tab === 'queue' && queueTab) queueTab.requestLeave(action);
    else action();
  }

  function navigateAfterState(hash: string) {
    void tick().then(() => {
      if (window.location.hash !== hash) navigateHash(hash);
    });
  }

  function go(hash: string, next: Record<string, string>) {
    const navigate = () => {
      settled = null;
      editing = false;
      routeParams = next;
      addSource = null;
      navigateAfterState(hash);
    };
    requestCurrentLeave(navigate);
  }

  function selectTab(next: string) {
    initialHistoryContent = null;
    if (next === 'waiting') showWaiting(chosen);
    else if (next === 'history') go('#prompts/history', { tab: 'history' });
    else go('#prompts', {});
  }

  function showWaiting(id: string) {
    if (id) go(`#prompts/waiting/${encodeURIComponent(id)}`, { tab: 'waiting', source: id });
    else go('#prompts/waiting', { tab: 'waiting' });
  }

  function openAdd(file?: File) { pendingFile = file ?? null; initialHistoryContent = null; go('#prompts/add', { tab: 'add' }); }
  // from is the source that holds the file now: the share for a dropped one.
  function finishAdd(next?: 'queue' | 'waiting', from = chosen) {
    pendingFile = null;
    if (next !== 'waiting') { selectTab('queue'); return; }
    if (from === source) void loadWaiting();
    showWaiting(from);
  }
  function scheduleWaiting(item: WaitingItem) {
    const from = waiting?.source || (sources.length ? 'default' : 'inbox');
    go(`#prompts/add/waiting/${encodeURIComponent(from)}/${encodeURIComponent(item.name)}`, { tab: 'add', source: from, name: item.name });
  }
  function scheduleHistory(pick: { run: string; steps: string[]; content?: string }) {
    const hash = runAgainHash({ id: pick.run }, pick.steps.map((name) => ({ name })));
    initialHistoryContent = pick.content ?? null;
    go(hash, parseHash(hash).params);
  }

  // importByName answers how many files it scheduled. The Waiting tab shows why it failed.
  async function importByName(): Promise<number> {
    if (!queue) throw new Error('The queue has not been read yet. Try again in a moment.');
    let added: number;
    try { added = (await importWaiting(waiting?.source ?? '', queue)).entries.length; }
    catch (caught) {
      const files = caught instanceof QueueClientError ? Object.entries(caught.fields).map(([name, issue]) => ` ${name}: ${issue}`) : [];
      throw new Error(friendlyError(caught) + files.join(''));
    }
    await Promise.all([load(true), loadWaiting()]);
    return added;
  }

  // After a new address the source on screen may be another one; showSource reads that one first.
  function reload() {
    void tick().then(() => {
      const switched = source !== addressSource;
      addressSource = source;
      return load(true, !switched);
    });
  }

  onMount(() => {
    if (!explicitParams) readRoute();
    void tick().then(() => { mounted = true; addressSource = source; return load(); });
    const unguard = guardLeave({
      blocks: () => !!(tab === 'waiting' ? waitingTab?.isDirty() : tab === 'queue' && queueTab?.isDirty()),
      ask: requestCurrentLeave
    });
    const hash = () => { if (!explicitParams) readRoute(); reload(); };
    window.addEventListener('hashchange', hash, { capture: true });
    if (poll) timer = setInterval(() => load(true, true, true), 6000);
    return () => { unguard(); window.removeEventListener('hashchange', hash, { capture: true }); if (timer) clearInterval(timer); };
  });
</script>

<section data-route="prompts" aria-label={title} aria-busy={loading || waitingLoading} class="min-w-0 px-4 py-5 tab:px-6 tab:py-6">
  <h1 class="sr-only">{title}</h1>
  <div class="flex flex-wrap items-end justify-between gap-3">
    <Tabs label="Prompt views" value={tab === 'add' ? 'waiting' : tab} tabs={[{ value: 'queue', label: 'Queue', count: queue?.entries.length ?? 0 }, { value: 'waiting', label: 'Waiting', count: waitingCount }, { value: 'history', label: 'History' }]} onchange={selectTab} />
    {#if tab !== 'add'}<button type="button" class="btn-primary" on:click={() => openAdd()}>Add a prompt</button>{/if}
  </div>

  {#if sourcesError && !sourceList}<p class="mt-3 text-[12px] text-warn" role="status">{sourcesError} Only the share is shown.</p>{/if}

  {#if tab === 'add' && queue}
    <AddPrompt
      {queue} {waiting} params={routeParams} initialFile={pendingFile} {initialHistoryContent} {nextStart} {timezone} {activeRun} {statusRead}
      {sources} waitingSource={source} {block} waitingLoading={waitingLoading} {waitingError} {waitingCode}
      onpicksource={(id) => { addSource = id; addressSource = id; }} onrefreshsource={() => loadWaiting(true)}
      onrefresh={async () => { await load(true); }} oncancel={() => { pendingFile = null; selectTab('queue'); }}
      ondone={finishAdd}
    />
  {:else if tab === 'waiting'}
    <WaitingTab
      bind:this={waitingTab} bind:editing {waiting} loading={waitingLoading} error={waitingError} errorCode={waitingCode} {source} {sources} {block}
      onpicksource={showWaiting} onrelist={() => loadWaiting(true)}
      onschedule={scheduleWaiting} onimport={importByName} onrefresh={() => loadWaiting()}
    />
  {:else if tab === 'history'}
    <div class="mt-5"><HistoryTab params={routeParams} {sources} onschedule={scheduleHistory} /></div>
  {:else}
    <QueueTab bind:this={queueTab} {queue} {sources} {start} {nextStart} {timezone} loading={loading} error={queueError} onadd={openAdd} onrefresh={() => load(true)} />
  {/if}
</section>
