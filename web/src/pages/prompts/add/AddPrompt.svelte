<script lang="ts">
  import { tick } from 'svelte';
  import { APIError, requestJSON } from '../../../lib/api';
  import { notify, resolve, resolveLoadsOnDestroy } from '../../../lib/notices';
  import {
    addQueueEntry, storedSource, QueueClientError, type QueueAddInput, type QueueEntry,
    type QueueState, type SourceBlock, type WaitingItem, type WaitingList
  } from '../../../lib/queue';
  import { runImmediately, startProblem } from '../../../lib/runs';
  import type { Source } from '../../../lib/sources';
  import { enqueueHistory, historyNeedsName, historyProblem, historyRetryRefs, type HistoryRef } from '../history/api';
  import {
    answerPlaces, fieldProblemCodes, historyStepNames, immediateInput, queueInput, sourceProblem,
    type PromptOrigin, type RunChoice, type StepSource
  } from './form';
  import PromptFilePicker from './PromptFilePicker.svelte';
  import RerunFiles from './RerunFiles.svelte';
  import WhatItWaitsFor from './WhatItWaitsFor.svelte';
  import WhenItRuns from './WhenItRuns.svelte';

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
  export let timezone = '';
  export let activeRun = '';
  export let statusRead = true;
  export let onrefresh: () => Promise<void> = async () => undefined;
  export let ondone: (tab?: 'queue' | 'waiting', source?: string) => void = () => undefined;
  export let oncancel: () => void = () => undefined;
  const pageActive = resolveLoadsOnDestroy('add-prompt-sources');

  let initialized = '';
  let source = '';
  let file = '';
  let name = '';
  let uploadContent = '';
  let origin: PromptOrigin = '';
  let historyRun = '';
  let historySteps: string[] = [];
  let editingHistory = false;
  let historyOriginalContent = '';
  let historyContent = '';
  let when: RunChoice = 'schedule';
  let newChain = false;
  let chainChoiceMade = false;
  let picked = new Set<string>();
  let checking = false;
  let valid = false;
  let busy = false;
  let error = '';
  let summary = '';
  let showRename = false;
  let historyRename = '';
  let historyRenameNeeded = false;
  let checkVersion = 0;
  let initializedFile: File | null = null;
  let pickedSource = waitingSource;
  let shareOffered = false;
  // stepSources: where the kept copies of a run came from; null until known. A detached one came from a source
  // that was removed since, also when another one has its ID now.
  let stepSources: Record<string, StepSource> | null = null;
  let stepSourcesFor = '';

  $: routeSignature = JSON.stringify(params);
  $: if (routeSignature !== initialized) initializeRoute(params, routeSignature);
  $: if (waitingSource !== pickedSource) changeSource(waitingSource);
  $: if (sources.length && historyRun && historyRun !== stepSourcesFor) void loadStepSources(historyRun);
  $: answers = answerPlaces(origin, source, historySteps, stepSources, sources);
  $: if (initialFile && initialFile !== initializedFile) { initializedFile = initialFile; void chooseUpload(initialFile); }
  $: entryByID = new Map(queue.entries.map((entry) => [entry.id, entry]));
  $: displayName = origin === 'history_steps' ? `${historySteps.length} kept prompts` : name || file || 'The prompt';
  $: scheduling = when === 'schedule';
  $: rerun = origin === 'history' || origin === 'history_steps';
  $: hasWaitTarget = queue.entries.some((entry) => entry.last);
  const buttonLabel = 'Schedule';
  $: if (!hasWaitTarget && !chainChoiceMade && origin !== 'history_steps' && !newChain) {
    newChain = true;
    valid = false;
    if (origin && scheduling) void validateChoice();
  }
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
    when = route.run && historySteps.length && statusRead && !nextStart ? 'immediate' : 'schedule';
    chainChoiceMade = false;
    error = '';
    valid = false;
    showRename = false;
    historyRename = '';
    historyRenameNeeded = false;
    if (route.run && historySteps.length) {
      origin = historySteps.length > 1 ? 'history_steps' : 'history';
      file = historySteps[0];
      name = historySteps[0];
      newChain = historySteps.length > 1 || !queue.entries.some((entry) => entry.last);
    } else if (route.name) {
      origin = 'waiting';
      file = route.name;
      name = route.name;
      newChain = !queue.entries.some((entry) => entry.last);
    } else {
      origin = '';
      newChain = !queue.entries.some((entry) => entry.last);
    }
    if (origin && newChain && when === 'schedule') void tick().then(() => validateChoice());
  }

  // A file belongs to the source it was picked in: another source can hold another file of the same name.
  function changeSource(next: string) {
    pickedSource = next;
    if (origin !== 'waiting') return;
    checkVersion += 1;
    checking = false;
    origin = '';
    source = '';
    file = '';
    name = '';
    error = '';
    valid = false;
    showRename = false;
  }

  async function loadStepSources(run: string) {
    stepSourcesFor = run;
    stepSources = null;
    try {
      const found = await requestJSON<{ steps?: { name: string; source?: string; detached?: boolean }[] }>(`runs/${encodeURIComponent(run)}`);
      if (!pageActive() || run !== stepSourcesFor) return;
      stepSources = Object.fromEntries((found.steps ?? []).map((step) => [step.name, { id: storedSource(step.source), detached: !!step.detached }]));
      resolve('load:add-prompt-sources');
    } catch {
      if (pageActive() && run === stepSourcesFor) notify({ tone: 'error', text: 'The prompt sources could not be read. Try again.', key: 'load:add-prompt-sources' });
    }
  }

  function labelIn(entries: Map<string, QueueEntry>, id: string) { return entries.get(id)?.label ?? id; }
  function labelFor(id: string) { return labelIn(entryByID, id); }
  function pickedLabels() { return [...picked].map(labelFor); }

  function choiceSummary() {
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
    return queueInput({
      origin, run: historyRun, steps: historySteps, edited: editingHistory && historyContent !== historyOriginalContent,
      content: historyContent, name, file, source, uploadContent, uploadAsContent, newChain, after: [...picked]
    });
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
    chainChoiceMade = true;
    newChain = !newChain;
    valid = false;
    void validateChoice();
  }

  function setWhen(next: RunChoice) {
    when = next;
    error = '';
    valid = next !== 'schedule';
    if (next === 'schedule') void validateChoice();
  }

  function errorMessage(caught: unknown) {
    if (!(caught instanceof QueueClientError)) return 'The prompt could not be scheduled. Try again or check the Logs page.';
    if (caught.code === 'queue_changed' || caught.code === 'not_last_step') return 'The queue changed while you were choosing. Selections that are no longer last steps were removed while NightAgent redraws and checks again.';
    if (caught.code === 'name_taken') return 'That name is already in the queue. Choose another name.';
    if (sources.length && (caught.code === 'source_unavailable' || caught.code === 'source_gone')) {
      return sourceProblem(caught.code, origin, source, sources);
    }
    if (caught.status >= 500) return 'The prompt could not be scheduled. Try again or check the Logs page.';
    return caught.message;
  }

  function showActionProblem(caught: unknown, text = '') {
    const message = text || errorMessage(caught);
    if (caught instanceof QueueClientError && fieldProblemCodes.has(caught.code)) {
      error = message;
      showRename = caught.code === 'name_taken';
      return;
    }
    notify({ tone: 'error', text: message, key: 'add-prompt' });
  }

  function prunePickedToTails() {
    const tails = new Set(queue.entries.filter((entry) => entry.last).map((entry) => entry.id));
    const next = new Set([...picked].filter((id) => tails.has(id)));
    if (next.size !== picked.size) picked = next;
  }

  async function validateChoice(recheck = true, submitAction = false): Promise<boolean> {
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
      const fieldProblem = caught instanceof QueueClientError && fieldProblemCodes.has(caught.code);
      if (submitAction && !fieldProblem) {
        error = '';
        showRename = false;
        showActionProblem(caught);
      } else {
        error = errorMessage(caught);
        showRename = caught instanceof QueueClientError && caught.code === 'name_taken';
      }
      if (recheck && caught instanceof QueueClientError && (caught.code === 'queue_changed' || caught.code === 'not_last_step')) {
        notify({ tone: 'error', text: error, key: 'add-prompt' });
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
      } else showActionProblem(caught, 'The waiting file could not be saved. Try again or check the Logs page.');
      return false;
    }
  }

  async function keepWaiting(inShare = false): Promise<boolean> {
    if (origin === 'upload') {
      if (!await saveUpload()) return false;
      ondone('waiting', '');
      return true;
    }
    if (origin === 'history' || origin === 'history_steps') {
      const refs: HistoryRef[] = historySteps.map((step) => ({ run: historyRun, step }));
      const items = historyRetryRefs(refs, historyRenameNeeded ? historyRename : '', inShare ? '' : undefined);
      shareOffered = false;
      try {
        const result = await enqueueHistory(items, 'fail');
        if (result?.failed) {
          // The ones before it are back already; only the rest may be sent again.
          historySteps = historySteps.slice(result.failed.index);
          shareOffered = !inShare && canUseShare(result.failed.code);
          const message = `${result.items.length} of ${items.length} put back. ${result.failed.error}`;
          historyRenameNeeded = historyNeedsName(result.failed.code);
          if (historyRenameNeeded) historyRename = result.failed.name || result.failed.step;
          if (fieldProblemCodes.has(result.failed.code)) error = message;
          else notify({ tone: 'error', text: message, key: 'add-prompt' });
          return false;
        }
        historyRenameNeeded = false;
        ondone('waiting', storedSource(result?.items?.[0]?.source));
        return true;
      } catch (caught) {
        const problem = await historyProblem(caught);
        shareOffered = !inShare && canUseShare(problem.code);
        historyRenameNeeded = historyNeedsName(problem.code);
        if (historyRenameNeeded && !historyRename) historyRename = historySteps[0] ?? '';
        const message = `Nothing was put back. ${problem.message}`;
        if (fieldProblemCodes.has(problem.code)) error = message;
        else notify({ tone: 'error', text: message, key: 'add-prompt' });
        return false;
      }
    }
    ondone('waiting', source);
    return true;
  }

  const canUseShare = (code: string) => ['source_gone', 'source_unavailable'].includes(code);

  async function putInShare() {
    busy = true;
    error = '';
    try { if (await keepWaiting(true)) resolve('add-prompt'); } finally { busy = false; }
  }

  async function startRerun() {
    const input = immediateInput({
      origin, run: historyRun, steps: historySteps,
      edited: editingHistory && historyContent !== historyOriginalContent, content: historyContent
    });
    if (!input) return;
    try {
      const run = await runImmediately(input);
      resolve('add-prompt');
      if (run.behind) notify({ tone: 'info', text: `This run starts after ${run.behind} finishes.`, key: `run-behind:${run.id}` });
      location.hash = `#run/${encodeURIComponent(run.id)}`;
    } catch (caught) {
      const problem = startProblem(caught);
      if (problem.code === 'invalid_prompt') error = problem.text;
      else notify({ tone: 'error', text: problem.text, key: 'add-prompt' });
    }
  }

  async function submit() {
    if (!origin || busy) return;
    busy = true;
    error = '';
    try {
      if (when === 'immediate') { await startRerun(); return; }
      if (when === 'wait') { if (await keepWaiting()) resolve('add-prompt'); return; }
      if (!await validateChoice(false, true)) return;
      if (origin === 'upload' && !await saveUpload()) return;
      if (!await validateChoice(false, true)) return;
      const input = inputFor();
      if (!input) return;
      await addQueueEntry(input, queue, false);
      await onrefresh();
      resolve('add-prompt');
      ondone('queue');
    } catch (caught) {
      showActionProblem(caught);
      if (caught instanceof QueueClientError && (caught.code === 'queue_changed' || caught.code === 'not_last_step')) {
        await onrefresh();
        await tick();
        prunePickedToTails();
        await validateChoice(false);
      }
    } finally { busy = false; }
  }
