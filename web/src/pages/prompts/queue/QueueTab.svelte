<script lang="ts">
  import { onMount, tick } from 'svelte';
  import ChainGraph from '../../../lib/flow/ChainGraph.svelte';
  import { instant, nightly } from '../../../lib/format';
  import type { ChainEdge, ChainLane, ChainNode } from '../../../lib/flow/types';
  import { notify, resolve, resolveLoadsOnDestroy } from '../../../lib/notices';
  import { navigateHash } from '../../../lib/router';
  import type { StartState } from '../../../lib/runs';
  import RunNow from '../../../lib/runs/RunNow.svelte';
  import {
    answerPlace, storedSource, deleteQueueEntry, getQueueEntry, QueueClientError, sourceLabel, updateQueueEntry, usableSources,
    type QueueEntry, type QueueEntryDetail, type QueueState
  } from '../../../lib/queue';
  import type { Source } from '../../../lib/sources';
  import Empty from '../../../lib/ui/Empty.svelte';
  import Sheet from '../../../lib/ui/Sheet.svelte';

  export let queue: QueueState | null = null;
  // sources is empty when only the share is configured; entries then look as they always did.
  export let sources: Source[] = [];
  export let start: StartState | undefined = undefined;
  export let nextStart = '';
  export let timezone = '';
  export let loading = false;
  export let error = '';
  export let onadd: (file?: File) => void = () => undefined;
  export let onrefresh: () => Promise<QueueState | void> = async () => undefined;
  resolveLoadsOnDestroy('queue');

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

  $: {
    const nextFeedback = `${queue !== null}:${error}`;
    if (nextFeedback !== feedbackState) {
      feedbackState = nextFeedback;
      if (queue && error) notify({ tone: 'error', text: 'The queue could not be updated. Try again or check the Logs page.', key: 'load:queue' });
      else if (!error) resolve('load:queue');
    }
  }

  $: dirty = detail !== null && (name !== originalName || content !== originalContent);

  $: entryByID = new Map(queue?.entries.map((entry) => [entry.id, entry]) ?? []);
  $: lanes = (queue?.chains ?? []).map((chain, order): ChainLane => ({
    id: chain.id, label: `Chain ${chain.id}`, summary: `${chain.entries.length} ${chain.entries.length === 1 ? 'step' : 'steps'}`, order
  }));
  $: nodes = (queue?.chains ?? []).flatMap((chain) => chain.entries.map((id, order): ChainNode | null => {
    const entry = entryByID.get(id);
    return entry ? {
      id: entry.id, lane: entry.chain, order, label: `${entry.label} ${entry.name}`, state: 'queued',
      summary: entry.title || entry.name, chip: origin(entry, sources)
    } : null;
  })).filter((node): node is ChainNode => node !== null);
  $: edges = (queue?.entries ?? []).flatMap((entry): ChainEdge[] => (entry.after ?? []).map((parent) => ({
    id: `${parent}-${entry.id}`, source: parent, target: entry.id, state: entry.after && entry.after.length > 1 ? 'dependency' : 'queued'
  })));

  $: byName = usableSources(sources).filter((item) => item.schedule_by_name);
  $: nextStartLabel = nightly(nextStart, { timeZone: timezone || undefined });
  $: startTarget = queue ? startTargetFor(queue) : 'every prompt below';

  function startTargetFor(state: QueueState) {
    const queued = state.entries.length ? 'every prompt below' : '';
    const count = state.by_name.waiting;
    const waiting = count ? `${count} waiting ${count === 1 ? 'file that runs by its name' : 'files that run by their names'}` : '';
    return [queued, waiting].filter(Boolean).join(' and ') || 'every prompt below';
  }

  function origin(entry: QueueEntry, all: Source[]) {
    if ((all.length || entry.detached) && entry.from === 'source') return sourceLabel(storedSource(entry.source), all, entry.detached);
    if (entry.from === 'history' && entry.rerun_of) return `History · ${entry.rerun_of.run}/${entry.rerun_of.step}`;
    if (entry.from === 'source') return entry.source ? `Source ${entry.source}` : 'Inbox';
    if (entry.from === 'upload') return 'Uploaded';
    if (entry.from === 'upgrade') return 'Imported on upgrade';
    return 'Imported';
  }

  function messageFor(caught: unknown) {
    if (!(caught instanceof QueueClientError)) return caught instanceof Error ? caught.message : String(caught);
    if (caught.code === 'queue_changed' || caught.code === 'not_last_step') return 'The queue changed while you were choosing. Your changes are still here; review the current queue and try again.';
    if (caught.code === 'name_taken') return 'That name is already in the queue. Choose another file name.';
    if (caught.status === 503) return `${caught.message} Fix the problem and restart NightAgent.`;
    return caught.message;
  }

  async function open(entry: QueueEntry) {
    detailLoading = true;
    detailError = '';
    conflict = null;
    entryUnavailable = false;
    removeOpen = false;
    try {
      const loaded = await getQueueEntry(entry.id);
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

  function dropped(event: DragEvent) {
    const file = event.dataTransfer?.files?.[0];
    if (file) onadd(file);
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
      if (caught instanceof QueueClientError && (caught.code === 'queue_changed' || caught.code === 'not_last_step')) {
        try {
          const result = await reloadConflictDetail();
          if (result === 'unchanged') detailError = messageFor(caught);
          else if (result === 'changed') detailError = 'This prompt changed while you were editing. Choose which version to keep.';
          else detailError = 'This queued prompt is no longer in the queue. It may have started or been removed. Your draft is still shown.';
        } catch (reloadCaught) { detailError = messageFor(reloadCaught); }
      }
    } finally { saving = false; }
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

<section class="mt-5 min-w-0" aria-labelledby="queue-heading" aria-busy={loading}>
  <div class="flex flex-wrap items-start gap-3">
    <div class="min-w-0 flex-1">
      <h2 id="queue-heading" class="font-display text-[20px] font-bold tracking-tight">Next run queue</h2>
      <p class="mt-1 text-[13px] text-muted">The next start takes this whole graph. A join waits for every line entering it.</p>
    </div>
    <div class="flex flex-col items-end gap-1">
      <div class="flex flex-wrap items-center justify-end gap-x-3 gap-y-1"><RunNow state={start} onstarted={(run) => navigateHash(`#run/${encodeURIComponent(run.id)}`)} /></div>
      {#if start?.ok !== false}<p class="text-right text-[12px] text-muted">{#if nextStartLabel}Starts {startTarget} now instead of at {nextStartLabel}.{:else}Starts {startTarget} now. No nightly run scheduled. <a class="text-info hover:underline" href="#settings">Set a schedule</a>{/if}</p>{/if}
    </div>
  </div>

  <label class="mt-4 flex min-h-16 cursor-pointer items-center justify-center gap-3 rounded-panel border border-dashed border-line-strong bg-ink-950/40 px-4 py-3 text-center text-[13px] text-muted hover:border-accent/60 hover:text-fg" on:dragover|preventDefault on:drop|preventDefault={dropped}>
    <span aria-hidden="true">↑</span><span>Drop a Markdown file to add it, or <span class="text-accent">choose one</span></span>
    <input class="sr-only" type="file" accept=".md,text/markdown" aria-label="Add Markdown file to queue" on:change={(event) => { const file = event.currentTarget.files?.[0]; if (file) onadd(file); }}>
  </label>

  {#if loading && !queue}<p class="py-12 text-center text-muted" role="status">Loading queue…</p>
  {:else if error && !queue}<div class="mt-4 rounded-panel border border-bad/40 bg-bad/10 px-4 py-3" role="alert"><p class="text-bad">{error}</p><button type="button" class="btn mt-3" on:click={onrefresh}>Try again</button></div>
  {:else if !queue || queue.entries.length === 0}
    <Empty title="Nothing is scheduled" description="Add a prompt, or schedule a waiting file."><button type="button" class="btn mt-4" on:click={() => onadd()}>Add a prompt</button></Empty>
  {:else}
    <div class="panel mt-4 min-w-0 p-3 tab:p-4">
      <ChainGraph label="Next run queue" {nodes} {edges} {lanes} />
    </div>
    <section class="mt-5" aria-labelledby="queue-entries-heading">
      <h3 id="queue-entries-heading" class="text-[11px] font-semibold uppercase tracking-wider text-faint">Queue entries</h3>
      <ol class="mt-2 grid gap-2 tab:grid-cols-2 desk:grid-cols-3">
        {#each queue.entries as entry (entry.id)}
          <li class="panel min-w-0 p-3">
            <div class="flex items-center gap-2"><span class="font-mono text-[11px] text-faint">{entry.label}</span><span class="min-w-0 flex-1 truncate font-mono text-[13px]">{entry.name}</span>{#if (entry.after?.length ?? 0) > 1}<span class="text-[11px] text-accent">join</span>{/if}</div>
            <p class="mt-1 truncate text-[12px] text-muted">{entry.title || 'No first line'}</p>
            <div class="mt-2 flex items-center justify-between gap-2"><span class="min-w-0 break-words text-[11px] text-faint">{origin(entry, sources)}{#if sources.length || entry.detached}{#if entry.from === 'history' && entry.source}<span> · from {sourceLabel(storedSource(entry.source), sources, entry.detached)}</span>{/if}<span class="block">{answerPlace(storedSource(entry.source), sources, entry.detached)}</span>{/if}</span><button type="button" class="btn-quiet" aria-label={`Details ${entry.label} ${entry.name}`} on:click={() => open(entry)}>Details</button></div>
          </li>
        {/each}
      </ol>
    </section>
  {/if}
  {#each byName as item (item.id)}
    {@const label = sourceLabel(storedSource(item.id), sources)}
    <p class={`mt-3 rounded-ctl border px-3 py-2 text-[12px] ${item.status.health === 'down' ? 'border-warn/40 bg-warn/10 text-warn' : 'border-info/30 bg-info/10 text-muted'}`}>{#if item.status.health === 'down'}{label} is down. If it still is at the next start, that start skips it and its files keep waiting.{:else}The next start also takes the files in {label} by name{item.status.waiting === undefined ? '' : ` (${item.status.waiting} waiting)`}, after these chains.{/if}</p>
  {/each}
</section>

<Sheet open={detail !== null || detailLoading} title={detail ? `${detail.label} ${detail.name}` : 'Queue entry'} onclose={close}>
  {#if detailLoading}<p role="status">Loading queued prompt…</p>
  {:else if detail}
    {#if detailError}<p class="mb-3 rounded-ctl border border-bad/40 bg-bad/10 p-3 text-bad" role="alert">{detailError}</p>{/if}
    <dl class="kv mb-4"><dt>From</dt><dd>{origin(detail, sources)}</dd>{#if sources.length || detail.detached}<dt>Answer</dt><dd>{answerPlace(storedSource(detail.source), sources, detail.detached)}</dd>{/if}<dt>Added</dt><dd>{instant(detail.added)}</dd><dt>Size</dt><dd>{detail.bytes.toLocaleString()} bytes</dd></dl>
    <label class="field block"><span class="label">Queued file name</span><input class="input mt-1 font-mono" bind:value={name}></label>
    {#if detail.content !== null}
      <label class="field mt-3 block"><span class="label">Prompt text</span><textarea class="input mt-1 min-h-[300px] resize-y bg-ink-950 py-3 font-mono text-[12px] leading-[1.65]" bind:value={content}></textarea></label>
    {:else}<p class="mt-3 text-muted">This prompt is not UTF-8 or is over 8 MiB, so it can be downloaded but not edited here.</p>{/if}
    {#if conflict}
      <section class="panel mt-4 p-4" aria-labelledby="queue-conflict-title">
        <h3 id="queue-conflict-title" class="font-semibold">This prompt changed while you were editing</h3>
        <p class="mt-1 text-muted">Another tab saved this version. Choose which version to keep.</p>
        <dl class="kv mt-3"><dt>Queued file name</dt><dd class="break-all font-mono">{conflict.current.name}</dd><dt>Prompt text</dt><dd><pre class="max-h-40 overflow-auto whitespace-pre-wrap break-words font-mono text-[12px]">{conflict.current.content ?? 'Not editable'}</pre></dd></dl>
        <div class="mt-4 flex flex-wrap gap-2"><button type="button" class="btn" on:click={useLatestConflict}>Use latest version</button><button type="button" class="btn" on:click={keepConflictDraft}>Keep mine</button></div>
      </section>
    {/if}
    <div class="mt-4 flex flex-wrap gap-2"><button type="button" class="btn-primary" disabled={saving || conflict !== null || entryUnavailable} on:click={save}>Save changes</button><a class="btn" href={detail.links.raw} download>Download original</a><button type="button" class="btn-quiet text-bad" disabled={saving || conflict !== null || entryUnavailable} on:click={() => removeOpen = true}>Remove from queue</button></div>
    {#if removeOpen}
      <div class="float mt-4 p-4" role="alertdialog" aria-label="Remove queued prompt">
        <h3 class="font-semibold">Remove {detail.name}?</h3>
        <p class="mt-2 text-muted">Its next step will wait for what this one waited for. The waiting source file, if any, stays where it is.</p>
        <div class="mt-4 flex justify-end gap-2"><button type="button" class="btn" on:click={() => removeOpen = false}>Keep prompt</button><button type="button" class="btn-primary" disabled={saving} on:click={remove}>Remove prompt</button></div>
      </div>
    {/if}
  {/if}
</Sheet>
{#if leaveOpen}<div class="fixed inset-0 z-[60] grid place-items-center bg-black/60 p-4"><div class="float w-full max-w-[420px] p-4" role="alertdialog" aria-modal="true" aria-labelledby="leave-queue-title"><h2 id="leave-queue-title" class="text-[15px] font-semibold">Discard unsaved queue changes?</h2><p class="mt-2 text-muted">Your edits to <span class="font-mono text-fg">{detail?.name}</span> have not been saved.</p><div class="mt-4 flex justify-end gap-2"><button type="button" class="btn" on:click={cancelLeave}>Keep editing</button><button type="button" class="btn-primary" on:click={leave}>Discard and leave</button></div></div></div>{/if}
