<script lang="ts">
  import { onMount, tick } from 'svelte';
  import { notify, resolve, resolveLoadsOnDestroy } from '../../lib/notices';
  import { readQueue, readStatus } from '../../lib/page-reads';
  import { navigateHash, parseHash } from '../../lib/router';
  import {
    configuredSources, importWaiting, keepCounts, LIST_AGE, listIsOld, QueueClientError,
    sourceBlocked, storedSource, usableSources, waitingTotal, type QueueState, type WaitingItem, type WaitingList
  } from '../../lib/queue';
  import { getSources, type Source, type SourceList } from '../../lib/sources';
  import NothingRunsThem from '../../lib/queue/NothingRunsThem.svelte';
  import type { StartState } from '../../lib/runs';
  import RunNow from '../../lib/runs/RunNow.svelte';
  import { hasNextRun, missedText, nextRunOf, noNextRun, noRunReason, unreadRun, type NextRun } from '../../lib/runs/hours';
  import { waitingLoaders, type WaitingRead } from './waiting-loader';
  import { isTerminal, isTime, type Run } from '../../lib/timeline/run-data';
  import { guardLeave } from '../../lib/ui/leave-guard';
  import { words } from '../../lib/words';
  import Tabs from '../../lib/ui/Tabs.svelte';
  import AddPrompt from './add/AddPrompt.svelte';
  import ChainTab from './chain/ChainTab.svelte';
  import WaitingTab from './waiting/WaitingTab.svelte';
  import { takeEditedText } from '../runs/edited-text';
  import { listSchedules, type ScheduleSummary } from '../schedules/api';

  export let title = 'Prompts';
  export let params: Record<string, string> = {};
  export let poll = true;
  const pageActive = resolveLoadsOnDestroy('prompts-status');

  let queue: QueueState | null = null;
  let waiting: WaitingList | null = null;
  // next is what was last read: a status that cannot be read again changes nothing.
  let next: NextRun = noNextRun;
  let start: StartState | undefined;
  // runs: as the status lists them, the newest first. schedules: the recurring prompts, as last read.
  let runs: Run[] = [];
  let schedules: ScheduleSummary[] = [];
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
  const loader = waitingLoaders();
  const askedAt = new Map<string, number>();
  // chosen is the source last shown in Waiting.
  let chosen = '';
  let shownSource: string | null = null;
  // addressSource is the source shown at the last address: a new one was read when it changed, not again after.
  let addressSource = '';
  let mounted = false;
  // settled is the source an address without a name came to. A poll that reads the sources again never changes it;
  // only a new address or a click does. editing: a prompt is open in the Drafts tab.
  let settled: { address: string; id: string } | null = null;
  let editing = false;
  let routeParams: Record<string, string> = { ...params };
  let receivedParams = params;
  let explicitParams = Object.keys(params).length > 0;
  let pendingFile: File | null = null;
  // The text a person edited in By prompt before running it again: Runs kept it for this address.
  let initialHistoryContent = takeEditedText(window.location.hash);
  let waitingTab: WaitingTab | undefined;
  let chainTab: ChainTab | undefined;
  let addTab: AddPrompt | undefined;
  let navigatingTo = '';
  let timer: ReturnType<typeof setInterval> | undefined;
  type PageRead = { queue?: QueueState; next: NextRun };
  let activeLoad: Promise<PageRead> | null = null;
  // dragging: a file is held over the page, which then says that it takes the file.
  let dragging = false;
  let page: HTMLElement;

  $: if (params !== receivedParams) { receivedParams = params; explicitParams = Object.keys(params).length > 0; routeParams = { ...params }; }
  $: tab = routeParams.tab === 'waiting' || routeParams.tab === 'add' ? routeParams.tab : 'chain';
  $: activeRun = runs.filter((run) => !isTime(run.finished)).at(-1)?.id ?? '';
  $: aboutToStart = !!queue?.entries.some((entry) => entry.when?.code === 'next');
  $: sources = configuredSources(sourceList);
  $: source = sourceToShow(routeParams, tab, chosen, sources, editing);
  $: block = sourceBlocked(source, sources);
  $: showSource(source);
  $: queued = queue?.entries ?? [];
  $: queueCount = queued.length + runs.filter((run) => !isTime(run.finished)).reduce((count, run) => count + run.steps.filter((step) => !isTerminal(step.status)).length, 0);
  $: noRun = queued.length ? noRunReason(next) : '';
  // Missed working hours explain only the prompts that were there for them.
  $: missed = queued.some((entry) => Date.parse(entry.added) < Date.parse(next.nightly?.missed?.at ?? '')) ? missedText(next) : '';
  // Every few seconds the source on screen is read, and the Inbox on every tab. Add a prompt reads them all itself.
  $: polled = !source || tab === 'waiting';
  $: picking = tab === 'add' && !routeParams.run;
  // While a prompt is added no tab is chosen: the person is in neither list, and each tab leads back to one.
  $: shownTab = tab !== 'add' ? tab : '';
  // Run now is for a start outside the working hours: inside them the chain starts by itself. With nothing to
  // start the empty chain says so, and where nothing will run the prompts the banner offers it.
  $: offersRunNow = tab === 'chain' && next.read && !activeRun && !noRun && !next.hours?.open && start?.code !== 'nothing_scheduled';
  $: waitingCount = sources.length ? waitingTotal(sources, source, polled ? waiting?.items.length : undefined) : waiting?.items.length ?? queue?.by_name.waiting;

  // An address that names a source shows that one, also when it is off. Only without a name may the first source
  // that is on stand in for an Inbox that is off: a file name must never be looked up in another source.
  function sourceToShow(route: Record<string, string>, view: string, last: string, all: Source[], open: boolean) {
    if (view === 'waiting' && route.source !== undefined) return storedSource(route.source);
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
      sourceList = { ...next, items: keepCounts(configuredSources(next), sources) };
      sourcesError = '';
    } catch (caught) {
      if (pageActive() && version === sourcesVersion) sourcesError = friendlyError(caught);
    }
  }

  async function listAgain(id: string) {
    try { await loader(id).count(); }
    catch { /* The source keeps its last count, and its health says that it failed. */ }
    if (pageActive() && !document.hidden) await loadSources();
  }

  // A source that is not shown is listed again when its list is old, so that its count stays true.
  async function listOthers() {
    await tick();
    if (!pageActive() || document.hidden || picking) return;
    const now = Date.now();
    for (const item of usableSources(sources)) {
      const id = storedSource(item.id);
      if (polled && id === source || !listIsOld(item, now) || now - (askedAt.get(id) ?? 0) < LIST_AGE) continue;
      askedAt.set(id, now);
      void listAgain(id);
    }
  }

  async function loadWaiting(mode?: WaitingRead) {
    const id = source;
    if (sourceBlocked(id, sources)) { waitingVersion += 1; waitingFor = null; waitingLoading = false; waiting = null; return; }
    const version = ++waitingVersion;
    const current = () => pageActive() && version === waitingVersion;
    waitingFor = id;
    waitingLoading = true;
    try {
      const next = await loader(id).read(mode);
      if (!current()) return;
      waiting = next;
      waitingError = '';
      waitingCode = '';
    } catch (caught) {
      if (!current()) return;
      waitingError = friendlyError(caught);
      waitingCode = caught instanceof QueueClientError ? caught.code : '';
    }
    waitingFor = null;
    waitingLoading = false;
    // The read may have changed the source's health and the age of its list.
    if (sources.length && !document.hidden) await loadSources();
  }

  // Polls never queue up behind a slow source, and leave a source that failed to Try again, or to the next
  // time the service itself reached it.
  function pollWaiting() {
    if (picking || waitingFor === source || !polled) return;
    if (source && waitingError && !['ok', 'slow'].includes(sources.find((item) => item.id === source)?.status.health ?? '')) return;
    void loadWaiting();
  }

  // A run that starts takes drafts into it, and the quick look reads only the queue: read the drafts too, once,
  // so that no prompt is counted in both tabs. The first look finds no start, and a run seen again is not new.
  let seenRuns: Set<string> | null = null;
  function takeInDrafts(now: Run[]) {
    const ids = new Set(now.map((run) => run.id));
    if (seenRuns && now.some((run) => !isTime(run.finished) && !seenRuns!.has(run.id))) pollWaiting();
    seenRuns = ids;
  }

  // load answers when the chain is read: a slow source never holds up the rest of the page.
  function load(background = false, withWaiting = true, polling = false): Promise<PageRead> {
    const previous = activeLoad;
    if (polling && previous) return previous;
    const current = (async () => {
      if (previous) await previous;
      if (!pageActive()) return { next: noNextRun };
      if (!background) loading = true;
      if (withWaiting) pollWaiting();
      void loadSources().then(listOthers);
      const [queueResult, statusResult, scheduleResult] = await Promise.allSettled([readQueue(), readStatus(undefined, null), listSchedules()]);
      if (!pageActive()) return { next: noNextRun };
      // The recurring prompts only add to the picture: without them the chain shows what it had.
      if (scheduleResult.status === 'fulfilled') schedules = scheduleResult.value.items ?? [];
      if (queueResult.status === 'fulfilled') { queue = queueResult.value; queueError = ''; }
      else queueError = friendlyError(queueResult.reason);
      if (statusResult.status === 'fulfilled') {
        next = nextRunOf(statusResult.value);
        start = statusResult.value.start;
        runs = statusResult.value.runs ?? [];
        takeInDrafts(runs);
        resolve('load:prompts-status');
      } else notify({ tone: 'error', text: 'Prompt timing could not be updated. Try again or check the Activity page.', key: 'load:prompts-status' });
      loading = false;
      return {
        queue: queueResult.status === 'fulfilled' ? queueResult.value : undefined,
        next: statusResult.status === 'fulfilled' ? next : noNextRun
      };
    })();
    activeLoad = current;
    return current.finally(() => { if (activeLoad === current) activeLoad = null; });
  }

  function readRoute() {
    const route = parseHash(window.location.hash);
    if (route.id === 'prompts') routeParams = route.params;
  }

  function requestCurrentLeave(action: () => void) {
    if (tab === 'waiting' && waitingTab) waitingTab.requestLeave(action);
    else if (tab === 'chain' && chainTab) chainTab.requestLeave(action);
    else if (tab === 'add' && addTab) addTab.requestLeave(action);
    else action();
  }

  // An answer that comes after the person left the page must not lead them back.
  function navigateAfterState(hash: string) {
    void tick().then(() => {
      if (pageActive() && window.location.hash !== hash) { navigatingTo = hash; navigateHash(hash); }
    });
  }

  function go(hash: string, next: Record<string, string>) {
    const navigate = () => {
      settled = null;
      editing = false;
      routeParams = next;
      navigateAfterState(hash);
    };
    requestCurrentLeave(navigate);
  }

  function selectTab(next: string) {
    initialHistoryContent = null;
    if (next === 'waiting') showWaiting(chosen);
    else go('#prompts', {});
  }

  // A run that Run now started shows on the chain, with its progress and its controls.
  async function showRun() {
    selectTab('chain');
    await load(true, false);
  }

  function showWaiting(id: string) {
    if (id) go(`#prompts/waiting/${encodeURIComponent(id)}`, { tab: 'waiting', source: id });
    else go('#prompts/waiting', { tab: 'waiting' });
  }

  function selectDraft(name: string) {
    const from = name ? source || 'default' : source;
    const hash = `#prompts/waiting${from ? '/' + encodeURIComponent(from) : ''}${name ? '/' + encodeURIComponent(name) : ''}`;
    settled = null;
    routeParams = { tab: 'waiting', ...(from ? { source: from } : {}), ...(name ? { name } : {}) };
    navigateAfterState(hash);
  }

  // Only a file is taken: a text selection or a link that is dragged over the page is none. Add a prompt has its
  // own place for a file.
  const hasFile = (event: DragEvent) => [...(event.dataTransfer?.types ?? [])].includes('Files');
  const carriesFile = (event: DragEvent) => tab !== 'add' && hasFile(event) && !modalOpen();
  // An open sheet or dialog has the page: a file dropped then opens nothing and replaces nothing.
  const modalOpen = () => !!document.querySelector('[aria-modal="true"]');
  function refuse(event: DragEvent) {
    if (tab === 'add' || !hasFile(event)) return;
    event.preventDefault();
    if (event.dataTransfer) event.dataTransfer.dropEffect = 'none';
    dragging = false;
  }
  // Entering and staying show the overlay; it is not counted, because an element that the poll removes under the
  // pointer never says that the file left it.
  function dragOver(event: DragEvent) {
    if (!carriesFile(event)) { refuse(event); return; }
    event.preventDefault();
    dragging = true;
  }
  // The file left the page when what it goes to is not in the page (nothing, when it leaves the window).
  function dragLeave(event: DragEvent) {
    const to = event.relatedTarget;
    if (!(to instanceof Node && page?.contains(to))) dragging = false;
  }
  function dropFile(event: DragEvent) {
    if (!carriesFile(event)) { refuse(event); return; }
    event.preventDefault();
    dragging = false;
    const file = event.dataTransfer?.files?.[0];
    if (file) openAdd(file);
  }
  const endDrag = () => { dragging = false; };

  // The file is kept only once the page really leaves for Add a prompt: after "Keep editing" none is left behind.
  function openAdd(file?: File) {
    requestCurrentLeave(() => {
      pendingFile = file ?? null;
      initialHistoryContent = null;
      settled = null;
      editing = false;
      routeParams = { tab: 'add' };
      navigateAfterState('#prompts/add');
    });
  }
  // from is the source that holds the file now: the Inbox for a device file kept waiting.
  function finishAdd(next?: 'chain' | 'waiting', from = chosen) {
    pendingFile = null;
    if (next !== 'waiting') { selectTab('chain'); return; }
    if (from === source) void loadWaiting('afterWrite');
    showWaiting(from);
  }
  function scheduleWaiting(item: WaitingItem) {
    const from = waiting?.source || (sources.length ? 'default' : 'inbox');
    pendingFile = null;
    go(`#prompts/add/waiting/${encodeURIComponent(from)}/${encodeURIComponent(item.name)}`, { tab: 'add', source: from, name: item.name });
  }

  async function rereadAll() { await Promise.all([load(true, false), loadWaiting('afterWrite')]); }

  // importByName answers how many files it added to the chain. The Waiting tab shows why it failed.
  async function importByName(): Promise<number> {
    if (!queue) throw new Error('The queue has not been read yet. Try again in a moment.');
    const from = source;
    const fresh = await load(true, false);
    if (!hasNextRun(fresh.next)) throw new Error(`Nothing was added. ${noRunReason(fresh.next) || unreadRun} Check the working hours in Settings and try again.`);
    if (source !== from || tab !== 'waiting') return 0;
    let added: number;
    try { added = (await importWaiting(from, queue)).entries.length; }
    catch (caught) {
      if (caught instanceof QueueClientError && caught.code === 'no_run') {
        await load(true, false);
        throw new Error('Nothing was added. Open a draft to run it now or keep it as a draft.');
      }
      const files = caught instanceof QueueClientError ? Object.entries(caught.fields).map(([name, issue]) => ` ${name}: ${issue}`) : [];
      throw new Error(friendlyError(caught) + files.join(''));
    }
    await rereadAll();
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
      blocks: (hash) => hash !== navigatingTo && !!(tab === 'waiting' ? waitingTab?.isDirty() : tab === 'add' ? addTab?.isDirty() : tab === 'chain' && chainTab?.isDirty()),
      ask: requestCurrentLeave
    });
    const hash = () => {
      navigatingTo = '';
      if (!explicitParams) readRoute();
      // A link of the top bar changes the address without openAdd: a file or an edited text kept for Add a prompt
      // must not wait for the next visit. Into Add they stay, as openAdd sets the file before the address changes.
      const address = parseHash(window.location.hash);
      if (address.id === 'prompts' && address.params.tab !== 'add') { pendingFile = null; initialHistoryContent = null; }
      reload();
    };
    window.addEventListener('hashchange', hash, { capture: true });
    if (poll) timer = setInterval(() => { if (!document.hidden) void load(true, true, true); }, 6000);
    // While a run is at work or a prompt is about to start, the chain is read as often as a person watches it.
    const live = poll ? setInterval(() => { if (!document.hidden && tab === 'chain' && (activeRun || aboutToStart)) void load(true, false, true); }, 1500) : undefined;
    return () => { unguard(); window.removeEventListener('hashchange', hash, { capture: true }); if (timer) clearInterval(timer); if (live) clearInterval(live); };
  });
