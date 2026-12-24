<script lang="ts">
  import { onMount, tick } from 'svelte';
  import { getQueue } from '../../lib/queue';
  import {
    SourceClientError, getSources, removeSource, reorderSources, updateSource,
    type Source, type SourceDraft, type SourceList
  } from '../../lib/sources';
  import Button from '../../lib/ui/Button.svelte';
  import Empty from '../../lib/ui/Empty.svelte';
  import Icon from '../../lib/ui/Icon.svelte';
  import SourceSheet from './SourceSheet.svelte';
  import { draftFrom, healthLabel, plural, relativeAge } from './source-utils';

  type RemoveState = { source: Source; queued: number; revision: string; choice: 'keep' | 'drop'; error: string };
  let list: SourceList | null = null;
  let loading = true;
  let error = '';
  let actionError = '';
  let editing: Source | null = null;
  let adding = false;
  let opener: HTMLElement | null = null;
  let switchingOff: Source | null = null;
  let removing: RemoveState | null = null;
  let busy = false;

  async function load() {
    loading = true; error = '';
    try { list = await getSources(); }
    catch (reason) { error = reason instanceof Error ? reason.message : String(reason); }
    finally { loading = false; }
  }
  function open(source: Source | null, event?: MouseEvent) {
    opener = event?.currentTarget instanceof HTMLElement ? event.currentTarget : document.activeElement as HTMLElement | null;
    editing = source; adding = source === null;
  }
  async function close() {
    editing = null; adding = false;
    await tick(); opener?.focus(); opener = null;
  }
  function changed(next: SourceList) { list = next; actionError = ''; }
  function errorAtList(reason: unknown) {
    const message = reason instanceof Error ? reason.message : String(reason);
    if (!(reason instanceof SourceClientError)) { actionError = message; return; }
    const lead: Record<string, string> = {
      order_locked: 'This order is locked by an environment variable. ',
      invalid_order: 'The source list changed while it was being ordered. ',
      too_many_sources: 'There are too many sources to reorder. ',
      revision_changed: 'The sources changed elsewhere. Reload them and try again. ',
      precondition_required: 'Reload the sources before changing one. '
    };
    actionError = `${lead[reason.code] ?? ''}${message}`;
  }
  async function replace(source: Source, patch: Partial<SourceDraft>) {
    if (!list) return;
    busy = true; actionError = '';
    try {
      const result = await updateSource({ ...draftFrom(source), ...patch }, list.etag);
      const item = result.item ?? ({ ...source, ...patch } as Source);
      list = { ...list, etag: result.etag, items: result.items ?? list.items.map((entry) => entry.id === item.id ? item : entry) };
    } catch (reason) { errorAtList(reason); }
    finally { busy = false; }
  }
  async function toggle(source: Source) {
    if (source.enabled) { switchingOff = source; return; }
    await replace(source, { enabled: true });
  }
  async function confirmOff() {
    const source = switchingOff;
    switchingOff = null;
    if (source) await replace(source, { enabled: false });
  }
  async function move(source: Source, offset: number) {
    if (!list) return;
    const ordered = list.items.filter((item) => !item.builtin);
    const from = ordered.findIndex((item) => item.id === source.id), to = from + offset;
    if (from < 0 || !ordered[to]) return;
    [ordered[from], ordered[to]] = [ordered[to], ordered[from]];
    busy = true; actionError = '';
    try {
      const result = await reorderSources(ordered.map((item) => item.id), list.etag);
      const byID = new Map((result.items ?? ordered).map((item) => [item.id, item]));
      list = { ...list, etag: result.etag, items: [list.items.find((item) => item.builtin)!, ...ordered.map((item) => byID.get(item.id) ?? item)] };
      await tick();
      const label = `Move ${source.name} ${offset < 0 ? 'up' : 'down'}`;
      [...document.querySelectorAll<HTMLButtonElement>('button[aria-label]')].find((button) => button.ariaLabel === label && !button.disabled)?.focus();
    } catch (reason) { errorAtList(reason); }
    finally { busy = false; }
  }
  async function askRemove(source: Source) {
    let queued = 0, revision = '';
    try {
      const queue = await getQueue();
      queued = queue.entries.filter((entry) => entry.source === source.id).length;
      revision = queue.revision;
    } catch (reason) { actionError = reason instanceof Error ? reason.message : String(reason); }
    removing = { source, queued, revision, choice: 'keep', error: '' };
  }
  async function confirmRemove() {
    if (!list || !removing) return;
    const current = removing;
    busy = true; current.error = '';
    try {
      const result = await removeSource(current.source.id, list.etag, current.queued ? { queued: current.choice, queue_revision: current.revision } : undefined);
      list = { ...list, etag: result.etag, items: result.items ?? list.items.filter((item) => item.id !== current.source.id) };
      removing = null; await close();
    } catch (reason) {
      if (reason instanceof SourceClientError && reason.code === 'queued_prompts') {
        current.queued = Math.max(1, current.queued); current.revision = reason.queueRevision || current.revision;
        current.error = 'Choose what to do with the queued prompts.';
      } else if (reason instanceof SourceClientError && reason.code === 'queue_changed') {
        current.revision = reason.queueRevision || current.revision;
        current.error = `The queue changed. ${reason.message}`;
      } else current.error = reason instanceof Error ? reason.message : String(reason);
      removing = current;
    } finally { busy = false; }
  }
  onMount(load);
  $: ordered = list?.items ?? [];
  $: movable = ordered.filter((source) => !source.builtin);
