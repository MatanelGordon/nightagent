<script lang="ts">
  import { onMount, tick } from 'svelte';
  import { requestJSON } from '../../lib/api';
  import { navigateHash, parseHash } from '../../lib/router';
  import {
    getQueue, getWaiting, importWaiting, QueueClientError,
    type QueueState, type WaitingItem, type WaitingList
  } from '../../lib/queue';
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

  $: if (params !== receivedParams) { receivedParams = params; explicitParams = Object.keys(params).length > 0; routeParams = { ...params }; }
  $: tab = routeParams.tab === 'waiting' || routeParams.tab === 'history' || routeParams.tab === 'add' ? routeParams.tab : 'queue';

  function friendlyError(caught: unknown) {
    if (caught instanceof QueueClientError && caught.status === 503) return `${caught.message} Fix the problem and restart NightAgent.`;
    return caught instanceof Error ? caught.message : String(caught);
  }

  async function load(background = false) {
    if (!background) loading = true;
    const [queueResult, waitingResult, statusResult] = await Promise.allSettled([
      getQueue(), getWaiting(routeParams.source === 'inbox' ? '' : routeParams.source ?? ''), requestJSON<{ next?: string }>('status')
    ]);
    if (queueResult.status === 'fulfilled') { queue = queueResult.value; queueError = ''; }
    else queueError = friendlyError(queueResult.reason);
    if (waitingResult.status === 'fulfilled') { waiting = waitingResult.value; waitingError = ''; }
    else waitingError = friendlyError(waitingResult.reason);
    if (statusResult.status === 'fulfilled') nextStart = statusResult.value.next ?? '';
    loading = false;
    return queueResult.status === 'fulfilled' ? queueResult.value : undefined;
  }

  function readRoute() {
    const route = parseHash(window.location.hash);
    if (route.id === 'prompts') routeParams = route.params;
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
      routeParams = next;
      navigateAfterState(hash);
    };
    requestCurrentLeave(navigate);
  }

  function selectTab(next: string) {
    initialHistoryContent = null;
    if (next === 'waiting') go('#prompts/waiting', { tab: 'waiting' });
    else if (next === 'history') go('#prompts/history', { tab: 'history' });
    else go('#prompts', {});
  }

  function openAdd(file?: File) { pendingFile = file ?? null; initialHistoryContent = null; go('#prompts/add', { tab: 'add' }); }
  function scheduleWaiting(item: WaitingItem) {
    const source = waiting?.source || 'inbox';
    go(`#prompts/add/waiting/${encodeURIComponent(source)}/${encodeURIComponent(item.name)}`, { tab: 'add', source, name: item.name });
  }
  function scheduleHistory(pick: { run: string; steps: string[]; content?: string }) {
    const encoded = pick.steps.map(encodeURIComponent).join(',');
    initialHistoryContent = pick.content ?? null;
    go(`#prompts/add/history/${encodeURIComponent(pick.run)}/${encoded}`, { tab: 'add', run: pick.run, steps: pick.steps.join(',') });
  }

  async function importByName() {
    if (!queue) return;
    try {
      await importWaiting(waiting?.source ?? '', queue);
      await load(true);
    } catch (caught) { waitingError = friendlyError(caught); }
  }

  onMount(() => {
    if (!explicitParams) readRoute();
    void load();
    const hash = (event: HashChangeEvent) => {
      const target = window.location.hash;
      if (target === acceptedHash) { permittedHash = ''; if (!explicitParams) readRoute(); void load(true); return; }
      if (target === permittedHash) {
        permittedHash = '';
        acceptedHash = target;
        if (!explicitParams) readRoute();
        void load(true);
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
        void load(true);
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

<section data-route="prompts" aria-label={title} aria-busy={loading} class="min-w-0 px-4 py-5 tab:px-6 tab:py-6">
  <h1 class="sr-only">{title}</h1>
  <div class="flex flex-wrap items-end justify-between gap-3">
    <Tabs label="Prompt views" value={tab === 'add' ? 'waiting' : tab} tabs={[{ value: 'queue', label: 'Queue', count: queue?.entries.length ?? 0 }, { value: 'waiting', label: 'Waiting', count: waiting?.items.length ?? queue?.by_name.waiting }, { value: 'history', label: 'History' }]} onchange={selectTab} />
    {#if tab !== 'add'}<button type="button" class="btn-primary" on:click={() => openAdd()}>Add a prompt</button>{/if}
  </div>

  {#if tab === 'add' && queue && waiting}
    <AddPrompt {queue} {waiting} params={routeParams} initialFile={pendingFile} {initialHistoryContent} {nextStart} onrefresh={async () => { await load(true); }} oncancel={() => { pendingFile = null; selectTab('queue'); }} ondone={(next) => { pendingFile = null; selectTab(next ?? 'queue'); }} />
  {:else if tab === 'waiting'}
    <WaitingTab bind:this={waitingTab} {waiting} loading={loading} error={waitingError} source={routeParams.source === 'inbox' ? '' : routeParams.source ?? ''} onschedule={scheduleWaiting} onimport={importByName} onrefresh={async () => { await load(true); }} />
  {:else if tab === 'history'}
    <div class="mt-5"><HistoryTab params={routeParams} onschedule={scheduleHistory} /></div>
  {:else}
    <QueueTab bind:this={queueTab} {queue} loading={loading} error={queueError} onadd={openAdd} onrefresh={() => load(true)} />
  {/if}
</section>