</script>

<svelte:window on:keydown={(event) => { if (event.key === 'Escape') endDrag(); }} on:blur={endDrag} on:drop={endDrag} on:dragend={endDrag} />

<!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
<section data-route="prompts" aria-label={title} aria-busy={loading || (tab === 'waiting' && waitingLoading)} class="relative min-w-0" bind:this={page} on:dragenter={dragOver} on:dragover={dragOver} on:dragleave={dragLeave} on:drop={dropFile}>
  <!-- It takes no pointer events, so the file is never "over" it and it cannot flicker. Its sentence stays in view on a scrolled page. -->
  {#if dragging}<div class="pointer-events-none absolute inset-0 z-20 flex min-h-40 items-start justify-center rounded-panel border border-dashed border-accent bg-ink-950/80 px-4 pt-16 text-center" data-drop-overlay><p class="sticky top-16 text-sm font-medium text-fg" role="status">Drop the Markdown file to add it as a prompt</p></div>{/if}
  <h1 class="sr-only">{title}</h1>
  <div class="flex flex-wrap items-end justify-between gap-3 max-tab:min-h-11">
    <Tabs label="Prompt views" value={shownTab} tabs={[{ value: 'chain', label: 'Queue', count: queueCount }, { value: 'waiting', label: words.drafts, count: waitingCount }]} onchange={selectTab} />
    <!-- Add a prompt is in the top bar. On a phone Run now stands on the line of the tabs, 44 px high, and its sentence wraps under them. -->
    {#if offersRunNow}
      <div class="flex flex-wrap items-center justify-end gap-x-2 gap-y-1 max-tab:[&>button]:min-h-11 max-tab:[&>p]:basis-full" data-page-actions>
        <RunNow state={start} variant="secondary" onstarted={showRun} />
      </div>
    {/if}
  </div>

  {#if sourcesError && !sourceList}<p class="mt-3 text-xs text-warn" role="status">{sourcesError} Only the Inbox is shown.</p>{/if}

  {#if queue && noRun}
    <div class="mt-4 rounded-panel border border-warn/40 bg-warn/10 px-4 py-3 text-warn" role="status">
      <NothingRunsThem {queue} reason={noRun} {start} onstarted={showRun} onmoved={rereadAll}><a class="btn" href="#settings/schedule">Open settings</a></NothingRunsThem>
      {#if missed}<p class="mt-3 text-xs">{missed}</p>{/if}
    </div>
  {:else if missed}<p class="mt-3 text-xs text-muted" role="status">{missed}</p>{/if}

  {#if tab === 'add' && queue}
    <AddPrompt bind:this={addTab}
      {queue} params={routeParams} initialFile={pendingFile} {initialHistoryContent} {next} {activeRun} {sources}
      onrefresh={async () => (await load(true, false)).next} oncancel={() => { pendingFile = null; selectTab('chain'); }}
      ondone={finishAdd}
    />
  {:else if tab === 'waiting'}
    <WaitingTab
      bind:this={waitingTab} bind:editing {waiting} loading={waitingLoading} error={waitingError} errorCode={waitingCode} {source} {sources} {block} {next}
      name={routeParams.name ?? ''} onselect={selectDraft} onpicksource={showWaiting} onrelist={() => loadWaiting('refresh')}
      onschedule={scheduleWaiting} onimport={importByName} onrefresh={() => loadWaiting('afterWrite')}
    />
  {:else}
    <ChainTab bind:this={chainTab} {queue} {sources} {runs} {schedules} runNow={offersRunNow && start?.ok !== false} {next} loading={loading} error={queueError} onadd={openAdd} onrefresh={async () => (await load(true)).queue} />
  {/if}
</section>
