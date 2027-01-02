<script lang="ts">
  import { onMount } from 'svelte';
  import { readQueue as loadQueue } from '../../lib/page-reads';
  import { SourceClientError, removeSource, type Source, type SourceList, type SourceMutation } from '../../lib/sources';
  import Dialog from '../../lib/ui/Dialog.svelte';
  import QueuedNames from './QueuedNames.svelte';
  import { changeNote, plural, problemText, queuedFrom } from './source-utils';

  export let list: SourceList;
  export let source: Source;
  export let onclose: () => void;
  // onreload reads the sources again and answers with what it read. It fails when they cannot be read.
  export let onreload: () => Promise<SourceList>;
  export let onremoved: (id: string, result: SourceMutation | null, note: string, queued: boolean) => void;

  let queue: { names: string[]; revision: string } | null = null;
  let choice: 'keep' | 'drop' = 'keep';
  let reading = false;
  let busy = false;
  let queueError = '';
  let error = '';

  $: place = source.kind === 's3' ? 'the bucket' : 'the folder';
  $: copies = source.status.copies_waiting;
  $: gaveUp = source.status.copies_failed ?? 0;

  // Without the queue nobody knows whether prompts of this source would be left behind, so nothing is removed.
  async function readQueue() {
    reading = true; queue = null; queueError = '';
    try {
      const next = await loadQueue();
      queue = { names: queuedFrom(next, source), revision: next.revision };
    } catch (reason) { queueError = problemText(reason); }
    finally { reading = false; }
  }

  // The source may be another one now under the same ID. So the dialog goes on with what is there, reads the queue
  // again and waits for a new confirmation.
  async function reread() {
    try {
      const latest = await onreload();
      const live = latest.items.find((item) => item.id === source.id);
      if (!live) { onremoved(source.id, null, `${source.name} was already removed.`, false); return; }
      error = `Not removed: the sources changed elsewhere. ${changeNote(source, live, latest)} Look again, then confirm.`;
      source = live;
      choice = 'keep';
      await readQueue();
    } catch (reason) { error = `Not removed: the sources changed elsewhere, and they could not be read again: ${problemText(reason)}.`; }
  }

  async function remove() {
    if (!queue || busy) return;
    const { names, revision } = queue;
    busy = true; error = '';
    try {
      const result = await removeSource(source.id, list.etag, names.length ? { queued: choice, queue_revision: revision } : undefined);
      const rest = !names.length ? '' : choice === 'drop' ? ` ${plural(names.length, 'prompt')} left the queue.` : ` ${plural(names.length, 'prompt')} of the queue will still run.`;
      onremoved(source.id, result, `${source.name} was removed.${rest}`, names.length > 0);
    } catch (reason) {
      const code = reason instanceof SourceClientError ? reason.code : '';
      if (code === 'queued_prompts' || code === 'queue_changed') {
        error = 'The queue changed, so nothing was removed yet. Look again, then confirm.';
        await readQueue();
      } else if (code === 'revision_changed' || code === 'not_found') await reread();
      else error = `Not removed: ${problemText(reason)}.`;
    } finally { busy = false; }
  }

  // Once asked for, a removal cannot be called off; its result is still to be shown.
  function close() { if (!busy) onclose(); }

  onMount(readQueue);
</script>

<Dialog title={`Remove ${source.name}?`} {error} onclose={close}>
  <p class="mt-2 text-muted">NightAgent forgets this source and its keys. Nothing in {place} is deleted: prompts and earlier answers stay there.</p>
  {#if reading}<p class="mt-3 text-muted" role="status">Reading the queue…</p>
  {:else if queueError}<div class="mt-3 rounded-panel border border-bad/40 bg-bad/10 p-3" role="alert"><p class="text-bad">The queue could not be read: {queueError}.</p><p class="mt-1 text-muted">Prompts of this source may still be in the queue, so it cannot be removed yet.</p><button type="button" class="btn mt-3" on:click={readQueue}>Read the queue again</button></div>
  {:else if queue?.names.length}
    <p class="mt-4 font-semibold">{plural(queue.names.length, 'prompt')} in the queue came from it</p>
    <QueuedNames names={queue.names} />
    <fieldset class="mt-3 space-y-3" disabled={busy}><legend class="sr-only">What happens to them</legend>
      <label class="choice"><input type="radio" name="queued-source-prompts" value="keep" bind:group={choice}><span><b class="font-medium">Let them run</b><span class="block text-xs text-muted">The queue has its own copies. The answers stay in NightAgent and are not copied back.</span></span></label>
      <label class="choice"><input type="radio" name="queued-source-prompts" value="drop" bind:group={choice}><span><b class="font-medium">Take them out of the queue</b><span class="block text-xs text-muted">Files that still wait in {place} stay there.</span></span></label>
    </fieldset>
  {/if}
  {#if copies}<p class="mt-3 text-warn">{plural(copies, 'answer')} not copied back yet will not be copied. You can still read {copies === 1 ? 'it' : 'them'} in NightAgent.</p>{/if}
  {#if gaveUp}<p class="mt-3 text-warn">{plural(gaveUp, 'answer')} that NightAgent stopped trying to copy will not be copied either. You can still read {gaveUp === 1 ? 'it' : 'them'} in NightAgent.</p>{/if}
  {#if source.status.publishing}<p class="mt-3 text-warn">A copy that is running now may not finish, and it is not tried again.</p>{/if}
  <svelte:fragment slot="actions"><button type="button" class="btn" data-autofocus disabled={busy} on:click={close}>Keep the source</button><button type="button" class="btn-danger" disabled={busy || !queue} on:click={remove}>{busy ? 'Removing…' : 'Remove source'}</button></svelte:fragment>
</Dialog>
