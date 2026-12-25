<script lang="ts">
  import { tick } from 'svelte';
  import { requestJSON } from '../../../lib/api';
  import { notify, resolve, resolveLoadsOnDestroy } from '../../../lib/notices';
  import {
    addQueueEntry, addressedSource, saveDraft, storedSource, QueueClientError, type QueueAddInput, type QueueEntry,
    type QueueState, type WaitingItem
  } from '../../../lib/queue';
  import { runImmediately, startProblem } from '../../../lib/runs';
  import { hasNextRun, noNextRun, noRunReason, noRunScheduled, runNowFault, unreadRun, willRun, type NextRun } from '../../../lib/runs/nightly';
  import { openRun } from '../../../lib/runs/open';
  import type { Source } from '../../../lib/sources';
  import { chooseRunTiming } from '../../run/presentation';
  import { draftNotices, promptsLabel, type Draft } from '../drafts';
  import { enqueueHistory, historyNeedsName, historyProblem, historyRetryRefs } from '../history/api';
  import {
    answerPlaces, deviceChoice, draftProblem, fieldProblemCodes, historyStepNames, immediateInput, queueInput, runChoice, sourceProblem,
    type PromptOrigin, type RunChoice, type StepSource
  } from './form';
  import PromptFilePicker from './PromptFilePicker.svelte';
  import RerunFiles from './RerunFiles.svelte';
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
  export let ondone: (tab?: 'queue' | 'waiting', source?: string) => void = () => undefined;
  export let oncancel: () => void = () => undefined;
  const pageActive = resolveLoadsOnDestroy('add-prompt-sources');
  const submitLabels: Record<RunChoice | '', string> = {
    immediate: 'Run now', schedule: 'Schedule', draft: 'Keep as a draft', '': chooseRunTiming
  };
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
  // chosen is what the person picked; when is the choice that counts now.
  let chosen: RunChoice | '' = '';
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
  $: draftReason = origin === 'waiting' ? draftProblem(selectedItem, next) : '';
  $: when = runChoice(chosen, next, !!draftReason);
  $: scheduling = when === 'schedule';
  $: rerun = origin === 'history' || origin === 'history_steps';
  $: hasWaitTarget = queue.entries.some((entry) => entry.last);
  $: if (scheduling && initialized) void validateChoice();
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
    chosen = '';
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

  function choice() {
    return {
      origin, run: historyRun, steps: historySteps, edited: editingHistory && historyContent !== historyOriginalContent,
      content: historyContent, name, file, source, uploadContent
    };
  }

  function inputFor(): QueueAddInput | null {
    return queueInput({ ...choice(), newChain, after: [...picked] });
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

  function setWhen(choice: RunChoice) {
    chosen = choice;
    error = '';
  }

  const queueChanged = (caught: unknown) => caught instanceof QueueClientError && ['queue_changed', 'not_last_step'].includes(caught.code);
  const needsName = (caught: unknown) => caught instanceof QueueClientError && historyNeedsName(caught.code);

  function errorMessage(caught: unknown) {
    if (!(caught instanceof QueueClientError)) return 'The prompt could not be scheduled. Try again or check the Logs page.';
    if (queueChanged(caught)) return 'The queue changed while you were choosing. Selections that are no longer last steps were removed while NightAgent redraws and checks again.';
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
      showRename = needsName(caught);
      return;
    }
    notify({ tone: 'error', text: message, key: 'add-prompt' });
  }

  function prunePickedToTails() {
    const tails = new Set(queue.entries.filter((entry) => entry.last).map((entry) => entry.id));
    const next = new Set([...picked].filter((id) => tails.has(id)));
    if (next.size !== picked.size) picked = next;
  }

  // Reads the queue and the next run again; the props have them afterwards.
  async function refresh() {
    const timing = await onrefresh();
    await tick();
    return timing;
  }

  async function refusedSchedule(caught: unknown) {
    if (!(caught instanceof QueueClientError && caught.code === 'no_run')) return false;
    const version = checkVersion;
    const timing = await refresh();
    if (!pageActive() || version !== checkVersion) return true;
    // A refusal still rules out scheduling if the status reports a next run.
    if (timing.read) next = timing;
    if (hasNextRun(next)) next = { ...next, at: '', nightly: { ok: false } };
    const advice = runNowFault(next) || (draftReason ? 'Choose Run now or open the schedule.' : 'Choose Run now or Keep it as a draft.');
    error = `Nothing was scheduled. ${advice}`;
    return true;
  }

  async function validateChoice(recheck = true): Promise<void> {
    const input = inputFor();
    if (!scheduling || !input || (!newChain && picked.size === 0)) { valid = false; return; }
    const version = ++checkVersion;
    checking = true;
    valid = false;
    error = '';
    try {
      await addQueueEntry(input, queue, true);
      if (version === checkVersion) valid = true;
    } catch (caught) {
      if (version !== checkVersion || await refusedSchedule(caught)) return;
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
      if (!pageActive() || when !== 'draft') return;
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

  async function submit() {
    if (!origin || !when || busy) return;
    busy = true;
    error = '';
    try {
      if (when === 'immediate') { await startImmediately(); return; }
      if (when === 'draft') { await keepDraft(); return; }
      const input = inputFor();
      const label = displayName;
      if (!valid || !input) return;
      const timing = await refresh();
      if (!pageActive()) return;
      if (!timing.read) { error = `Nothing was scheduled. ${unreadRun} Try again.`; return; }
      if (!hasNextRun(timing)) { error = `Nothing was scheduled. ${noRunReason(timing)} ${chooseRunTiming}.`; return; }
      await addQueueEntry(input, queue, false);
      const updated = await refresh();
      notify({ tone: 'success', text: updated.read ? `${label}: ${willRun(updated) || noRunScheduled}.` : `${label} was queued. ${unreadRun}`, key: 'add-prompt' });
      ondone('queue');
    } catch (caught) {
      if (await refusedSchedule(caught)) return;
      showActionProblem(caught);
      if (queueChanged(caught)) {
        await refresh();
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
      {#if rerun}<p class="mt-1 max-w-[70ch] text-[13px] text-muted">Choose when the kept prompt runs.</p>{/if}
    </div>
    <button type="button" class="btn-quiet" on:click={oncancel}>Close</button>
  </div>
  {#if error}<p class="mt-4 rounded-panel border border-bad/40 bg-bad/10 px-4 py-3 text-bad" role="alert">{error}</p>{/if}
  {#if inboxOffered && when === 'draft'}<button type="button" class="btn mt-3" disabled={busy} on:click={() => { retryUsesInbox = true; void submit(); }}>Put it in the inbox instead</button>{/if}
  <fieldset disabled={busy} class="min-w-0">
  {#if historyRenameNeeded && when === 'draft'}
    <label class="mt-3 block max-w-sm"><span class="label">Use another name</span><input class="input mt-1 font-mono" bind:value={historyRename} on:input={() => error = ''}></label>
  {:else if showRename}<label class="mt-3 block max-w-sm"><span class="label">Use another name</span><input class="input mt-1 font-mono" bind:value={name} on:input={() => { error = ''; valid = false; if (scheduling) void validateChoice(); }}></label>{/if}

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

  <WhenItRuns value={when} {next} {activeRun} {draftReason} draftPlace={origin === 'upload' || retryUsesInbox ? 'It is kept in the Inbox.' : rerun ? 'It goes back to where it came from.' : ''} onchange={setWhen} />

  {#if scheduling}<WhatItWaitsFor {queue} {newChain} fixed={origin === 'history_steps'} {picked} displayName={origin ? displayName : ''} {summary} ontogglechain={toggleNewChain} onpick={togglePick} />{/if}

  {#if sources.length && when !== 'draft'}<section class="panel mt-4" aria-labelledby="add-answer"><header class="flex items-center gap-2 border-b border-line px-4 py-3"><span class="grid size-5 place-items-center rounded-full bg-ink-700 font-mono text-[11px]">{scheduling ? 4 : 3}</span><h3 id="add-answer" class="text-[13px] font-semibold">Where the answer goes</h3></header><div class="px-4 py-3 text-[12.5px] text-muted">{#each answers as answer}<p>{answer}</p>{/each}</div></section>{/if}

  </fieldset>

  <div class="mt-4 flex flex-wrap items-center justify-end gap-2"><button type="button" class="btn-quiet" on:click={oncancel}>Cancel</button><button type="button" class="btn-primary" disabled={busy || !origin || !when || (scheduling && !valid)} on:click={submit}>{busy ? 'Working…' : submitLabels[when]}</button></div>
</section>
