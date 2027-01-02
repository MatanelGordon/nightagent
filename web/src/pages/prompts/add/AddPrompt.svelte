<script lang="ts">
  import { onDestroy, tick } from 'svelte';
  import Dialog from '../../../lib/ui/Dialog.svelte';
  import { requestJSON } from '../../../lib/api';
  import { notify, resolve, resolveLoadsOnDestroy } from '../../../lib/notices';
  import {
    addQueueEntry, addressedSource, readPrompt, saveDraft, stepKey, storedSource, QueueClientError, type ProjectChoice, type QueueAddInput,
    type QueueAddResult, type QueueEntry, type QueueState, type WaitingItem
  } from '../../../lib/queue';
  import type { When } from '../../../lib/queue/types';
  import { runImmediately, startProblem } from '../../../lib/runs';
  import { noNextRun, runNowFault, starts, type NextRun } from '../../../lib/runs/hours';
  import { openRun } from '../../../lib/runs/open';
  import type { Source } from '../../../lib/sources';
  import { draftNotices, promptsLabel, type Draft } from '../drafts';
  import { enqueueHistory, historyNeedsName, historyProblem, historyRetryRefs, type HistoryDetail } from '../../runs/prompts/api';
  import type { Project } from '../../projects/api';
  import { worksIn } from '../project/choice';
  import ProjectPicker from '../project/ProjectPicker.svelte';
  import {
    answerPlaces, deviceChoice, draftProblem, fieldProblemCodes, historyStepNames, immediateInput, knownText, namesOutputDir, ownProject,
    queueInput, sourceProblem, type PromptOrigin, type StepSource
  } from './form';
  import PromptFilePicker from './PromptFilePicker.svelte';
  import RerunFiles from './RerunFiles.svelte';
  import { canWait, lineGoesOn, pickable } from './graph';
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
  const choosePromptFirst = 'Choose a prompt first.';
  const nameTaken = 'That name is already in the queue. Choose another name.';
  // missing says what no prompt is chosen for: nothing was picked, or what was written lacks its name or its text.
  let missing = choosePromptFirst;
  const pageActive = resolveLoadsOnDestroy('add-prompt-sources');
  let initialized = '';
  let source = '';
  let file = '';
  let name = '';
  let uploadContent = '';
  // What was written stays while another source is looked at or a file is dropped.
  let writtenName = '';
  let writtenContent = '';
  let origin: PromptOrigin = '';
  let historyRun = '';
  let historySteps: string[] = [];
  let editingHistory = false;
  let historyOriginalContent = '';
  let historyContent = '';
  let timing: 'draft' | 'immediate' | '' = '';
  // plan is when NightAgent says the prompt would start where it is placed now.
  let plan: When | undefined;
  // warnings: what NightAgent said of the project with the plan.
  let warnings: string[] = [];
  // projectChoice is sent beside the text and not written into it. Nothing chosen: the text decides.
  let projectChoice: ProjectChoice | undefined;
  let project: Project | undefined;
  let projectPicker: ProjectPicker;
  // The text of the waiting file once it is read, and for which file; what the kept prompts of an old run say.
  let waitingText: string | undefined;
  let waitingTextFor = '';
  let details: Record<string, HistoryDetail> = {};
  let picker: PromptFilePicker;
  let selectedItem: WaitingItem | undefined;
  // What the prompt waits for. With nothing picked it waits for nothing and runs on its own.
  let picked = new Set<string>();
  // The prompt runs only if what it waits for succeeded. The switch shows what will be stored: NightAgent's answer
  // to the check (the prompt's own front matter, or the step of an old run, can say so), and once the person turns
  // it, what they chose. Only a chosen value is sent. Without a pick the choice is taken back.
  let requiresChosen: boolean | undefined;
  let requiresStored = false;
  $: if (picked.size === 0 && requiresChosen !== undefined) requiresChosen = undefined;
  $: requiresSuccess = picked.size > 0 && (requiresChosen ?? requiresStored);
  let checking = false;
  let valid = false;
  let busy = false;
  let leaving = false;
  let pendingLeave: (() => void) | null = null;
  let error = '';
  let fileError = '';
  let summary = '';
  let showRename = false;
  let historyRename = '';
  let historyRenameNeeded = false;
  let checkVersion = 0;
  let checkTimer: ReturnType<typeof setTimeout> | undefined;
  // Text was typed that the service has not answered for yet.
  let unchecked = false;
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
  $: waitingKey = origin === 'waiting' ? `${source}\n${file}` : '';
  $: if (waitingKey !== waitingTextFor) void loadWaitingText(waitingKey);
  $: texts = {
    text: origin === 'write' ? writtenContent : uploadContent, waiting: waitingText,
    detail: origin === 'history' ? details[historySteps[0]] : undefined,
    edited: editingHistory && historyContent !== historyOriginalContent ? historyContent : null
  };
  $: own = ownProject(origin, texts);
  $: outputDir = namesOutputDir(knownText(origin, texts));
  $: takesTurns = !!project || !!worksIn(projectChoice, own);
  $: answers = answerPlaces(origin, source, historySteps, stepSources, sources);
  $: if (initialFile && initialFile !== initializedFile) { initializedFile = initialFile; void chooseUpload(initialFile); }
  $: device = origin === 'upload' ? deviceChoice(name, uploadContent) : null;
  $: entryByID = new Map(queue.entries.map((entry) => [entry.id, entry]));
  $: displayName = origin === 'history_steps' ? promptsLabel(historySteps) : name || file || 'The prompt';
  $: draftReason = origin === 'waiting' ? draftProblem(selectedItem) : '';
  $: fault = runNowFault(next);
  $: rerun = origin === 'history' || origin === 'history_steps';
  // The prompts of a run that run again together keep the links between them, so nothing else can be picked.
  $: fixed = origin === 'history_steps';
  // What the service answers depends on the chain and the working hours too: when they change, it is asked again.
  $: seen = JSON.stringify([initialized, queue.revision, (queue.steps ?? []).map(stepKey), next.at, next.hours?.open, next.nightly?.code, activeRun]);
  $: askAgain(seen);
  $: {
    origin; missing; checking; error; valid; picked; displayName; entryByID; queue; requiresSuccess;
    summary = choiceSummary();
  }
  // Run now changes something only while the prompt would not start by itself right away: as the service says of
  // it, or, before it could say, while the working hours are closed. A fault rules it out.
  $: outside = !fault && !next.hours?.open && (plan ? plan.code === 'none' || plan.code === 'hours' || plan.code === 'after' && !!plan.at || plan.code === 'blocked' && next.read : next.read);
  $: if (timing === 'immediate' && !outside && !checking) timing = '';
  $: footerLabel = timing === 'draft' ? 'Save draft' : timing === 'immediate' || plan?.code === 'next' && !plan.behind ? 'Run now' : 'Add to queue';
  $: canSubmit = !!origin && (timing === 'draft' ? !draftReason : timing === 'immediate' ? outside : valid);
  $: draftPlace = [
    origin === 'upload' || origin === 'write' || retryUsesInbox ? 'It is kept in Drafts.' : rerun ? 'It goes back to where it came from.' : '',
    projectChoice && timing === 'draft' ? 'The project chosen here is not kept.' : ''
  ].filter(Boolean).join(' ');
  $: sentence = !origin ? missing : checking ? 'Checking…' : plan ? starts(plan, next) : error === nameTaken ? error : error ? '' : 'Checking…';
  function initializeRoute(route: Record<string, string>, signature: string) {
    initialized = signature;
    leaving = false;
    missing = choosePromptFirst;
    source = addressedSource(route.source, sources);
    inboxOffered = false;
    retryUsesInbox = false;
    file = '';
    name = '';
    uploadContent = '';
    writtenName = '';
    writtenContent = '';
    historyRun = route.run ?? '';
    historySteps = historyStepNames(route.steps ?? '', route.history === 'history-list');
    editingHistory = initialHistoryContent !== null && historySteps.length === 1;
    historyOriginalContent = initialHistoryContent ?? '';
    historyContent = historyOriginalContent;
    picked = new Set();
    timing = '';
    plan = undefined;
    warnings = [];
    projectChoice = undefined;
    error = '';
    fileError = '';
    valid = false;
    showRename = false;
    historyRename = '';
    historyRenameNeeded = false;
    if (route.run && historySteps.length) {
      origin = historySteps.length > 1 ? 'history_steps' : 'history';
      file = historySteps[0];
      name = historySteps[0];
    } else if (route.name) {
      origin = 'waiting';
      file = route.name;
      name = route.name;
    } else {
      origin = '';
    }
  }

  function clearChoice() {
    origin = '';
    missing = choosePromptFirst;
    timing = '';
    source = '';
    file = '';
    name = '';
    uploadContent = '';
    projectChoice = undefined;
    error = '';
    fileError = '';
    showRename = false;
    void validateChoice();
  }

  // Only what the person did counts, not what the address chose.
  const choseFile = () => origin === 'upload' || origin === 'waiting' && (file !== params.name || source !== addressedSource(params.source, sources));
  export const isDirty = () => !leaving && (
    !!writtenName || !!writtenContent || choseFile() || !!origin && name !== file || historyContent !== historyOriginalContent || picked.size > 0 || !!projectChoice
  );

  export function requestLeave(action: () => void) {
    if (busy && !leaving) return;
    if (!isDirty()) { action(); return; }
    if (!pendingLeave) pendingLeave = action;
  }

  function cancel() { requestLeave(oncancel); }
  function discard() {
    const action = pendingLeave;
    pendingLeave = null;
    leaving = true;
    action?.();
  }
  function beforeUnload(event: BeforeUnloadEvent) { if (isDirty()) event.preventDefault(); }
  function keydown(event: KeyboardEvent) {
    if (event.key === 'Escape' && !event.defaultPrevented && !pendingLeave && !event.repeat) {
      event.preventDefault();
      cancel();
    }
  }
  function interceptNavigation(event: MouseEvent) {
    if (!isDirty() || event.defaultPrevented || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    const anchor = (event.target as Element | null)?.closest<HTMLAnchorElement>('a[href^="#"]');
    if (!anchor || anchor.hidden || anchor.hash === window.location.hash) return;
    event.preventDefault();
    event.stopPropagation();
    requestLeave(() => { window.location.hash = anchor.hash; });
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
    if (!origin) return missing;
    if (checking) return 'Checking this choice…';
    if (error) return '';
    if (!valid) return 'Checking this choice…';
    const labels = pickedLabels();
    if (labels.length === 0) return fixed ? 'They keep the links between them and wait for nothing else.' : 'Waits for nothing.';
    if (labels.length === 1) {
      const entry = entryByID.get([...picked][0]);
      return `Runs after ${entry ? `${entry.label} ${entry.name}` : labels[0]} finishes, ${lineGoesOn(queue, picked) ? 'as the next step of its chain' : 'on a chain of its own'}.`;
    }
    const parents = labels.length === 2 ? `${labels[0]} and ${labels[1]}` : `${labels.slice(0, -1).join(', ')}, and ${labels.at(-1)}`;
    return `A join. It waits for ${parents}, then starts a new session given every one of their answers.${requiresSuccess ? ' If one of them fails, it is skipped.' : ''}`;
  }

  function choice() {
    return {
      origin, run: historyRun, steps: historySteps, edited: editingHistory && historyContent !== historyOriginalContent,
      content: historyContent, name, file, source, uploadContent: origin === 'write' ? writtenContent : uploadContent, project: projectChoice
    };
  }

  function inputFor(): QueueAddInput | null {
    return queueInput({
      ...choice(), after: [...picked].filter((id) => entryByID.has(id)),
      afterSteps: (queue.steps ?? []).filter((step) => picked.has(stepKey(step))).map(({ run, step }) => ({ run, step })),
      requiresSuccess: picked.size > 0 ? requiresChosen : undefined
    });
  }

  function writePrompt(value: string, content: string) {
    writtenName = value;
    writtenContent = content;
    const trimmed = value.trim();
    const wrongName = /^[.]|[\\/]/.test(trimmed);
    const wrongNameText = 'Enter a name without slashes or a leading dot.';
    name = trimmed && !/\.md$/i.test(trimmed) ? trimmed + '.md' : trimmed;
    origin = name && content.trim() && !wrongName ? 'write' : '';
    missing = wrongName ? wrongNameText : !trimmed && content.trim() ? 'Give the prompt a name.' : trimmed && !content.trim() ? 'Write the prompt text.' : choosePromptFirst;
    if (!origin) {
      void validateChoice();
      error = wrongName ? wrongNameText : '';
      return;
    }
    checkSoon();
  }

  // While a person types, the page keeps the last answer and asks again after a short rest. The button waits for
  // the first answer, because only that says what the button does; after it a click checks first.
  function checkSoon() {
    error = '';
    valid = !!plan;
    checkVersion += 1;
    checking = false;
    unchecked = true;
    clearTimeout(checkTimer);
    checkTimer = setTimeout(() => void validateChoice(true, true), 400);
  }
  onDestroy(() => clearTimeout(checkTimer));

  // The text of a waiting file is asked for only to tell where it works. An answer for another file is dropped, and
  // a file that cannot be read is no problem here: the check of NightAgent says what matters.
  async function loadWaitingText(key: string) {
    waitingTextFor = key;
    waitingText = undefined;
    if (!key) return;
    try {
      const read = await readPrompt(source, file);
      if (pageActive() && key === waitingTextFor) waitingText = read.content;
    } catch { /* Not known then. */ }
  }

  async function chooseWaiting(item: WaitingItem, pickedSource: string) {
    if (item.name !== file || pickedSource !== source) projectChoice = undefined;
    source = pickedSource;
    file = item.name;
    name = item.name;
    uploadContent = '';
    origin = 'waiting';
    showRename = false;
    error = item.issue ? `This prompt cannot run: ${item.issue}` : '';
    valid = false;
    if (!item.issue) await validateChoice();
  }

  async function chooseUpload(chosen: File | undefined) {
    if (!chosen || busy) return;
    if (origin && origin !== 'upload') clearChoice();
    fileError = '';
    if (!chosen.name.toLowerCase().endsWith('.md')) {
      fileError = `${chosen.name} is not a .md file. Choose a Markdown file.`;
      return; // A file chosen before stays the choice and can still be added.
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
    projectChoice = undefined;
    origin = 'upload';
    showRename = false;
    error = '';
    valid = false;
    await validateChoice();
  }

  // Picking a step makes the prompt wait for it, and picking it again takes that back.
  function togglePick(id: string) {
    if (fixed) return;
    const next = new Set(picked);
    next.has(id) ? next.delete(id) : next.add(id);
    picked = next;
    valid = false;
    void validateChoice();
  }

  // A project changes what NightAgent answers, such as a refusal of a project that is gone, so it is asked again.
  function pickProject(choice: ProjectChoice | undefined) {
    projectChoice = choice;
    valid = false;
    void validateChoice();
  }

  // The switch changes what NightAgent answers, such as a refusal behind a failed step, so it is asked again.
  function toggleRequires(value: boolean) {
    if (fixed || picked.size === 0) return;
    requiresChosen = value;
    valid = false;
    void validateChoice();
  }

  const queueChanged = (caught: unknown) => caught instanceof QueueClientError && caught.code === 'queue_changed';
  const needsName = (caught: unknown) => caught instanceof QueueClientError && historyNeedsName(caught.code);

  function errorMessage(caught: unknown) {
    if (!(caught instanceof QueueClientError)) return 'The prompt could not be added. Try again or check the Activity page.';
    if (queueChanged(caught)) return 'The queue changed while you were choosing. Picks that are no longer there were removed, and NightAgent checks again.';
    if (caught.code === 'name_taken') return nameTaken;
    if (sources.length && (caught.code === 'source_unavailable' || caught.code === 'source_gone')) {
      return sourceProblem(caught.code, origin, source, sources);
    }
    if (caught.status >= 500) return 'The prompt could not be added. Try again or check the Activity page.';
    return caught.message;
  }

  // A refused project may be gone or not ready any more, so the picker reads its list again.
  function projectRefused(caught: unknown) {
    if (caught instanceof QueueClientError && caught.fields.project) void projectPicker?.reload();
  }

  function showActionProblem(caught: unknown, text = '') {
    projectRefused(caught);
    const message = text || errorMessage(caught);
    if (caught instanceof QueueClientError && fieldProblemCodes.has(caught.code)) {
      error = message;
      showRename = origin !== 'write' && needsName(caught);
      return;
    }
    notify({ tone: 'error', text: message, key: 'add-prompt' });
  }

  // A pick goes only when its step is gone: a prompt may have several next steps.
  function dropGonePicks() {
    const there = pickable(queue);
    const next = new Set([...picked].filter((id) => there.has(id)));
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
    dropGonePicks();
    if (!refreshing) void validateChoice(true, unchecked);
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

  // A quiet check leaves the last answer on the page until the new one is there.
  async function validateChoice(recheck = true, quiet = false): Promise<void> {
    clearTimeout(checkTimer);
    const version = ++checkVersion;
    const input = inputFor();
    if (!input) { valid = false; checking = false; unchecked = false; plan = undefined; warnings = []; return; }
    if (!quiet) { checking = true; valid = false; error = ''; }
    try {
      const checked = await addQueueEntry(input, queue, true);
      if (version === checkVersion) { unchecked = false; valid = true; plan = planOf(checked); warnings = checked.warnings ?? []; requiresStored = !!checked.entry?.requires_success; }
    } catch (caught) {
      if (version !== checkVersion) return;
      unchecked = false;
      if (await refusedAdd(caught)) return;
      plan = undefined;
      warnings = [];
      valid = false;
      projectRefused(caught);
      error = errorMessage(caught);
      showRename = origin !== 'write' && needsName(caught);
      if (recheck && queueChanged(caught)) {
        notify({ tone: 'error', text: error, key: 'add-prompt' });
        await refresh();
        dropGonePicks();
        error = '';
        await validateChoice(false);
      }
    } finally { if (version === checkVersion) checking = false; }
  }

  async function saveUpload(): Promise<Draft[]> {
    try {
      const saved = await saveDraft(name, choice().uploadContent);
      return [{ name: saved.name, source: '' }];
    } catch (caught) {
      // A refused name or option comes with a sentence that says what to change; trying again would not help.
      const refused = needsName(caught) || (caught instanceof QueueClientError && caught.code === 'invalid_prompt');
      showActionProblem(caught, refused ? (caught as QueueClientError).message : 'The draft could not be saved. Try again or check the Activity page.');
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
    const drafts = origin === 'upload' || origin === 'write' ? await saveUpload() : rerun ? await putBack() : [{ name: file, source }];
    if (!drafts.length) return;
    resolve('add-prompt');
    draftNotices(drafts, sources).forEach(notify);
    leaving = true;
    ondone('waiting', storedSource(drafts[0].source));
  }

  async function startImmediately() {
    const input = immediateInput(choice());
    if (!input) return;
    try {
      const run = await runImmediately(input);
      resolve('add-prompt');
      leaving = true;
      openRun(run);
    } catch (caught) {
      const problem = startProblem(caught);
      if (problem.code === 'invalid_prompt') error = problem.text;
      else notify({ tone: 'error', text: problem.text, key: 'add-prompt' });
    }
  }

  async function act(action: () => Promise<void>) {
    if (!origin || busy) return;
    // Adding something else leaves the page, and what was written and set aside with it.
    if (origin !== 'write' && (writtenName || writtenContent)) {
      pendingLeave = () => { leaving = false; writtenName = writtenContent = ''; void act(action); };
      return;
    }
    busy = true;
    error = '';
    try {
      if (unchecked && action === add) {
        await validateChoice();
        if (!valid) return;
      }
      if (origin === 'write' && action !== keepDraft) {
        const drafts = await saveUpload();
        if (!drafts.length) return;
        origin = 'waiting';
        name = file = drafts[0].name;
        source = '';
        writtenName = writtenContent = '';
        draftNotices(drafts, sources).forEach(notify);
        await tick();
        await picker.refreshSelected();
      }
      await action();
    }
    finally { busy = false; }
  }

  async function add() {
    // The queue may have changed while a written prompt was saved.
    if (!valid) await validateChoice();
    const input = inputFor();
    const label = displayName;
    if (!valid || !input) { error ||= 'Nothing was added to the queue. Try again.'; return; }
    try {
      const added = await addQueueEntry(input, queue, false);
      // Without a plan it has left the queue before the answer: its run has started.
      const told = `${label} ${added.entries && added.entries.length > 1 ? 'were' : 'was'} added. ${starts(planOf(added) ?? { code: 'next' }, next)}`.trim();
      notify({ tone: added.warnings?.length ? 'warning' : 'success', text: [told, ...(added.warnings ?? [])].join(' '), key: 'add-prompt' });
      // The Queue chooses List or Flow from what it is given first, so it gets the queue with the new prompt. A read
      // that fails is told by the page; the prompt is added all the same, so the person still lands on the Queue.
      await refresh().catch(() => undefined);
      leaving = true;
      ondone('chain');
    } catch (caught) {
      if (await refusedAdd(caught)) { error = `Nothing was added. ${fault || 'Choose Run now, Save draft, or a weekday in Settings.'}`; return; }
      showActionProblem(caught);
      if (queueChanged(caught)) {
        await refresh();
        dropGonePicks();
        await validateChoice(false);
      }
    }
  }
</script>

<svelte:window on:keydown={keydown} on:beforeunload={beforeUnload} on:click|capture={interceptNavigation} />

<section class="mt-5 min-w-0" aria-labelledby="add-heading">
  <!-- Cancel in the footer is the one way out: a second one up here said the same in another word. -->
  <h2 id="add-heading" class="page-title">{rerun ? 'Run again' : 'Add a prompt'}</h2>
  {#if rerun}<p class="mt-1 max-w-[70ch] text-sm text-muted">The prompt goes back into the queue.</p>{/if}
  {#if error}<p class="mt-4 rounded-panel border border-bad/40 bg-bad/10 px-4 py-3 text-bad" role="alert">{error}</p>{/if}
  {#if inboxOffered && timing === 'draft'}<button type="button" class="btn mt-3" disabled={busy} on:click={() => { retryUsesInbox = true; void act(keepDraft); }}>Save it in Drafts instead</button>{/if}
  <fieldset disabled={busy} class="min-w-0">
  {#if historyRenameNeeded && timing === 'draft'}
    <label class="mt-3 block max-w-sm"><span class="label">Use another name</span><input class="input mt-1 font-mono" bind:value={historyRename} on:input={() => error = ''}></label>
  {:else if showRename}<label class="mt-3 block max-w-sm"><span class="label">Use another name</span><input class="input mt-1 font-mono" bind:value={name} on:input={() => { error = ''; valid = false; void validateChoice(); }}></label>{/if}

  {#if rerun}
    <RerunFiles bind:details run={historyRun} steps={historySteps} editable={editingHistory} editContent={historyContent} dirty={historyContent !== historyOriginalContent} {sources} {stepSources} onedit={(content) => { historyContent = content; checkSoon(); }} />
  {:else}
    <PromptFilePicker
      bind:this={picker} {sources} {device} {fileError} {writtenName} {writtenContent} onwrite={writePrompt}
      selectedSource={origin === 'waiting' ? source : ''} selectedFile={origin === 'waiting' ? file : ''}
      bind:selectedItem
      onwaiting={chooseWaiting} onupload={chooseUpload} onclear={clearChoice}
    />
  {/if}

  {#if answers.length && (sources.length || origin === 'upload' || origin === 'write')}
    <div role="note" aria-label="Answer destination" class="mt-2 px-4 text-xs text-muted">{#each answers as answer}<p>{answer}</p>{/each}</div>
  {/if}

  {#if origin}
    <div class="panel mt-4 px-4 py-3">
      <ProjectPicker bind:this={projectPicker} bind:project value={projectChoice} {own} {warnings} {outputDir} onpick={pickProject}>
        {#if projectChoice}<p>This choice is kept beside the prompt and not in its text. Save draft and Put back do not keep it.</p>{/if}
      </ProjectPicker>
    </div>
  {/if}

  <WhatItWaitsFor {queue} {next} {fixed} {picked} {takesTurns} displayName={origin ? displayName : ''} {summary} onpick={togglePick} requires={requiresSuccess} onrequires={toggleRequires} />

  <WhenItRuns
    number={canWait(queue) ? 3 : 2} {sentence} ready={!!origin} {outside} noHours={plan?.code === 'none' && !fault}
    runNowHint={activeRun ? `Starts as soon as run ${activeRun} finishes.` : 'Starts now, as a run of its own.'}
    {draftReason} {draftPlace}
    bind:timing addLabel={outside && plan?.code === 'hours' ? 'When working hours open' : 'Add to queue'} {valid}
  />



  </fieldset>

  <div class="mt-4 flex flex-wrap items-center justify-end gap-2 max-tab:[&_button]:min-h-11"><button type="button" class="btn-quiet" on:click={cancel} disabled={busy}>Cancel</button><button type="button" class="btn-primary" disabled={busy || !canSubmit} on:click={() => act(timing === 'draft' ? keepDraft : timing === 'immediate' ? startImmediately : add)}>{busy ? 'Working…' : footerLabel}</button></div>
</section>

{#if pendingLeave}<Dialog title="Discard unsaved prompt changes?" cancel="Keep editing" confirm="Discard and leave" danger onclose={() => pendingLeave = null} onconfirm={discard} />{/if}
