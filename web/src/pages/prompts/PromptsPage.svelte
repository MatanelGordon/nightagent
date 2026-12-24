<script lang="ts">
  import { onMount, tick } from 'svelte';
  import { requestJSON } from '../../lib/api';
  import { navigateHash, parseHash } from '../../lib/router';
  import {
    canonicalSource, configuredSources, getQueue, getWaiting, importWaiting, QueueClientError, relistSource,
    sourceBlocked, usableSources, waitingTotal, type QueueState, type WaitingItem, type WaitingList
  } from '../../lib/queue';
  import { getSources, type Source, type SourceList } from '../../lib/sources';
  import Tabs from '../../lib/ui/Tabs.svelte';
  import AddPrompt from './add/AddPrompt.svelte';
  import HistoryTab from './history/HistoryTab.svelte';
  import QueueTab from './queue/QueueTab.svelte';
  import WaitingTab from './waiting/WaitingTab.svelte';

  export let title = 'Prompts';
  export let params: Record<string, string> = {};
  export let poll = true;

  let queue: QueueState | null = null;
  let waiting: WaitingList | null = null;
  let nextStart = '';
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
  let acceptedHash = window.location.hash;
  let permittedHash = '';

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
    if (route.source !== undefined) return canonicalSource(route.source, all);
    const address = JSON.stringify([view, route]);
    if (settled?.address === address) return settled.id;
    const wanted = view === 'waiting' ? '' : last;
    const first = sourceBlocked(wanted, all) && !open ? usableSources(all)[0] : undefined;
    const id = first ? canonicalSource(first.id, all) : wanted;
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
      if (version !== sourcesVersion) return;
      sourceList = next;
      sourcesError = '';
    } catch (caught) {
      if (version === sourcesVersion) sourcesError = friendlyError(caught);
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
      if (version !== waitingVersion) return;
      waiting = next;
      waitingError = '';
      waitingCode = '';
    } catch (caught) {
      if (version !== waitingVersion) return;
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
  async function load(background = false, withWaiting = true) {
    if (!background) loading = true;
    if (withWaiting) pollWaiting();
    void loadSources();
    const [queueResult, statusResult] = await Promise.allSettled([getQueue(), requestJSON<{ next?: string }>('status')]);
    if (queueResult.status === 'fulfilled') { queue = queueResult.value; queueError = ''; }
    else queueError = friendlyError(queueResult.reason);
    if (statusResult.status === 'fulfilled') nextStart = statusResult.value.next ?? '';
    loading = false;
    return queueResult.status === 'fulfilled' ? queueResult.value : undefined;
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
      if (window.location.hash === hash) { permittedHash = ''; return; }
      permittedHash = hash;
      navigateHash(hash);
      if (window.location.hash !== hash) permittedHash = '';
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
    const encoded = pick.steps.map(encodeURIComponent).join(',');
    initialHistoryContent = pick.content ?? null;
    go(`#prompts/add/history/${encodeURIComponent(pick.run)}/${encoded}`, { tab: 'add', run: pick.run, steps: pick.steps.join(',') });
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
    const hash = (event: HashChangeEvent) => {
      const target = window.location.hash;
      if (target === acceptedHash) { permittedHash = ''; if (!explicitParams) readRoute(); reload(); return; }
      if (target === permittedHash) {
        permittedHash = '';
        acceptedHash = target;
        if (!explicitParams) readRoute();
        reload();
        return;
      }
      permittedHash = '';
      let acceptedImmediately = false;
      let checking = true;
      requestCurrentLeave(() => {
        if (checking) acceptedImmediately = true;
        else navigateAfterState(target);
      });
      checking = false;
      if (acceptedImmediately) {
        acceptedHash = target;
        if (!explicitParams) readRoute();
        reload();
      } else {
        event.stopImmediatePropagation();
        window.location.hash = acceptedHash;
      }
    };
    window.addEventListener('hashchange', hash, { capture: true });
    if (poll) timer = setInterval(() => void load(true), 6000);
    return () => { window.removeEventListener('hashchange', hash, { capture: true }); if (timer) clearInterval(timer); };
  });
</script>

<section data-route="prompts" aria-label={title} aria-busy={loading || waitingLoading} class="min-w-0 px-4 py-5 tab:px-6 tab:py-6">
  <h1 class="sr-only">{title}</h1>
  <div class="flex flex-wrap items-end justify-between gap-3">
    <Tabs label="Prompt views" value={tab === 'add' ? 'waiting' : tab} tabs={[{ value: 'queue', label: 'Queue', count: queue?.entries.length ?? 0 }, { value: 'waiting', label: 'Waiting', count: waitingCount }, { value: 'history', label: 'History' }]} onchange={selectTab} />
    {#if tab !== 'add'}<button type="button" class="btn-primary" on:click={() => openAdd()}>Add a prompt</button>{/if}
  </div>

  {#if sourcesError && !sourceList}<p class="mt-3 text-[12px] text-warn" role="status">{sourcesError} Only the share is shown.</p>{/if}

  {#if tab === 'add' && queue && (waiting || sources.length)}
    <AddPrompt
      {queue} {waiting} params={routeParams} initialFile={pendingFile} {initialHistoryContent} {nextStart}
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
    <QueueTab bind:this={queueTab} {queue} {sources} loading={loading} error={queueError} onadd={openAdd} onrefresh={() => load(true)} />
  {/if}
</section>
