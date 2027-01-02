<script lang="ts">
  import Dialog from '../../../lib/ui/Dialog.svelte';
  import Drawer from '../../../lib/ui/Drawer.svelte';
  import { onMount, tick } from 'svelte';
  import ChainGraph from '../../../lib/flow/ChainGraph.svelte';
  import { requiresWords, skipReason } from '../../../lib/flow/requires';
  import { displayZone, instant, bytes, plural } from '../../../lib/format';
  import { actionErrorDetail, notify, resolve, resolveLoadsOnDestroy } from '../../../lib/notices';
  import { hasNextRun, noNextRun, noRunReason, standing, stepTitle, type NextRun } from '../../../lib/runs/hours';
  import {
    answerPlace, storedSource, deleteQueueEntry, getQueueEntry, QueueClientError, relinkQueueEntry, setRequiresSuccess, sourceLabel, stepKey, updateQueueEntry, usableSources,
    type QueueEntryDetail, type QueueState, type StepRef
  } from '../../../lib/queue';
  import type { Source } from '../../../lib/sources';
  import { controlStep, documentURL, isTerminal, isTime, stem, type Run } from '../../../lib/timeline/run-data';
  import Empty from '../../../lib/ui/Empty.svelte';
  import PromptEditor from '../../../lib/ui/PromptEditor.svelte';
  import type { ScheduleSummary } from '../../schedules/api';
  import ChainStatus from './ChainStatus.svelte';
  import { chainGraph, shownRuns } from './graph';
  import NeedsAttention from './NeedsAttention.svelte';
  import { origin } from './origin';

  export let queue: QueueState | null = null;
  // sources is empty when only the inbox is configured; prompts then look as they always did.
  export let sources: Source[] = [];
  // runs: as the status lists them, the newest first. schedules: the recurring prompts.
  export let runs: Run[] = [];
  export let schedules: ScheduleSummary[] = [];
  // runNow: the page offers Run now, so the chain says what it would start.
  export let runNow = false;
  export let next: NextRun = noNextRun;
  export let loading = false;
  export let error = '';
  export let onadd: () => void = () => undefined;
  export let onrefresh: () => Promise<QueueState | void> = async () => undefined;
  const pageActive = resolveLoadsOnDestroy('queue');

  let detail: QueueEntryDetail | null = null;
  let detailError = '';
  let detailLoading = false;
  let name = '';
  let content = '';
  let originalName = '';
  let originalContent = '';
  let detailETag = '';
  let conflict: { current: QueueEntryDetail; etag: string } | null = null;
  let entryUnavailable = false;
  let saving = false;
  let removeOpen = false;
  let leaveOpen = false;
  let pendingLeave: (() => void) | null = null;
  let feedbackState = '';
  // How high the bar with the buttons of the sheet is on a phone, where it lies over the end of the sheet.
  let barHeight = 0;
  const gone = 'This prompt is no longer in the queue. It may have started or been removed. Your text is still shown.';

  $: {
    const nextFeedback = `${queue !== null}:${error}`;
    if (nextFeedback !== feedbackState) {
      feedbackState = nextFeedback;
      if (queue && error) notify({ tone: 'error', text: 'The queue could not be updated. Try again or check the Activity page.', key: 'load:queue' });
      else if (!error) resolve('load:queue');
    }
  }

  $: dirty = detail !== null && (name !== originalName || content !== originalContent);

  let previews: Record<string, { version: string; text: string }> = {};
  let previous = new Map<string, string>();
  let lastObservedAt: number | undefined;

  $: if (!loading) observeRuns(runs);
  $: graph = chainGraph({ runs, queue, schedules, sources, next });
  $: nodes = graph.nodes.map((node) => previews[node.id] ? { ...node, answerPreview: previews[node.id].text } : node);

  function observeRuns(runs: Run[]) {
    const current = new Map<string, string>();
    const displayed: typeof previews = {};
    for (const run of shownRuns(runs)) for (const step of run.steps) {
      const id = stepKey({ run: run.id, step: step.name });
      current.set(id, step.status);
      if (!['done', 'failed'].includes(step.status)) continue;
      const before = previous.get(id);
      const justFinished = before ? !isTerminal(before) : lastObservedAt !== undefined && isTime(step.finished) && Date.parse(step.finished) >= lastObservedAt - 1000;
      if (justFinished) notify({
        tone: step.status === 'done' ? 'success' : 'error', text: `${step.name} ${step.status === 'done' ? 'finished' : 'failed'}`,
        link: { label: step.status === 'done' ? 'View answer' : 'View step', href: `#step/${encodeURIComponent(run.id)}/${encodeURIComponent(step.name)}` }
      });
      const version = JSON.stringify([step.finished, step.attempts, step.output]);
      if (previews[id]?.version === version) displayed[id] = previews[id];
      else {
        displayed[id] = { version, text: 'Reading answer…' };
        void readPreview(id, version, run.id, step.name);
      }
    }
    previous = current;
    lastObservedAt = Date.now();
    previews = displayed;
  }

  async function readPreview(id: string, version: string, run: string, name: string) {
    let text = 'Answer unavailable';
    try {
      const response = await fetch(documentURL(`results/${encodeURIComponent(run)}/${encodeURIComponent(stem(name))}.md`), { headers: { Range: 'bytes=0-4095' } });
      if (response.ok) text = (await response.text()).split(/\r?\n/).find((line) => line.trim())?.trim().slice(0, 240) || 'No answer stored';
    } catch { /* The output may have been removed. */ }
    if (pageActive() && previews[id]?.version === version) previews = { ...previews, [id]: { version, text } };
  }
  $: byName = usableSources(sources).filter((item) => item.schedule_by_name);

  // What Run now starts; '' is nothing that the page knows of.
  function taken({ entries, by_name: { runs = 0 } }: QueueState) {
    const waiting = runs ? plural(runs, 'prompt that runs by its name', 'prompts that run by their names') : '';
    return [entries.length ? 'every prompt of the queue' : '', waiting].filter(Boolean).join(' and ');
  }

  // How many files of a source a start takes by their names; 0 also when the page does not know.
  $: takenBy = ({ id }: Source) => queue && storedSource(id) === storedSource(queue.by_name.source) ? queue.by_name.runs ?? 0 : 0;

  function messageFor(caught: unknown) {
    if (!(caught instanceof QueueClientError)) return caught instanceof Error ? caught.message : String(caught);
    if (caught.code === 'queue_changed') return 'The queue changed while you were choosing. Your changes are still here; look at the queue and try again.';
    if (caught.code === 'name_taken') return 'That name is already in the queue. Choose another file name.';
    if (caught.status === 503) return `${caught.message} Fix the problem and restart NightAgent.`;
    return caught.message;
  }

  async function open(id: string) {
    detailLoading = true;
    detailError = '';
    conflict = null;
    entryUnavailable = false;
    removeOpen = false;
    try {
      const loaded = await getQueueEntry(id);
      detail = loaded.value;
      detailETag = loaded.etag || (queue ? `"${queue.revision}"` : '');
      name = detail.name;
      content = detail.content ?? '';
      originalName = name;
      originalContent = content;
    } catch (caught) { detailError = messageFor(caught); }
    finally { detailLoading = false; }
  }

  function finishClose() {
    detail = null;
    detailError = '';
    conflict = null;
    entryUnavailable = false;
    removeOpen = false;
  }

  // Save changes can be pressed from any place of the sheet on a phone, so what answers it comes into sight.
  function intoSight(node: HTMLElement) { node.scrollIntoView?.({ block: 'nearest' }); }

  export const isDirty = () => dirty;
  export function requestLeave(action: () => void) {
    if (!dirty) { action(); return; }
    pendingLeave = action;
    leaveOpen = true;
  }

  function close() { requestLeave(finishClose); }
  function cancelLeave() { pendingLeave = null; leaveOpen = false; }
  function leave() {
    originalName = name;
    originalContent = content;
    leaveOpen = false;
    const action = pendingLeave;
    pendingLeave = null;
    action?.();
  }
  function beforeUnload(event: BeforeUnloadEvent) { if (dirty) event.preventDefault(); }
  function interceptNavigation(event: MouseEvent) {
    if (!dirty || event.defaultPrevented || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    const anchor = (event.target as Element | null)?.closest<HTMLAnchorElement>('a[href^="#"]');
    if (!anchor || anchor.hash === window.location.hash) return;
    event.preventDefault();
    event.stopPropagation();
    requestLeave(() => { window.location.hash = anchor.hash; });
  }

  async function refreshConflictRevision() {
    const refreshed = await onrefresh();
    if (refreshed) detailETag = `"${refreshed.revision}"`;
    else {
      await tick();
      if (queue) detailETag = `"${queue.revision}"`;
    }
  }

  async function reloadConflictDetail(): Promise<'unchanged' | 'changed' | 'unavailable'> {
    if (!detail) return 'unavailable';
    const id = detail.id;
    const startedName = originalName;
    const startedContent = originalContent;
    const refreshed = await onrefresh();
    try {
      const loaded = await getQueueEntry(id);
      if (detail?.id !== id) return 'unavailable';
      const latestName = loaded.value.name;
      const latestContent = loaded.value.content ?? '';
      detailETag = loaded.etag || (refreshed ? `"${refreshed.revision}"` : detailETag);
      if (latestName === startedName && latestContent === startedContent) {
        detail = loaded.value;
        return 'unchanged';
      }
      if (name === startedName) name = latestName;
      if (content === startedContent) content = latestContent;
      originalName = latestName;
      originalContent = latestContent;
      conflict = { current: loaded.value, etag: detailETag };
      detail = { ...loaded.value, content: detail.content };
      return 'changed';
    } catch (caught) {
      if (caught instanceof QueueClientError && caught.status === 404 && detail?.id === id) {
        conflict = null;
        entryUnavailable = true;
        return 'unavailable';
      }
      throw caught;
    }
  }

  function useLatestConflict() {
    if (!conflict) return;
    detail = conflict.current;
    detailETag = conflict.etag;
    name = conflict.current.name;
    content = conflict.current.content ?? '';
    originalName = name;
    originalContent = content;
    conflict = null;
    detailError = '';
  }

  function keepConflictDraft() {
    if (!conflict || !detail) return;
    detail = { ...conflict.current, content: detail.content };
    detailETag = conflict.etag;
    conflict = null;
    detailError = '';
  }

  async function save() {
    if (!detail || !queue || conflict || entryUnavailable) return;
    const id = detail.id;
    const submittedName = name;
    const submittedContent = content;
    const includesContent = detail.content !== null;
    saving = true;
    detailError = '';
    try {
      const saved = await updateQueueEntry(id, { name: submittedName, ...(includesContent ? { content: submittedContent } : {}) }, detailETag);
      detailETag = saved.etag || detailETag;
      await onrefresh();
      if (detail?.id !== id) return;
      detail = { ...detail, name: submittedName, content: submittedContent };
      originalName = submittedName;
      originalContent = submittedContent;
    } catch (caught) {
      detailError = messageFor(caught);
      if (caught instanceof QueueClientError && caught.code === 'queue_changed') {
        try {
          const result = await reloadConflictDetail();
          if (result === 'unchanged') detailError = messageFor(caught);
          else if (result === 'changed') detailError = 'This prompt changed while you were editing. Choose which version to keep.';
          else detailError = gone;
        } catch (reloadCaught) { detailError = messageFor(reloadCaught); }
      }
    } finally { saving = false; }
  }

  // The two ways on for a prompt that waits for a step that will not be done: retry the step in its run, or drop
  // the link. Afterwards the prompt says where it stands now; what was typed into it stays. A prompt that has
  // left the chain by then has started, and the chain shows it.
  async function onward(action: (entry: QueueEntryDetail) => Promise<unknown>, failed: string) {
    if (!detail || conflict || entryUnavailable) return;
    const id = detail.id;
    saving = true;
    detailError = '';
    try {
      await action(detail);
      const refreshed = await onrefresh();
      if (detail?.id !== id) return;
      const now = (refreshed ?? queue)?.entries.find((entry) => entry.id === id);
      if (now) detail = { ...detail, when: now.when, after_steps: now.after_steps };
      else if (dirty) { entryUnavailable = true; detailError = gone; }
      else finishClose();
      if (refreshed) detailETag = `"${refreshed.revision}"`;
    } catch (caught) {
      detailError = caught instanceof QueueClientError ? messageFor(caught) : [failed, actionErrorDetail(caught)].filter(Boolean).join(' ');
      if (caught instanceof QueueClientError && caught.code === 'queue_changed') await refreshConflictRevision();
    } finally { saving = false; }
  }
  const retryStep = (broken: StepRef) => onward(() => controlStep(broken.run, broken.step, 'retry'), `${stepTitle(broken.step)} could not be retried. Try again or check the Activity page.`);
  const runAnyway = (broken: StepRef) => onward((entry) => relinkQueueEntry(
    entry.id, (entry.after_steps ?? []).filter((link) => stepKey(link) !== stepKey(broken)), detailETag
  ), '');

  // The switch "Last run must succeed" of a card: one call under the revision the page shows, and then the queue
  // is read again, so the switch and the arrow show what is stored. After a refusal, such as a queue that
  // changed meanwhile, they show the server's value and not the one that was asked for.
  let toggling = false;
  async function toggleRequires(id: string, value: boolean) {
    if (!queue || toggling) return;
    toggling = true;
    try {
      await setRequiresSuccess(id, value, queue);
      resolve('queue:requires');
    } catch (caught) {
      notify({
        tone: 'error', key: 'queue:requires',
        text: caught instanceof QueueClientError ? (caught.code === 'queue_changed' ? requiresWords.changed : messageFor(caught)) : ['The setting could not be saved. Try again or check the Activity page.', actionErrorDetail(caught)].filter(Boolean).join(' ')
      });
    } finally {
      await onrefresh();
      toggling = false;
    }
  }

  async function remove() {
    if (!detail || !queue || conflict || entryUnavailable) return;
    saving = true;
    detailError = '';
    try {
      await deleteQueueEntry(detail.id, detailETag);
      await onrefresh();
      finishClose();
    } catch (caught) {
      detailError = messageFor(caught);
      if (caught instanceof QueueClientError && caught.code === 'queue_changed') await refreshConflictRevision();
    } finally { saving = false; }
  }

  onMount(() => {
    window.addEventListener('beforeunload', beforeUnload);
    return () => window.removeEventListener('beforeunload', beforeUnload);
  });
</script>

<svelte:window on:click|capture={interceptNavigation} />

<section class="mt-5 min-w-0" aria-labelledby="chain-heading" aria-busy={loading}>
  <h2 id="chain-heading" class="sr-only">Queue</h2>
  <ChainStatus {runs} {next} takes={runNow && queue ? taken(queue) : ''} onchanged={onrefresh} />

  {#if loading && !queue}<Empty title="Loading the queue…" state="loading" />
  {:else if error && !queue}<div class="mt-4 rounded-panel border border-bad/40 bg-bad/10 px-4 py-3" role="alert"><p class="text-bad">{error}</p><button type="button" class="btn mt-3" on:click={onrefresh}>Try again</button></div>
  {:else if graph.nodes.length === 0}
    <Empty title="The queue is empty" description="Add a prompt. In working hours it starts by itself."><button type="button" class="btn mt-4" on:click={() => onadd()}>Add a prompt</button></Empty>
  {:else}
    <div class="panel mt-4 min-w-0 p-3 tab:min-h-[280px] tab:p-4">
      <!-- Few steps read best as a List. The graph takes this once, when it is first drawn, so the view does not flip under the reader. -->
      <ChainGraph label="Queue" viewKey="queue" initialView={nodes.length <= 3 ? 'list' : 'flow'} tall {nodes} edges={graph.edges} lanes={graph.lanes} focus={graph.focus} anchor={graph.anchor} onopen={open} ontoggle={toggleRequires} />
    </div>
  {/if}
  <NeedsAttention runs={shownRuns(runs)} onchanged={onrefresh} />
  {#if hasNextRun(next)}
    {#each byName as item (item.id)}
      {@const label = sourceLabel(storedSource(item.id), sources)}
      <p class={`mt-3 rounded-ctl border px-3 py-2 text-xs ${item.status.health === 'down' ? 'border-warn/40 bg-warn/10 text-warn' : 'border-line bg-ink-800 text-muted'}`}>{#if item.status.health === 'down'}{label} is down. A start skips it while it is, and its files keep waiting.{:else}When working hours open, and with each prompt that starts, NightAgent also takes the files in {label} by their names{takenBy(item) ? ` (${takenBy(item)} so far)` : ''}.{/if}</p>
    {/each}
  {/if}
</section>

<Drawer open={detail !== null || detailLoading} title={detail ? `${detail.label} ${detail.name}` : 'Prompt'} onclose={close} wide class="max-tab:scroll-pb-[var(--bar)]" style={`--bar: ${detail ? barHeight : 0}px`}>
  {#if detailLoading}<p role="status">Loading the prompt…</p>
  {:else if detail}
    {#if detailError && !removeOpen}<p use:intoSight class="mb-3 rounded-ctl border border-bad/40 bg-bad/10 p-3 text-bad" role="alert">{detailError}</p>{/if}
    <dl class="kv mb-4">{#if !entryUnavailable && detail.when}<dt>When</dt><dd><span class:text-warn={detail.when.code === 'none' || detail.when.code === 'blocked'}>{standing(detail.when, next)}</span>{#if detail.when.code === 'none'}<span class="block">{noRunReason(next)}</span>{/if}</dd>{/if}<dt>From</dt><dd>{origin(detail, sources)}</dd>{#if sources.length || detail.detached}<dt>Answer</dt><dd>{answerPlace(storedSource(detail.source), sources, detail.detached)}</dd>{/if}<dt>Added</dt><dd>{instant(detail.added, { timeZone: $displayZone })}</dd><dt>Size</dt><dd>{bytes(detail.bytes)}</dd></dl>
    {#if !entryUnavailable && detail.when?.code === 'blocked' && detail.when.step}
      {@const broken = detail.when.step}
      <div class="mb-4 rounded-ctl border border-warn/40 bg-warn/10 p-3" role="group" aria-label="The step it waits for">
        {#if skipReason(detail.when.reason)}<p class="font-semibold">{skipReason(detail.when.reason)}</p>{/if}
        <p>{detail.when.issue}, and this prompt waits for it. {detail.when.retry ? `Retry ${stepTitle(broken.step)} in its run, and this prompt starts when it is done. Or run this prompt anyway, without waiting for it.` : 'Run this prompt anyway to start it without waiting for it.'}</p>
        <p class="mt-1 text-xs text-muted">Run <a class="font-mono link" href={`#run/${encodeURIComponent(broken.run)}`}>{broken.run}</a></p>
        <div class="mt-3 flex flex-wrap gap-2 max-tab:[&_.btn]:min-h-11">{#if detail.when.retry}<button type="button" class="btn" disabled={saving || conflict !== null} on:click={() => retryStep(broken)}>Retry {stepTitle(broken.step)}</button>{/if}<button type="button" class="btn" disabled={saving || conflict !== null} on:click={() => runAnyway(broken)}>Run anyway</button></div>
      </div>
    {/if}
    <label class="field block"><span class="label">File name</span><input class="input mt-1 font-mono" bind:value={name}></label>
    {#if detail.content !== null}
      <div class="mt-3"><PromptEditor {name} {dirty} body={content} onedit={(value) => content = value} /></div>
    {:else}<p class="mt-3 text-muted">This prompt is not UTF-8 or is over 8 MiB, so it can be downloaded but not edited here.</p>{/if}
    {#if conflict}
      <section use:intoSight class="panel mt-4 p-4" aria-labelledby="queue-conflict-title">
        <h3 id="queue-conflict-title" class="subheading">This prompt changed while you were editing</h3>
        <p class="mt-1 text-muted">Another tab saved this version. Choose which version to keep.</p>
        <dl class="kv mt-3"><dt>File name</dt><dd class="break-all font-mono">{conflict.current.name}</dd><dt>Prompt text</dt><dd><pre class="max-h-40 overflow-auto whitespace-pre-wrap break-words font-mono text-xs">{conflict.current.content ?? 'Not editable'}</pre></dd></dl>
        <div class="mt-4 flex flex-wrap gap-2"><button type="button" class="btn" on:click={useLatestConflict}>Use latest version</button><button type="button" class="btn" on:click={keepConflictDraft}>Keep mine</button></div>
      </section>
    {/if}
    <!-- On a phone the row is a bar at the lower edge, so that a message box opens above it. The space before it lets the sheet scroll clear of the bar. -->
    <div class="tab:hidden" style:height={`${barHeight}px`}></div>
    <div bind:offsetHeight={barHeight} data-notice-floor class="mt-4 flex flex-wrap gap-2 max-tab:fixed max-tab:inset-x-0 max-tab:bottom-0 max-tab:z-10 max-tab:border-t max-tab:border-line max-tab:bg-ink-900 max-tab:px-4 max-tab:pt-3 max-tab:pb-[max(12px,env(safe-area-inset-bottom))] max-tab:[&_.btn]:min-h-11 max-tab:[&_.btn-primary]:min-h-11 max-tab:[&_.btn-quiet]:min-h-11"><button type="button" class="btn-primary" disabled={saving || conflict !== null || entryUnavailable} on:click={save}>Save changes</button><a class="btn" href={detail.links.raw} download>Download original</a><button type="button" class="btn-quiet text-bad" disabled={saving || conflict !== null || entryUnavailable} on:click={() => removeOpen = true}>Remove from the queue</button></div>
    {#if removeOpen}
      <Dialog title={`Remove ${detail.name}?`} cancel="Keep prompt" confirm="Remove prompt" danger busy={saving} error={detailError} onclose={() => { removeOpen = false; detailError = ''; }} onconfirm={remove}>
        <p class="mt-2 text-muted">The steps after it will wait for what this one waited for. The waiting source file, if any, stays where it is.</p>
      </Dialog>
    {/if}
  {/if}
</Drawer>
{#if leaveOpen}<Dialog title="Discard unsaved changes?" cancel="Keep editing" confirm="Discard and leave" danger onclose={cancelLeave} onconfirm={leave}><p class="mt-2 text-muted">Your edits to <span class="font-mono text-fg">{detail?.name}</span> have not been saved.</p></Dialog>{/if}