</script>

<div class="min-w-0">
  {#if loading}<p class="py-12 text-center text-muted" role="status">Loading sources…</p>
  {:else if error}<div class="mt-5 rounded-panel border border-bad/40 bg-bad/10 p-4" role="alert"><p class="font-semibold">The sources could not be read.</p><p class="mt-1 break-words text-muted">{error} Nothing was changed.</p><div class="mt-3"><Button label="Try again" onclick={load} /></div></div>
  {:else if list}
    <div class="mt-5 flex flex-wrap items-start gap-3"><div class="min-w-[220px] flex-1"><p class="text-muted">Places where prompts wait. Answers can go back to the place they came from.</p></div>{#if list.items.length > 1}<Button label="Add source" variant="primary" onclick={(event) => open(null, event)}><Icon name="plus" /></Button>{/if}</div>
    {#if actionError}<p class="mt-4 rounded-panel border border-bad/40 bg-bad/10 p-3 text-bad" role="alert">{actionError}</p>{/if}
    {#if list.items.length === 1}
      <Empty title="Prompts come from the share only" description="Add another shared folder or object store, and its files will appear under Prompts › Waiting."><Button label="Add source" variant="primary" onclick={(event) => open(null, event)}><Icon name="plus" /></Button></Empty>
    {:else}
      <ol class="mt-5 divide-y divide-line overflow-hidden rounded-panel border border-line" aria-label="Sources">
        {#each ordered as source (source.id)}
          {@const index = movable.findIndex((item) => item.id === source.id)}
          <li class:opacity-60={!source.enabled} class="grid min-w-0 grid-cols-[auto_minmax(0,1fr)_auto] gap-x-2 gap-y-2 bg-ink-850 p-3 tab:grid-cols-[48px_minmax(180px,1fr)_52px_80px_100px_104px_auto] tab:items-center tab:gap-y-3">
            <div class="row-span-4 flex w-9 flex-col tab:row-span-1 tab:w-auto tab:flex-row">{#if !source.builtin}<button type="button" class="btn-icon" aria-label={`Move ${source.name} up`} disabled={busy || index === 0} on:click={() => move(source, -1)}><span aria-hidden="true">↑</span></button><button type="button" class="btn-icon" aria-label={`Move ${source.name} down`} disabled={busy || index === movable.length - 1} on:click={() => move(source, 1)}><span aria-hidden="true">↓</span></button>{/if}</div>
            <button type="button" class="min-w-0 text-left" aria-label={`Open ${source.name}`} on:click={(event) => open(source, event)}><span class="flex min-w-0 flex-wrap items-center gap-x-2"><span class="truncate font-semibold">{source.name}</span><span class="font-mono text-[11px] text-faint">{source.id}</span></span><span class="mt-0.5 block truncate font-mono text-[11.5px] text-muted">{source.kind === 'folder' ? 'Folder' : 'Bucket'} · {String(source.fields.path ?? source.fields.bucket ?? '')}</span></button>
            <button type="button" role="switch" aria-label={`${source.name} on`} aria-checked={source.enabled} disabled={busy || source.builtin} class="group inline-grid h-9 w-11 place-items-center rounded-ctl" on:click={() => toggle(source)}><span class="flex h-[18px] w-8 items-center rounded-full border border-line-strong bg-ink-700 p-[2px] group-aria-checked:border-accent/50 group-aria-checked:bg-accent/25"><span class="size-3 rounded-full bg-faint transition-transform group-aria-checked:translate-x-[14px] group-aria-checked:bg-accent"></span></span></button>
            <label class="col-start-2 row-start-2 flex items-center gap-2 tab:col-start-auto tab:row-start-auto"><button type="button" role="switch" aria-label={`Run files of ${source.name} by name`} aria-checked={source.schedule_by_name} disabled={busy || source.builtin || !source.enabled} class="group inline-grid h-9 w-11 flex-none place-items-center rounded-ctl" on:click={() => replace(source, { schedule_by_name: !source.schedule_by_name })}><span class="flex h-[18px] w-8 items-center rounded-full border border-line-strong bg-ink-700 p-[2px] group-aria-checked:border-accent/50 group-aria-checked:bg-accent/25"><span class="size-3 rounded-full bg-faint transition-transform group-aria-checked:translate-x-[14px] group-aria-checked:bg-accent"></span></span></button><span class="text-[11.5px] text-faint">By name</span></label>
            <div class="col-start-2 row-start-3 flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 text-[12px] tab:col-start-auto tab:row-start-auto"><span class="st"><i class={`dot ${source.status.health === 'ok' ? 'bg-ok' : source.status.health === 'slow' ? 'bg-warn' : source.status.health === 'down' ? 'bg-bad' : 'bg-faint'}`}></i>{healthLabel(source.status)}</span><span class="text-faint">{relativeAge(source.status.last_read_at)}</span></div>
            <div class="col-span-2 col-start-2 row-start-4 flex flex-wrap gap-x-3 text-[11.5px] text-faint tab:col-span-1 tab:col-start-auto tab:row-start-auto tab:block"><span>{source.status.waiting ?? 0} waiting</span>{#if source.status.copies_waiting}<span class="tab:block">{plural(source.status.copies_waiting, 'answer')} to copy</span>{/if}</div>
            <button type="button" class="btn-quiet col-start-3 row-start-2 tab:col-start-auto tab:row-start-auto" aria-label={`Edit ${source.name}`} on:click={(event) => open(source, event)}>Edit</button>
          </li>
        {/each}
      </ol>
      <p class="mt-3 text-[12px] text-muted"><b class="text-fg">The arrows</b> order sources on Prompts. They do not decide what runs first.</p>
    {/if}
    <p class="mt-5 break-words text-[12px] text-faint">Sources are saved in <span class="font-mono text-muted">{list.saved_in}</span>. Keep that configuration folder on private storage; sources and keys are kept across restarts and reinstalls.</p>
  {/if}
</div>

{#if list && (editing || adding)}<SourceSheet {list} source={editing} onclose={close} onlist={changed} onremove={askRemove} />{/if}

{#if switchingOff}<div class="fixed inset-0 z-[60] grid place-items-center bg-black/60 p-4"><div class="float w-full max-w-[440px] p-4" role="alertdialog" aria-modal="true" aria-label={`Switch off ${switchingOff.name}?`}><h2 class="font-semibold">Switch off {switchingOff.name}?</h2><p class="mt-2 text-muted">Its files will no longer be listed or taken. Waiting answer copies are held here and continue when the source is on again. An active copy can finish.</p>{#if switchingOff.status.copies_waiting}<p class="mt-3 text-warn">{plural(switchingOff.status.copies_waiting, 'answer')} waiting to copy will be held.</p>{/if}<div class="mt-4 flex justify-end gap-2"><button type="button" class="btn" on:click={() => switchingOff = null}>Keep it on</button><button type="button" class="btn-primary" on:click={confirmOff}>Switch off</button></div></div></div>{/if}

{#if removing}<div class="fixed inset-0 z-[70] grid place-items-center bg-black/60 p-4"><div class="float w-full max-w-[460px] p-4" role="alertdialog" aria-modal="true" aria-label={`Remove ${removing.source.name}?`}><h2 class="font-semibold">Remove {removing.source.name}?</h2><p class="mt-2 text-muted">NightAgent forgets this source and its keys. Nothing in the source is deleted.</p>{#if removing.queued}<fieldset class="mt-4"><legend class="font-semibold">{plural(removing.queued, 'prompt')} queued from it</legend><label class="mt-3 flex gap-2"><input type="radio" name="queued-source-prompts" checked={removing.choice === 'keep'} on:change={() => removing && (removing.choice = 'keep')}><span><b>Let them run</b><span class="block text-[12px] text-muted">The queue keeps its copies. Their answers stay local.</span></span></label><label class="mt-3 flex gap-2"><input type="radio" name="queued-source-prompts" checked={removing.choice === 'drop'} on:change={() => removing && (removing.choice = 'drop')}><span><b>Take them out</b><span class="block text-[12px] text-muted">The original waiting files remain in the source.</span></span></label></fieldset>{/if}{#if removing.source.status.copies_waiting}<p class="mt-3 text-warn">Outstanding answer copies will be skipped, but remain readable in NightAgent.</p>{/if}{#if removing.error}<p class="mt-3 rounded-panel border border-bad/40 bg-bad/10 p-3 text-bad" role="alert">{removing.error}</p>{/if}<div class="mt-5 flex justify-end gap-2"><button type="button" class="btn" on:click={() => removing = null}>Keep the source</button><button type="button" class="btn-primary" disabled={busy} on:click={confirmRemove}>Remove source</button></div></div></div>{/if}