</script>

<section class="mt-5 min-w-0" aria-labelledby="add-heading">
  <div class="flex flex-wrap items-start gap-3">
    <div class="min-w-0 flex-1">
      <h2 id="add-heading" class="font-display text-[20px] font-bold tracking-tight">{rerun ? 'Run again' : 'Add a prompt'}</h2>
      <p class="mt-1 max-w-[70ch] text-[13px] text-muted">{rerun ? 'Choose when the kept prompt runs.' : 'A waiting file runs after you schedule it.'}</p>
    </div>
    <button type="button" class="btn-quiet" on:click={oncancel}>Close</button>
  </div>
  {#if error}<p class="mt-4 rounded-panel border border-bad/40 bg-bad/10 px-4 py-3 text-bad" role="alert">{error}</p>{/if}
  {#if shareOffered}<button type="button" class="btn mt-3" disabled={busy} on:click={putInShare}>Put it in the share instead</button>{/if}
  {#if historyRenameNeeded && when === 'wait'}
    <label class="mt-3 block max-w-sm"><span class="label">Use another name</span><input class="input mt-1 font-mono" bind:value={historyRename} on:input={() => error = ''}></label>
  {:else if showRename}<label class="mt-3 block max-w-sm"><span class="label">Use another name</span><input class="input mt-1 font-mono" bind:value={name} on:input={() => { showRename = false; error = ''; valid = false; if (scheduling) void validateChoice(); }}></label>{/if}

  {#if rerun}
    <RerunFiles run={historyRun} steps={historySteps} editable={editingHistory} editContent={historyContent} {sources} {stepSources} onedit={(content) => { historyContent = content; valid = false; if (newChain || picked.size) void validateChoice(); }} />
  {:else}
    <PromptFilePicker
      {waiting} {sources} {waitingSource} {block} {waitingLoading} {waitingError} {waitingCode}
      selectedSource={origin === 'waiting' ? source : ''} selectedFile={origin === 'waiting' ? file : ''}
      onwaiting={chooseWaiting} onupload={chooseUpload} {onpicksource} {onrefreshsource}
    />
  {/if}

  <WhenItRuns {rerun} value={when} {nextStart} {timezone} {activeRun} {statusRead} waitExplanation={origin === 'upload' && sources.length ? 'A dropped file waits in Share.' : ''} onchange={setWhen} />

  {#if scheduling}<WhatItWaitsFor {queue} {newChain} fixed={origin === 'history_steps'} {picked} displayName={origin ? displayName : ''} {summary} ontogglechain={toggleNewChain} onpick={togglePick} />{/if}

  {#if sources.length && when !== 'wait'}<section class="panel mt-4" aria-labelledby="add-answer"><header class="flex items-center gap-2 border-b border-line px-4 py-3"><span class="grid size-5 place-items-center rounded-full bg-ink-700 font-mono text-[11px]">{scheduling ? 4 : 3}</span><h3 id="add-answer" class="text-[13px] font-semibold">Where the answer goes</h3></header><div class="px-4 py-3 text-[12.5px] text-muted">{#each answers as answer}<p>{answer}</p>{/each}</div></section>{/if}

  <div class="mt-4 flex flex-wrap items-center justify-end gap-2"><button type="button" class="btn-quiet" on:click={oncancel}>Cancel</button><button type="button" class="btn-primary" disabled={busy || !origin || (scheduling && !valid)} on:click={submit}>{busy ? 'Working…' : buttonLabel}</button></div>
</section>
