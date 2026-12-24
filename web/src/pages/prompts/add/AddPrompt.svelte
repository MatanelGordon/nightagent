<script lang="ts">
  import { tick } from 'svelte';
  import ChainGraph from '../../../lib/flow/ChainGraph.svelte';
  import type { ChainEdge, ChainLane, ChainNode } from '../../../lib/flow/types';
  import { APIError, requestJSON } from '../../../lib/api';
  import {
    addQueueEntry, answerPlace, canonicalSource, QueueClientError, sourceLabel, type QueueAddInput, type QueueEntry,
    type QueueState, type SourceBlock, type WaitingItem, type WaitingList
  } from '../../../lib/queue';
  import type { Source } from '../../../lib/sources';
  import Segmented from '../../../lib/ui/Segmented.svelte';
  import SourceNotice from '../SourceNotice.svelte';
  import SourcePicker from '../SourcePicker.svelte';
  import { enqueueHistory, historyProblem, type HistoryRef } from '../history/api';

  export let queue: QueueState;
  // waiting is null while the source shown has no list: it is being read, or it cannot be.
  export let waiting: WaitingList | null;
  export let sources: Source[] = [];
  export let waitingSource = '';
  export let block: SourceBlock = '';
  export let waitingLoading = false;
  export let waitingError = '';
  export let waitingCode = '';
  export let onpicksource: (id: string) => void = () => undefined;
  export let onrefreshsource: () => Promise<void> = async () => undefined;
  export let params: Record<string, string> = {};
  export let initialFile: File | null = null;
  export let initialHistoryContent: string | null = null;
  export let nextStart = '';
  export let onrefresh: () => Promise<void> = async () => undefined;
  export let ondone: (tab?: 'queue' | 'waiting', source?: string) => void = () => undefined;
  export let oncancel: () => void = () => undefined;

  let initialized = '';
  let source = '';
  let file = '';
  let name = '';
  let uploadContent = '';
  let origin: 'waiting' | 'upload' | 'history' | 'history_steps' | '' = '';
  let historyRun = '';
  let historySteps: string[] = [];
  let editingHistory = false;
  let historyOriginalContent = '';
  let historyContent = '';
  let filter = '';
  let scheduling = true;
  let newChain = false;
  let picked = new Set<string>();
  let checking = false;
  let valid = false;
  let busy = false;
  let error = '';
  let summary = '';
  let showRename = false;
  let checkVersion = 0;
  let initializedFile: File | null = null;
  let notice = '';
  let pickedSource = waitingSource;
  let shareOffered = false;
  // stepSources: where the kept copies of a run came from; null until known. A detached one came from a source
  // that was removed since, also when another one has its ID now.
  type StepSource = { id: string; detached: boolean };
  let stepSources: Record<string, StepSource> | null = null;
  let stepSourcesFor = '';
  let stepSourcesError = '';

  $: routeSignature = JSON.stringify(params);
  $: if (routeSignature !== initialized) initializeRoute(params, routeSignature);
  $: if (waitingSource !== pickedSource) changeSource(waitingSource);
  $: if (sources.length && historyRun && historyRun !== stepSourcesFor) void loadStepSources(historyRun);
  $: answers = answerPlaces(origin, source, historySteps, stepSources, sources);
  $: if (initialFile && initialFile !== initializedFile) { initializedFile = initialFile; void chooseUpload(initialFile); }
  $: entryByID = new Map(queue.entries.map((entry) => [entry.id, entry]));
  $: lastEntries = queue.entries.filter((entry) => entry.last);
  $: shownWaiting = (waiting?.items ?? []).filter((item) => `${item.name}\n${item.title}`.toLowerCase().includes(filter.trim().toLowerCase()));
  $: displayName = origin === 'history_steps' ? `${historySteps.length} kept prompts` : name || file || 'The prompt';
  $: lanes = graphLanes(queue, newChain);
  $: nodes = graphNodes(queue, picked, newChain, origin ? displayName : '');
  $: edges = graphEdges(queue, picked, !!origin && !newChain);
  $: buttonLabel = !scheduling ? 'Keep waiting' : newChain ? 'Schedule as a new chain' : picked.size > 1 ? 'Schedule the join' : picked.size === 1 ? `Schedule after ${labelIn(entryByID, [...picked][0])}` : 'Schedule';
  $: {
    scheduling; origin; checking; error; newChain; valid; picked; displayName; entryByID;
    summary = choiceSummary();
  }

  function initializeRoute(route: Record<string, string>, signature: string) {
    initialized = signature;
    source = route.source === undefined ? '' : waitingSource;
    pickedSource = waitingSource;
    shareOffered = false;
    file = '';
    name = '';
    uploadContent = '';
    historyRun = route.run ?? '';
    historySteps = historyStepNames(route.steps ?? '', route.history === 'history-list');
    editingHistory = initialHistoryContent !== null && historySteps.length === 1;
    historyOriginalContent = initialHistoryContent ?? '';
    historyContent = historyOriginalContent;
    picked = new Set();
    scheduling = true;
    error = '';
    notice = '';
    valid = false;
    showRename = false;
    if (route.run && historySteps.length) {
      origin = historySteps.length > 1 ? 'history_steps' : 'history';
      file = historySteps[0];
      name = historySteps[0];
      newChain = historySteps.length > 1;
    } else if (route.name) {
      origin = 'waiting';
      file = route.name;
      name = route.name;
      newChain = false;
    } else {
      origin = '';
      newChain = false;
    }
    if (origin && newChain) void validateChoice();
  }

  // A file belongs to the source it was picked in: another source can hold another file of the same name.
  function changeSource(next: string) {
    pickedSource = next;
    filter = '';
    if (origin !== 'waiting') return;
    checkVersion += 1;
    checking = false;
    origin = '';
    source = '';
    file = '';
    name = '';
    error = '';
    notice = '';
    valid = false;
    showRename = false;
  }

  async function loadStepSources(run: string) {
    stepSourcesFor = run;
    stepSources = null;
    stepSourcesError = '';
    try {
      const found = await requestJSON<{ steps?: { name: string; source?: string; detached?: boolean }[] }>(`runs/${encodeURIComponent(run)}`);
      if (run !== stepSourcesFor) return;
      stepSources = Object.fromEntries((found.steps ?? []).map((step) => [step.name, { id: canonicalSource(step.source, sources), detached: !!step.detached }]));
    } catch (caught) {
      if (run === stepSourcesFor) stepSourcesError = `The source of ${historySteps.length === 1 ? 'this prompt' : 'these prompts'} could not be read: ${caught instanceof Error ? caught.message : String(caught)}`;
    }
  }

  function answerPlaces(from: typeof origin, id: string, steps: string[], known: Record<string, StepSource> | null, all: Source[]) {
    if (!from) return ['Pick a file first.'];
    if (from === 'upload') return ['An uploaded file has no source, so its answer stays in NightAgent.'];
    if (from === 'waiting') return [answerPlace(id, all)];
    return known ? [...new Set(steps.map((step) => answerPlace(known[step]?.id ?? '', all, known[step]?.detached)))] : ['Back to the source of each prompt.'];
  }

  function stepSourceName(known: StepSource | undefined, all: Source[]) {
    return known?.detached && known.id ? `${known.id} (removed)` : sourceLabel(known?.id ?? '', all);
  }

  function historyStepNames(value: string, serialized: boolean) {
    if (!serialized) return value.split(',').filter(Boolean);
    try {
      const names = JSON.parse(value);
      return Array.isArray(names) && names.every((name) => typeof name === 'string') ? names : [];
    } catch {
      return [];
    }
  }

  function graphLanes(state: QueueState, ownChain: boolean): ChainLane[] {
    const lanes = state.chains.map((chain, order) => ({ id: chain.id, label: `Chain ${chain.id}`, summary: `${chain.entries.length} ${chain.entries.length === 1 ? 'step' : 'steps'}`, order }));
    if (ownChain) lanes.push({ id: '__new', label: 'New chain', summary: 'the uploaded prompt', order: lanes.length });
    return lanes;
  }

  function graphNodes(state: QueueState, selected: Set<string>, ownChain: boolean, newName: string): ChainNode[] {
    const existing = state.chains.flatMap((chain) => chain.entries.map((id, order): ChainNode | null => {
      const entry = state.entries.find((item) => item.id === id);
      return entry ? {
        id, lane: entry.chain, order, label: `${entry.label} ${entry.name}`, state: 'queued', summary: entry.last ? 'last step · can be picked' : `runs before ${nextLabel(state, entry)}`,
        selectable: entry.last, selected: selected.has(entry.id), pickLabel: `Run after ${entry.label} ${entry.name}`
      } : null;
    })).filter((node): node is ChainNode => node !== null);
    if (!newName) return existing;
    const parents = [...selected].map((id) => state.entries.find((entry) => entry.id === id)).filter((entry): entry is QueueEntry => !!entry);
    const lane = ownChain ? '__new' : parents[0]?.chain ?? state.chains[0]?.id ?? '__new';
    const order = Math.max(0, ...existing.map((node) => node.order + 1));
    return [...existing, { id: '__new-prompt', lane, order, label: `new ${newName}`, state: 'queued', summary: ownChain ? 'its own chain' : selected.size > 1 ? 'new session · given every answer' : selected.size === 1 ? 'continues that chain' : 'pick a last step', selectable: false }];
  }

  function graphEdges(state: QueueState, selected: Set<string>, connectPrompt: boolean): ChainEdge[] {
    const existing = state.entries.flatMap((entry) => (entry.after ?? []).map((parent) => ({ id: `${parent}-${entry.id}`, source: parent, target: entry.id, state: (entry.after?.length ?? 0) > 1 ? 'dependency' as const : 'queued' as const })));
    if (!connectPrompt) return existing;
    return [...existing, ...[...selected].map((parent) => ({ id: `${parent}-__new-prompt`, source: parent, target: '__new-prompt', state: 'dependency' as const }))];
  }

  function nextLabel(state: QueueState, entry: QueueEntry) {
    return state.entries.find((candidate) => candidate.after?.includes(entry.id))?.label ?? 'the next step';
  }

  function labelIn(entries: Map<string, QueueEntry>, id: string) { return entries.get(id)?.label ?? id; }
  function labelFor(id: string) { return labelIn(entryByID, id); }
  function pickedLabels() { return [...picked].map(labelFor); }

  function choiceSummary() {
    if (!scheduling) return 'It stays in its source as a waiting file. Nothing runs it until you schedule it, here or through the API.';
    if (!origin) return 'Choose or drop a Markdown file first.';
    if (checking) return 'Checking this choice…';
    if (error) return '';
    if (newChain) return valid ? `${displayName} starts a new chain, side by side with the others, in a session of its own.` : 'Checking this choice…';
    const labels = pickedLabels();
    if (labels.length === 0) return 'Pick at least one last step, or turn on New chain.';
    if (!valid) return 'Checking this choice…';
    if (labels.length === 1) return `Runs after ${labels[0]} finishes, as the next step of its chain.`;
    const parents = labels.length === 2 ? `${labels[0]} and ${labels[1]}` : `${labels.slice(0, -1).join(', ')}, and ${labels.at(-1)}`;
    return `A join. It waits for ${parents}, then starts a new session given every one of their answers. If one of them fails, the join is skipped, as any step after a failed one is.`;
  }

  function inputFor(uploadAsContent = false): QueueAddInput | null {
    let input: QueueAddInput;
    if (origin === 'upload' || uploadAsContent) input = { name, content: uploadContent };
    else if (origin === 'waiting') input = { name: name === file ? undefined : name, source, file };
    else if (origin === 'history') input = {
      name: name === file ? undefined : name,
      history: {
        run: historyRun,
        step: historySteps[0],
        ...(editingHistory && historyContent !== historyOriginalContent ? { content: historyContent } : {})
      }
    };
    else if (origin === 'history_steps') input = { history_steps: { run: historyRun, steps: historySteps } };
    else return null;
    return { ...input, ...(newChain ? { new_chain: true } : { after: [...picked] }) };
  }

  async function chooseWaiting(item: WaitingItem) {
    source = waitingSource;
    file = item.name;
    name = item.name;
    origin = 'waiting';
    showRename = false;
    error = item.issue ? `This file cannot run: ${item.issue}` : '';
    valid = false;
    if (!item.issue && (newChain || picked.size)) await validateChoice();
  }

  async function chooseUpload(chosen: File | undefined) {
    if (!chosen) return;
    if (!chosen.name.toLowerCase().endsWith('.md')) { error = 'Choose a Markdown file whose name ends in .md.'; return; }
    source = '';
    file = chosen.name;
    name = chosen.name;
    uploadContent = await chosen.text();
    origin = 'upload';
    showRename = false;
    error = '';
    valid = false;
    if (newChain || picked.size) await validateChoice();
  }

  function isPicked(item: WaitingItem, from: typeof origin, id: string, chosen: string, shown: string) {
    return from === 'waiting' && id === shown && chosen === item.name;
  }

  function togglePick(id: string) {
    if (newChain) return;
    const next = new Set(picked);
    next.has(id) ? next.delete(id) : next.add(id);
    picked = next;
    valid = false;
    void validateChoice();
  }

  function toggleNewChain() {
    if (origin === 'history_steps') return;
    newChain = !newChain;
    valid = false;
    void validateChoice();
  }

  function setWhen(next: string) {
    scheduling = next === 'schedule';
    error = '';
    valid = !scheduling;
    if (scheduling) void validateChoice();
  }

  function errorMessage(caught: unknown) {
    if (!(caught instanceof QueueClientError)) return caught instanceof Error ? caught.message : String(caught);
    if (caught.code === 'queue_changed' || caught.code === 'not_last_step') return 'The queue changed while you were choosing. Selections that are no longer last steps were removed while NightAgent redraws and checks again.';
    if (caught.code === 'name_taken') return 'That name is already in the queue. Choose another name.';
    if (sources.length && (caught.code === 'source_unavailable' || caught.code === 'source_gone')) {
      const label = origin === 'waiting' ? sourceLabel(source, sources) : 'The source';
      return caught.code === 'source_unavailable'
        ? `Nothing was scheduled. ${label} did not answer, so the file could not be copied. The queue is as it was. Try again in a moment.`
        : `Nothing was scheduled. ${label} is switched off or no longer set up.`;
    }
    if (caught.status === 503) return `${caught.message} Fix the problem and restart NightAgent.`;
    return caught.message;
  }

  function prunePickedToTails() {
    const tails = new Set(queue.entries.filter((entry) => entry.last).map((entry) => entry.id));
    const next = new Set([...picked].filter((id) => tails.has(id)));
    if (next.size !== picked.size) picked = next;
  }

  async function validateChoice(recheck = true): Promise<boolean> {
    const input = inputFor();
    if (!scheduling || !input || (!newChain && picked.size === 0)) { valid = !scheduling; return valid; }
    const version = ++checkVersion;
    checking = true;
    valid = false;
    error = '';
    try {
      await addQueueEntry(input, queue, true);
      if (version === checkVersion) valid = true;
      return true;
    } catch (caught) {
      if (version !== checkVersion) return false;
      error = errorMessage(caught);
      if (caught instanceof QueueClientError && (caught.code === 'queue_changed' || caught.code === 'not_last_step')) notice = error;
      showRename = caught instanceof QueueClientError && caught.code === 'name_taken';
      if (recheck && caught instanceof QueueClientError && (caught.code === 'queue_changed' || caught.code === 'not_last_step')) {
        await onrefresh();
        await tick();
        prunePickedToTails();
        error = '';
        return validateChoice(false);
      }
      return false;
    } finally { if (version === checkVersion) checking = false; }
  }

  async function saveUpload() {
    try {
      await requestJSON(`prompts/${encodeURIComponent(name)}`, { method: 'PUT', body: { content: uploadContent, original: '' } });
      file = name;
      origin = 'waiting';
      await onrefresh();
      return true;
    } catch (caught) {
      if (caught instanceof APIError && caught.status === 409) {
        showRename = true;
        error = `A waiting file named ${name} already exists. Choose a different name.`;
      } else error = caught instanceof Error ? caught.message : String(caught);
      return false;
    }
  }

  async function keepWaiting(inShare = false) {
    if (origin === 'upload') {
      if (!await saveUpload()) return;
      ondone('waiting', '');
      return;
    }
    if (origin === 'history' || origin === 'history_steps') {
      const items: HistoryRef[] = historySteps.map((step) => ({ run: historyRun, step, ...(inShare ? { source: '' } : {}) }));
      shareOffered = false;
      try {
        const result = await enqueueHistory(items, 'fail');
        if (result?.failed) {
          // The ones before it are back already; only the rest may be sent again.
          historySteps = historySteps.slice(result.failed.index);
          error = `${result.items.length} of ${items.length} put back. ${result.failed.error}`;
          shareOffered = canUseShare(result.failed.code);
          return;
        }
        ondone('waiting', canonicalSource(result?.items?.[0]?.source, sources));
      } catch (caught) {
        const problem = await historyProblem(caught);
        error = `Nothing was put back. ${problem.message}`;
        shareOffered = canUseShare(problem.code);
      }
      return;
    }
    ondone('waiting', source);
  }

  const canUseShare = (code: string) => sources.length > 0 && ['source_gone', 'source_unavailable'].includes(code);

  async function putInShare() {
    busy = true;
    error = '';
    try { await keepWaiting(true); } finally { busy = false; }
  }

  async function submit() {
    if (!origin || busy) return;
    busy = true;
    error = '';
    try {
      if (!scheduling) { await keepWaiting(); return; }
      if (!await validateChoice(false)) return;
      if (origin === 'upload' && !await saveUpload()) return;
      if (!await validateChoice(false)) return;
      const input = inputFor();
      if (!input) return;
      await addQueueEntry(input, queue, false);
      await onrefresh();
      ondone('queue');
    } catch (caught) {
      error = errorMessage(caught);
      showRename = caught instanceof QueueClientError && caught.code === 'name_taken';
      if (caught instanceof QueueClientError && (caught.code === 'queue_changed' || caught.code === 'not_last_step')) {
        notice = error;
        await onrefresh();
        await tick();
        prunePickedToTails();
        error = '';
        await validateChoice(false);
      }
    } finally { busy = false; }
  }
