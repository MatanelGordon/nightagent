<script lang="ts">
  import { tick } from 'svelte';
  import { requestJSON } from '../../../lib/api';
  import { notify, resolve, resolveLoadsOnDestroy } from '../../../lib/notices';
  import {
    addQueueEntry, addressedSource, saveDraft, stepKey, storedSource, QueueClientError, type QueueAddInput, type QueueAddResult, type QueueEntry,
    type QueueState, type WaitingItem
  } from '../../../lib/queue';
  import type { When } from '../../../lib/queue/types';
  import { runImmediately, startProblem } from '../../../lib/runs';
  import { noNextRun, runNowFault, starts, type NextRun } from '../../../lib/runs/hours';
  import { openRun } from '../../../lib/runs/open';
  import type { Source } from '../../../lib/sources';
  import { draftNotices, promptsLabel, type Draft } from '../drafts';
  import { enqueueHistory, historyNeedsName, historyProblem, historyRetryRefs } from '../history/api';
  import {
    answerPlaces, deviceChoice, draftProblem, fieldProblemCodes, historyStepNames, immediateInput, queueInput, sourceProblem,
    type PromptOrigin, type StepSource
  } from './form';
  import PromptFilePicker from './PromptFilePicker.svelte';
  import RerunFiles from './RerunFiles.svelte';
  import { canWait, pickable } from './graph';
  import WhatItWaitsFor from './WhatItWaitsFor.svelte';
  import WhenItRuns from './WhenItRuns.svelte';
  export let queue: QueueState;
  export let sources: Source[] = [];
  export let params: Record<string, string> = {};
  export let initialFile: File | null = null;
  export let initialHistoryContent: string | null = null;
  export let next: NextRun = noNextRun;
  export let activeRun = '';
  export let onrefresh: () => Promise<NextRun> = async () => next;
  export let ondone: (tab?: 'chain' | 'waiting', source?: string) => void = () => undefined;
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
  // asked is what the person asked for last in place of adding it: a draft or a run of its own. What follows a
  // refusal, such as another name for the draft, belongs to it.
  let asked: 'draft' | 'immediate' | '' = '';
  // plan is when NightAgent says the prompt would start where it is placed now.
  let plan: When | undefined;
  let picker: PromptFilePicker;
  let selectedItem: WaitingItem | undefined;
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
  let refreshing = false;
  let initializedFile: File | null = null;
  let inboxOffered = false;
  let retryUsesInbox = false;
  // Where kept copies came from; null until known. Detached means its source was removed, even if its ID was reused.
  let stepSources: Record<string, StepSource> | null = null;
  let stepSourcesFor = '';
  $: routeSignature = JSON.stringify([params, params.name ? sources.map(({ id, builtin }) => [id, builtin]) : []]);
  $: if (routeSignature !== initialized) initializeRoute(params, routeSignature);
  $: if (sources.length && historyRun && historyRun !== stepSourcesFor) void loadStepSources(historyRun);
  $: answers = answerPlaces(origin, source, historySteps, stepSources, sources);
  $: if (initialFile && initialFile !== initializedFile) { initializedFile = initialFile; void chooseUpload(initialFile); }
  $: device = origin === 'upload' ? deviceChoice(name, uploadContent) : null;
  $: entryByID = new Map(queue.entries.map((entry) => [entry.id, entry]));
  $: displayName = origin === 'history_steps' ? promptsLabel(historySteps) : name || file || 'The prompt';
  $: draftReason = origin === 'waiting' ? draftProblem(selectedItem) : '';
  $: fault = runNowFault(next);
  $: rerun = origin === 'history' || origin === 'history_steps';
  $: hasWaitTarget = canWait(queue);
  // What the service answers depends on the chain and the working hours too: when they change, it is asked again.
  $: seen = JSON.stringify([initialized, queue.revision, (queue.steps ?? []).map(stepKey), next.at, next.hours?.open, next.nightly?.code, activeRun]);
  $: askAgain(seen);
  $: if (!hasWaitTarget && !chainChoiceMade && origin !== 'history_steps' && !newChain) {
    newChain = true;
    valid = false;
    if (origin) void validateChoice();
  }
  $: {
    origin; checking; error; newChain; valid; picked; displayName; entryByID;
    summary = choiceSummary();
  }
  // Run now changes something only while the prompt would not start by itself right away: as the service says of
  // it, or, before it could say, while the working hours are closed. A fault rules it out.
  $: outside = !fault && (plan ? plan.code !== 'next' && plan.code !== 'after' || !!plan.at : next.read && !next.hours?.open);
  $: sentence = !origin ? 'Choose a file first.' : plan ? starts(plan, next) : checking ? 'Checking…' : error ? '' : 'Choose first what it waits for.';
  function initializeRoute(route: Record<string, string>, signature: string) {
    initialized = signature;
    source = addressedSource(route.source, sources);
    inboxOffered = false;
    retryUsesInbox = false;
    file = '';
    name = '';
    uploadContent = '';
    historyRun = route.run ?? '';
    historySteps = historyStepNames(route.steps ?? '', route.history === 'history-list');
    editingHistory = initialHistoryContent !== null && historySteps.length === 1;
    historyOriginalContent = initialHistoryContent ?? '';
    historyContent = historyOriginalContent;
    picked = new Set();
    asked = '';
    plan = undefined;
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
      newChain = historySteps.length > 1 || !canWait(queue);
    } else if (route.name) {
      origin = 'waiting';
      file = route.name;
      name = route.name;
      newChain = !canWait(queue);
    } else {
      origin = '';
      newChain = !canWait(queue);
    }
  }

  function clearChoice() {
    checkVersion += 1;
    checking = false;
    origin = '';
    source = '';
    file = '';
    name = '';
    uploadContent = '';
    error = '';
    valid = false;
    plan = undefined;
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

  // A prompt of the chain is named by its label, a step of a run by its file.
  function labelIn(entries: Map<string, QueueEntry>, id: string) { return entries.get(id)?.label ?? id.split('/').at(-1) ?? id; }
  function labelFor(id: string) { return labelIn(entryByID, id); }
  function pickedLabels() { return [...picked].map(labelFor); }

  function choiceSummary() {
    if (!origin) return 'Choose a file first.';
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

  function choice() {
    return {
      origin, run: historyRun, steps: historySteps, edited: editingHistory && historyContent !== historyOriginalContent,
      content: historyContent, name, file, source, uploadContent
    };
  }

  function inputFor(): QueueAddInput | null {
    return queueInput({
      ...choice(), newChain, after: [...picked].filter((id) => entryByID.has(id)),
      afterSteps: (queue.steps ?? []).filter((step) => picked.has(stepKey(step))).map(({ run, step }) => ({ run, step }))
    });
  }

  async function chooseWaiting(item: WaitingItem, pickedSource: string) {
    source = pickedSource;
    file = item.name;
    name = item.name;
    uploadContent = '';
    origin = 'waiting';
    showRename = false;
    error = item.issue ? `This file cannot run: ${item.issue}` : '';
    valid = false;
    if (!item.issue && (newChain || picked.size)) await validateChoice();
  }

  async function chooseUpload(chosen: File | undefined) {
    if (!chosen || busy) return;
    if (!chosen.name.toLowerCase().endsWith('.md')) {
      error = 'Choose a Markdown file whose name ends in .md.';
      valid = false;
      return;
    }
    let content: string;
    try { content = await chosen.text(); }
    catch {
      error = 'The file could not be read. Choose it again.';
      valid = false;
      return;
    }
    if (busy) return;
    source = '';
    file = chosen.name;
    name = chosen.name;
    uploadContent = content;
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

  const queueChanged = (caught: unknown) => caught instanceof QueueClientError && ['queue_changed', 'not_last_step'].includes(caught.code);
  const needsName = (caught: unknown) => caught instanceof QueueClientError && historyNeedsName(caught.code);

  function errorMessage(caught: unknown) {
    if (!(caught instanceof QueueClientError)) return 'The prompt could not be added. Try again or check the Logs page.';
    if (queueChanged(caught)) return 'The chain changed while you were choosing. Picks that are no longer last steps were removed, and NightAgent checks again.';
    if (caught.code === 'name_taken') return 'That name is already in the chain. Choose another name.';
    if (sources.length && (caught.code === 'source_unavailable' || caught.code === 'source_gone')) {
      return sourceProblem(caught.code, origin, source, sources);
    }
    if (caught.status >= 500) return 'The prompt could not be added. Try again or check the Logs page.';
    return caught.message;
  }

  function showActionProblem(caught: unknown, text = '') {
    const message = text || errorMessage(caught);
    if (caught instanceof QueueClientError && fieldProblemCodes.has(caught.code)) {
      error = message;
      showRename = needsName(caught);
      return;
    }
    notify({ tone: 'error', text: message, key: 'add-prompt' });
  }

  function prunePickedToTails() {
    const tails = pickable(queue);
    const next = new Set([...picked].filter((id) => tails.has(id)));
    if (next.size !== picked.size) picked = next;
  }

  // Reads the chain and the working hours again; the props have them afterwards. Who asks for it decides what to
  // check next, so askAgain keeps out meanwhile.
  async function refresh() {
    refreshing = true;
    try {
      const timing = await onrefresh();
      await tick();
      return timing;
    } finally { refreshing = false; }
  }

  // A step that ended meanwhile can no longer be picked.
  function askAgain(_seen: string) {
    prunePickedToTails();
    if (!refreshing) void validateChoice();
  }

  const planOf = (result: QueueAddResult) => (result.entry ?? result.entries?.[0])?.when;

  // NightAgent refuses a prompt that nothing would start. The sentence then says so, and the page reads the
  // working hours again.
  async function refusedAdd(caught: unknown) {
    if (!(caught instanceof QueueClientError && caught.code === 'no_run')) return false;
    plan = { code: 'none' };
    valid = false;
    await refresh();
    return true;
  }

  async function validateChoice(recheck = true): Promise<void> {
    const version = ++checkVersion;
    const input = inputFor();
    if (!input || (!newChain && picked.size === 0)) { valid = false; checking = false; plan = undefined; return; }
    checking = true;
    valid = false;
    error = '';
    try {
      const checked = await addQueueEntry(input, queue, true);
      if (version === checkVersion) { valid = true; plan = planOf(checked); }
    } catch (caught) {
      if (version !== checkVersion || await refusedAdd(caught)) return;
      plan = undefined;
      error = errorMessage(caught);
      showRename = needsName(caught);
      if (recheck && queueChanged(caught)) {
        notify({ tone: 'error', text: error, key: 'add-prompt' });
        await refresh();
        prunePickedToTails();
        error = '';
        await validateChoice(false);
      }
    } finally { if (version === checkVersion) checking = false; }
  }

  async function saveUpload(): Promise<Draft[]> {
    try {
      const saved = await saveDraft(name, uploadContent);
      return [{ name: saved.name, source: '' }];
    } catch (caught) {
      // A refused name comes with a sentence that names the file and says what to do.
      showActionProblem(caught, needsName(caught) ? (caught as QueueClientError).message : 'The draft could not be saved. Try again or check the Logs page.');
      return [];
    }
  }

  function putBackProblem(code: string, message: string, refusedName: string) {
    inboxOffered = !retryUsesInbox && ['source_gone', 'source_unavailable'].includes(code);
    historyRenameNeeded = historyNeedsName(code);
    if (historyRenameNeeded) historyRename = refusedName;
    if (fieldProblemCodes.has(code)) error = message;
    else notify({ tone: 'error', text: message, key: 'add-prompt' });
  }

  async function putBack(): Promise<Draft[]> {
    const { run, steps, edited, content } = choice();
    const refs = historyRetryRefs(steps.map((step) => ({ run, step })), historyRenameNeeded ? historyRename : '', retryUsesInbox ? '' : undefined);
    const items = edited ? refs.map((ref) => ({ ...ref, content })) : refs;
    inboxOffered = false;
    try {
      const result = await enqueueHistory(items, 'fail');
      historyRenameNeeded = false;
      if (!result.failed) return result.items;
      // The ones before it are back already; only the rest may be sent again.
      draftNotices(result.items, sources).forEach(notify);
      historySteps = historySteps.slice(result.failed.index);
      putBackProblem(result.failed.code, `${result.items.length} of ${items.length} put back. ${result.failed.error}`, result.failed.name || result.failed.step);
    } catch (caught) {
      const problem = await historyProblem(caught);
      putBackProblem(problem.code, `Nothing was put back. ${problem.message}`, historyRename || historySteps[0]);
    }
    return [];
  }

  async function keepDraft() {
    if (origin === 'waiting') {
      await picker.refreshSelected();
      await tick();
      if (!pageActive() || draftReason) return;
    }
    const drafts = origin === 'upload' ? await saveUpload() : rerun ? await putBack() : [{ name: file, source }];
    if (!drafts.length) return;
    resolve('add-prompt');
    draftNotices(drafts, sources).forEach(notify);
    ondone('waiting', storedSource(drafts[0].source));
  }

  async function startImmediately() {
    const input = immediateInput(choice());
    if (!input) return;
    try {
      const run = await runImmediately(input);
      resolve('add-prompt');
      openRun(run);
    } catch (caught) {
      const problem = startProblem(caught);
      if (problem.code === 'invalid_prompt') error = problem.text;
      else notify({ tone: 'error', text: problem.text, key: 'add-prompt' });
    }
  }

  // act does one thing at a time: add the prompt, or what the person asked for in its place.
  async function act(what: typeof asked, action: () => Promise<void>) {
    if (!origin || busy) return;
    busy = true;
    asked = what;
    error = '';
    try { await action(); }
    finally { busy = false; }
  }

  async function add() {
    const input = inputFor();
    const label = displayName;
    if (!valid || !input) return;
    try {
      const added = await addQueueEntry(input, queue, false);
      notify({ tone: 'success', text: `${label} ${added.entries && added.entries.length > 1 ? 'were' : 'was'} added. ${starts(planOf(added), next)}`.trim(), key: 'add-prompt' });
      ondone('chain');
    } catch (caught) {
      if (await refusedAdd(caught)) { error = `Nothing was added. ${fault || 'Use Run now instead, keep it as a draft, or choose a weekday in Settings.'}`; return; }
      showActionProblem(caught);
      if (queueChanged(caught)) {
        await refresh();
        prunePickedToTails();
        await validateChoice(false);
      }
    }
  }
</script>

<section class="mt-5 min-w-0" aria-labelledby="add-heading">
  <div class="flex flex-wrap items-start gap-3">
    <div class="min-w-0 flex-1">
      <h2 id="add-heading" class="font-display text-[20px] font-bold tracking-tight">{rerun ? 'Run again' : 'Add a prompt'}</h2>
      {#if rerun}<p class="mt-1 max-w-[70ch] text-[13px] text-muted">The kept prompt goes back into the chain.</p>{/if}
    </div>
    <button type="button" class="btn-quiet" on:click={oncancel}>Close</button>
  </div>
  {#if error}<p class="mt-4 rounded-panel border border-bad/40 bg-bad/10 px-4 py-3 text-bad" role="alert">{error}</p>{/if}
  {#if inboxOffered && asked === 'draft'}<button type="button" class="btn mt-3" disabled={busy} on:click={() => { retryUsesInbox = true; void act('draft', keepDraft); }}>Put it in the inbox instead</button>{/if}
  <fieldset disabled={busy} class="min-w-0">
  {#if historyRenameNeeded && asked === 'draft'}
    <label class="mt-3 block max-w-sm"><span class="label">Use another name</span><input class="input mt-1 font-mono" bind:value={historyRename} on:input={() => error = ''}></label>
  {:else if showRename}<label class="mt-3 block max-w-sm"><span class="label">Use another name</span><input class="input mt-1 font-mono" bind:value={name} on:input={() => { error = ''; valid = false; void validateChoice(); }}></label>{/if}

  {#if rerun}
    <RerunFiles run={historyRun} steps={historySteps} editable={editingHistory} editContent={historyContent} {sources} {stepSources} onedit={(content) => { historyContent = content; valid = false; if (newChain || picked.size) void validateChoice(); }} />
  {:else}
    <PromptFilePicker
      bind:this={picker} {sources} {device}
      selectedSource={origin === 'waiting' ? source : ''} selectedFile={origin === 'waiting' ? file : ''}
      bind:selectedItem
      onwaiting={chooseWaiting} onupload={chooseUpload} onclear={clearChoice}
    />
  {/if}

  <WhatItWaitsFor {queue} {next} {newChain} fixed={origin === 'history_steps'} {picked} displayName={origin ? displayName : ''} {summary} ontogglechain={toggleNewChain} onpick={togglePick} />

  <WhenItRuns
    {sentence} ready={!!origin} {outside} noHours={plan?.code === 'none' && !fault}
    runNowHint={activeRun ? `Starts as soon as run ${activeRun} finishes.` : 'Starts now, as a run of its own.'}
    {draftReason} draftPlace={origin === 'upload' || retryUsesInbox ? 'It is kept in the Inbox.' : rerun ? 'It goes back to where it came from.' : ''}
    onrun={() => act('immediate', startImmediately)} ondraft={() => act('draft', keepDraft)}
  />

  {#if sources.length}<section class="panel mt-4" aria-labelledby="add-answer"><header class="flex items-center gap-2 border-b border-line px-4 py-3"><span class="grid size-5 place-items-center rounded-full bg-ink-700 font-mono text-[11px]">4</span><h3 id="add-answer" class="text-[13px] font-semibold">Where the answer goes</h3></header><div class="px-4 py-3 text-[12.5px] text-muted">{#each answers as answer}<p>{answer}</p>{/each}</div></section>{/if}

  </fieldset>

  <div class="mt-4 flex flex-wrap items-center justify-end gap-2 max-tab:[&_button]:min-h-11"><button type="button" class="btn-quiet" on:click={oncancel}>Cancel</button><button type="button" class="btn-primary" disabled={busy || !origin || !valid} on:click={() => act('', add)}>{busy ? 'Working…' : 'Add prompt'}</button></div>
</section>