</script>

<section class="mt-5 min-w-0" aria-labelledby="add-heading">
  <div class="flex flex-wrap items-start gap-3"><div class="min-w-0 flex-1"><h2 id="add-heading" class="font-display text-[20px] font-bold tracking-tight">Add a prompt</h2><p class="mt-1 max-w-[70ch] text-[13px] text-muted">A file in a folder or bucket only waits. It runs when you schedule it here or through the API. Its name no longer decides its chain.</p></div><button type="button" class="btn-quiet" on:click={oncancel}>Close</button></div>
  {#if notice}<p class="mt-4 rounded-panel border border-warn/40 bg-warn/10 px-4 py-3 text-warn" role="alert">{notice}</p>{/if}
  {#if error && error !== notice}<p class="mt-4 rounded-panel border border-bad/40 bg-bad/10 px-4 py-3 text-bad" role="alert">{error}</p>{/if}
  {#if shareOffered}<button type="button" class="btn mt-3" disabled={busy} on:click={putInShare}>Put it in the share instead</button>{/if}
  {#if showRename}<label class="mt-3 block max-w-sm"><span class="label">Use another name</span><input class="input mt-1 font-mono" bind:value={name} on:input={() => { showRename = false; error = ''; valid = false; if (scheduling) void validateChoice(); }}></label>{/if}

  <section class="panel mt-5" aria-labelledby="add-file"><header class="flex items-center gap-2 border-b border-line px-4 py-3"><span class="grid size-5 place-items-center rounded-full bg-ink-700 font-mono text-[11px]">1</span><h3 id="add-file" class="text-[13px] font-semibold">The file</h3><span class="ml-auto text-[12px] text-faint">Drop one, or pick a waiting file</span></header>
    {#if origin === 'history' || origin === 'history_steps'}<div class="p-4"><p class="font-mono text-[13px]">{historySteps.join(', ')}</p><p class="mt-1 text-[12px] text-muted">Kept {historySteps.length === 1 ? 'copy' : 'copies'} from run <span class="font-mono">{historyRun}</span>. {editingHistory ? 'Change the text below, or leave it untouched to use the exact archived bytes.' : 'NightAgent reads the exact archived bytes.'}</p>{#if sources.length}{#if stepSources}<p class="mt-1 text-[12px] text-muted">From {[...new Set(historySteps.map((step) => stepSourceName(stepSources?.[step], sources)))].join(', ')}</p>{:else if stepSourcesError}<p class="mt-1 text-[12px] text-warn" role="status">{stepSourcesError}</p>{/if}{/if}{#if editingHistory}<label class="mt-4 block"><span class="label">Prompt text</span><textarea class="input mt-1 min-h-[300px] resize-y bg-ink-950 py-3 font-mono text-[12px] leading-[1.65]" bind:value={historyContent} on:input={() => { valid = false; if (newChain || picked.size) void validateChoice(); }}></textarea></label>{/if}</div>
    {:else}<div class="grid gap-4 p-4 desk:grid-cols-[minmax(0,320px)_minmax(0,1fr)]"><label class="flex min-h-[190px] cursor-pointer flex-col items-center justify-center gap-2 rounded-panel border border-dashed border-line-strong bg-ink-950/40 px-4 py-6 text-center" on:dragover|preventDefault on:drop|preventDefault={(event) => chooseUpload(event.dataTransfer?.files?.[0])}><span class="text-2xl text-muted">↑</span><span class="text-[13px] font-medium">Drop a Markdown file here</span><span class="help max-w-[30ch]">NightAgent saves it as a waiting file first, then copies it into the queue.</span><span class="btn mt-1">Choose a file…</span><input class="sr-only" type="file" accept=".md,text/markdown" aria-label="Choose a Markdown file" on:change={(event) => chooseUpload(event.currentTarget.files?.[0])}></label>
      <div class="min-w-0"><div class="flex flex-wrap items-center gap-2">{#if sources.length}<SourcePicker {sources} value={waitingSource} shownCount={waiting?.items.length} onpick={onpicksource} />{:else}<Segmented label="Source" value="inbox" options={[{ value: 'inbox', label: 'inbox' }]} />{/if}<label class="min-w-[160px] flex-1"><span class="sr-only">Filter waiting files</span><input class="input" bind:value={filter} placeholder="Filter by name or first line"></label></div>{#if sources.length}<SourceNotice {sources} id={waitingSource} {block} listed={waiting !== null} loading={waitingLoading} error={waitingError} errorCode={waitingCode} onrefresh={onrefreshsource} />{:else}<p class="help mt-2">Inbox · {waiting?.items.length ?? 0} waiting</p>{/if}{#if waiting}<ul class="mt-2 max-h-[250px] divide-y divide-line/60 overflow-y-auto rounded-panel border border-line" role="listbox" aria-label="Waiting files">{#each shownWaiting as item}<li><button type="button" role="option" aria-selected={isPicked(item, origin, source, file, waitingSource)} aria-label={`${item.name}, ${item.title || 'no first line'}`} class:shadow-[inset_2px_0_0_var(--color-accent)]={isPicked(item, origin, source, file, waitingSource)} class:bg-ink-700={isPicked(item, origin, source, file, waitingSource)} class="flex w-full items-start gap-3 px-3 py-2.5 text-left hover:bg-ink-700" on:click={() => chooseWaiting(item)}><span class="mt-0.5 grid size-4 flex-none place-items-center rounded-full border border-line-strong">{isPicked(item, origin, source, file, waitingSource) ? '✓' : ''}</span><span class="min-w-0 flex-1"><span class="flex gap-2"><span class="truncate font-mono text-[13px]">{item.name}</span><span class="ml-auto font-mono text-[11px] text-faint">{item.bytes.toLocaleString()} B</span></span><span class:text-bad={item.issue} class="mt-0.5 block truncate text-[12px] text-muted">{item.issue || item.title || 'No first line'}</span></span></button></li>{:else}{#if sources.length}<li class="px-3 py-4 text-[12.5px] text-muted">{filter.trim() ? 'No file matches.' : `Nothing waits in ${sourceLabel(waitingSource, sources)}.`}</li>{/if}{/each}</ul>{/if}</div>
    </div>{/if}
  </section>

  <section class="panel mt-4" aria-labelledby="add-when"><header class="flex flex-wrap items-center gap-3 border-b border-line px-4 py-3"><span class="grid size-5 place-items-center rounded-full bg-ink-700 font-mono text-[11px]">2</span><h3 id="add-when" class="text-[13px] font-semibold">When it runs</h3><div class="ml-auto"><Segmented label="Schedule or keep waiting" value={scheduling ? 'schedule' : 'wait'} options={[{ value: 'schedule', label: 'Schedule for the next run' }, { value: 'wait', label: 'Keep it waiting' }]} onchange={setWhen} /></div></header><p class="px-4 py-3 text-[12px] text-muted">{#if scheduling}The next nightly run starts <span class="text-fg">{nextStart ? new Intl.DateTimeFormat(undefined, { weekday: 'short', day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' }).format(new Date(nextStart)) : 'at its configured time'}</span>. NightAgent copies the file now, byte for byte, so later edits to it change nothing.{:else}It stays in its source as a waiting file. Nothing runs it until you schedule it.{#if sources.length && (!origin || origin === 'upload')}{' '}A dropped file waits in {sourceLabel('', sources)}.{/if}{/if}</p></section>

  {#if scheduling}<section class="panel mt-4" aria-labelledby="add-after"><header class="flex flex-wrap items-center gap-3 border-b border-line px-4 py-3"><span class="grid size-5 place-items-center rounded-full bg-ink-700 font-mono text-[11px]">3</span><h3 id="add-after" class="text-[13px] font-semibold">What it waits for</h3><button type="button" role="switch" aria-label="New chain" aria-checked={newChain} disabled={origin === 'history_steps'} class="ml-auto inline-flex min-h-8 items-center gap-2 text-[13px] font-medium text-muted disabled:opacity-60" on:click={toggleNewChain}><span class={`relative h-5 w-[34px] rounded-full border ${newChain ? 'border-accent bg-accent/30' : 'border-line-strong bg-ink-600'}`} aria-hidden="true"><span class={`absolute top-[2px] size-3.5 rounded-full ${newChain ? 'left-[16px] bg-accent' : 'left-[2px] bg-muted'}`}></span></span>New chain</button></header><p class="px-4 pt-3 text-[12px] text-muted">Pick the last step of one chain to run after it, or of several chains to join them. Only a chain's last step can be picked.</p>
    {#if queue.entries.length}<div class="hidden px-4 pb-2 pt-3 tab:block"><ChainGraph label="Choose what the prompt waits for" {nodes} {edges} {lanes} selectable onselect={togglePick} /></div><div class="space-y-2 px-4 pb-3 pt-3 tab:hidden">{#each lastEntries as tail}{@const chain = queue.chains.find((item) => item.id === tail.chain)}{#if chain}<button type="button" disabled={newChain} aria-label={`Run after ${tail.label} ${tail.name}`} aria-pressed={picked.has(tail.id)} class={`flex min-h-14 w-full items-center gap-3 rounded-panel border px-3 py-2.5 text-left ${picked.has(tail.id) && !newChain ? 'border-accent bg-ink-700' : 'border-line bg-ink-800'} disabled:opacity-50`} on:click={() => togglePick(tail.id)}><span class="grid size-5 place-items-center rounded-[5px] bg-ink-600 font-mono text-[11px]">{chain.id}</span><span class="min-w-0 flex-1"><span class="block text-[12px] text-faint">{chain.entries.length} {chain.entries.length === 1 ? 'step' : 'steps'} · last:</span><span class="block truncate font-mono text-[13px]">{tail.label} {tail.name}</span></span><span class="grid size-5 place-items-center rounded-full border border-line-strong">{picked.has(tail.id) && !newChain ? '✓' : ''}</span></button>{/if}{/each}</div>{:else}<p class="px-4 py-5 text-muted">The queue is empty. Turn on New chain to schedule the first prompt.</p>{/if}
    <div class="border-t border-line px-4 py-3"><p class:error class="min-w-0 text-[12.5px]" role="status" aria-label="Schedule result">{summary}</p></div>
  </section>{/if}

  {#if sources.length && scheduling}<section class="panel mt-4" aria-labelledby="add-answer"><header class="flex items-center gap-2 border-b border-line px-4 py-3"><span class="grid size-5 place-items-center rounded-full bg-ink-700 font-mono text-[11px]">4</span><h3 id="add-answer" class="text-[13px] font-semibold">Where the answer goes</h3></header><div class="px-4 py-3 text-[12.5px] text-muted">{#each answers as answer}<p>{answer}</p>{/each}</div></section>{/if}

  <div class="mt-4 flex flex-wrap items-center justify-end gap-2"><button type="button" class="btn-quiet" on:click={oncancel}>Cancel</button><button type="button" class="btn-primary" disabled={busy || !origin || (scheduling && !valid)} on:click={submit}>{busy ? 'Working…' : buttonLabel}</button></div>
  <p class="help mt-3 text-right">The API does the same: <span class="font-mono">POST /api/queue</span> with the file and <span class="font-mono">after</span> or <span class="font-mono">new_chain: true</span>.</p>
</section>
