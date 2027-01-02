<script lang="ts">
  import { duration, relative } from '../../lib/format';
  import { onMount, tick } from 'svelte';
  import { readQueue } from '../../lib/page-reads';
  import { sourcePlace } from '../../lib/queue';
  import {
    SourceClientError, getSources, reorderSources, updateSource,
    type Source, type SourceDraft, type SourceList, type SourceMutation
  } from '../../lib/sources';
  import { notify, resolve, resolveLoadsOnDestroy } from '../../lib/notices';
  import Notice from '../../lib/ui/Notice.svelte';
  import Empty from '../../lib/ui/Empty.svelte';
  import Icon from '../../lib/ui/Icon.svelte';
  import Switch from '../../lib/ui/Switch.svelte';
  import RemoveSource from './RemoveSource.svelte';
  import SourcePool from './SourcePool.svelte';
  import SourceSheet from './SourceSheet.svelte';
  import SwitchOffSource from './SwitchOffSource.svelte';
  import { changeNote, draftFrom, healthDot, healthLabel, healthOf, plural, problemText, queuedFrom } from './source-utils';

  // onschedule shows Settings › Working hours, where the inbox's own "By name" is.
  export let onschedule: () => void = () => undefined;
  // onready tells that the first read ended and the list, or why there is none, is on screen.
  export let onready: () => void = () => undefined;
  const pageActive = resolveLoadsOnDestroy();

  // Below 800 px the two arrows are 44 px each, so their column is wider and the name gives the room.
  const columns = 'tab:grid-cols-[88px_minmax(118px,1fr)_48px_88px_116px_80px_48px] min-[800px]:grid-cols-[56px_minmax(150px,1fr)_48px_88px_116px_80px_48px]';
  let list: SourceList | null = null;
  let loading = true;
  let error = '';
  let sheet: { source: Source | null } | null = null;
  let switchingOff: { source: Source; queued: string[] | null; note?: string } | null = null;
  let removing: Source | null = null;
  let busy = false;
  let root: HTMLElement;

  async function load() {
    loading = true; error = '';
    try { const next = await getSources(); if (pageActive()) list = next; }
    catch (reason) { if (pageActive()) error = problemText(reason); }
    finally { if (pageActive()) loading = false; }
  }
  // reload keeps the list on screen while it reads.
  async function reload(): Promise<SourceList> {
    const latest = await getSources();
    if (pageActive()) list = latest;
    return latest;
  }
  async function readAgain() {
    if (busy) return;
    busy = true;
    try { await reload(); resolve('action:sources'); }
    catch (reason) {
      notify({ tone: 'error', text: 'The sources could not be read. Try again.', detail: actionDetail(reason), key: 'action:sources', action: { label: 'Read again', run: () => { void readAgain(); } } });
    }
    finally { busy = false; }
  }
  // After a conflict notSaved reads the list again and answers with the source as it is now, if it is still there.
  async function notSaved(reason: unknown, source: Source): Promise<{ live?: Source; note: string } | null> {
    const code = reason instanceof SourceClientError ? reason.code : '';
    if (!['revision_changed', 'precondition_required', 'invalid_order', 'not_found'].includes(code)) {
      notify({ tone: 'error', text: 'The source was not saved. Try again.', detail: actionDetail(reason), key: 'action:sources' });
      return null;
    }
    try {
      const latest = await reload();
      const live = latest.items.find((item) => item.id === source.id);
      const note = `Not saved: the sources changed elsewhere. ${live ? changeNote(source, live, latest) : `${source.name} was removed.`}`;
      notify({ tone: 'error', text: `The source was not saved because the list changed elsewhere.${live ? ' Look again, then try once more.' : ''}`, detail: note, key: 'action:sources' });
      return { live, note };
    } catch (again) {
      notify({ tone: 'error', text: 'The source was not saved, and the latest list could not be read.', detail: actionDetail(again), key: 'action:sources', action: { label: 'Read again', run: () => { void readAgain(); } } });
      return null;
    }
  }
  function begin() {
    if (busy || !list) return false;
    busy = true;
    return true;
  }
  const withItem = (current: SourceList, result: SourceMutation, item: Source): SourceList =>
    ({ ...current, etag: result.etag, items: result.items ?? current.items.map((entry) => entry.id === item.id ? item : entry) });

  const current = (id: string) => list?.items.find((item) => item.id === id);
  // What was clicked may be older than the list, for example after a question, so the change goes on top of the list.
  async function replace(clicked: Source, patch: Partial<SourceDraft>, done: string) {
    if (!begin() || !list) return null;
    const source = current(clicked.id) ?? clicked;
    try {
      const result = await updateSource({ ...draftFrom(source), ...patch }, list.etag);
      list = withItem(list, result, result.item ?? { ...source, ...patch });
      resolve('action:sources');
      notify({ tone: 'success', text: done, key: 'success:sources' });
      return null;
    } catch (reason) { return await notSaved(reason, source); }
    finally { busy = false; }
  }
  // After a conflict the question is put again, for the source as it is now.
  async function switchOff(source: Source) {
    const conflict = await replace(source, { enabled: false }, `${source.name} is off. Its files stay where they are.`);
    if (!conflict?.live?.enabled || !begin()) return;
    switchingOff = { source: conflict.live, queued: await queuedNow(conflict.live), note: conflict.note };
    busy = false;
  }
  // null when the chain could not be read; the dialog says so.
  async function queuedNow(source: Source): Promise<string[] | null> {
    try { return queuedFrom(await readQueue(), source); }
    catch { return null; }
  }
  async function toggle(source: Source) {
    if (!source.enabled) { await replace(source, { enabled: true }, `${source.name} is on.`); return; }
    if (!begin()) return;
    const queued = await queuedNow(source);
    busy = false;
    if (queued === null || queued.length || source.status.copies_waiting || source.status.copies_failed || source.status.publishing) switchingOff = { source, queued };
    else await switchOff(source);
  }
  function confirmOff() {
    const asked = switchingOff;
    switchingOff = null;
    if (asked) void switchOff(asked.source);
  }
  async function move(source: Source, offset: number) {
    if (!list) return;
    const order = list.items.filter((item) => !item.builtin);
    const from = order.findIndex((item) => item.id === source.id), other = order[from + offset];
    if (from < 0 || !other || !begin()) return;
    [order[from], order[from + offset]] = [other, source];
    try {
      const result = await reorderSources(order.map((item) => item.id), list.etag);
      list = { ...list, etag: result.etag, items: result.items ?? [...list.items.filter((item) => item.builtin), ...order] };
      resolve('action:sources');
      notify({
        tone: 'success',
        text: `Order saved: ${source.name} is now ${offset < 0 ? 'above' : 'below'} ${other.name}.`,
        key: 'success:sources',
        action: { label: 'Undo', run: () => { const latest = current(source.id); if (latest) void move(latest, -offset); } }
      });
      await tick();
      const arrows = [...root.querySelectorAll<HTMLButtonElement>('button[data-move]')].filter((button) => button.dataset.move === source.id && !button.disabled);
      (arrows.find((button) => button.dataset.by === String(offset)) ?? arrows[0])?.focus();
    } catch (reason) { await notSaved(reason, source); }
    finally { busy = false; }
  }

  // While a change of the list is being saved no sheet opens: it would start from the old values.
  function open(source: Source | null) { if (busy) return; sheet = { source }; }
  // What opened the sheet may be gone with the source, so the focus then goes to Add source.
  async function closeSheet() {
    sheet = null;
    await tick(); await tick();
    if (document.activeElement === document.body) root.querySelector<HTMLElement>('[data-add-source]')?.focus();
  }
  async function saved(result: SourceMutation, draft: SourceDraft) {
    if (!list) return;
    const source = current(draft.id);
    if (source) list = withItem(list, result, result.item ?? { ...source, ...draft, priority: draft.priority ?? source.priority });
    notify(source
      ? { tone: 'success', text: `${draft.name} was saved. It applies now, without a restart.`, key: 'success:sources' }
      : { tone: 'success', text: `${draft.name} was added.`, key: 'success:sources', link: { label: 'See its files', href: `#prompts/waiting/${encodeURIComponent(draft.id)}` } });
    // A new source can move the others, so their places are read instead of guessed.
    if (!source) await readAgain();
    await closeSheet();
  }
  async function removed(id: string, result: SourceMutation | null, note: string, queued: boolean) {
    if (list && result) list = { ...list, etag: result.etag, items: list.items.filter((item) => item.id !== id) };
    notify({ tone: 'success', text: note, key: 'success:sources', ...(queued ? { link: { label: 'See the queue', href: '#prompts/chain' } } : {}) });
    removing = null;
    await closeSheet();
  }
  onMount(() => { void load().then(tick).then(() => { if (pageActive()) onready(); }); });
  $: items = list?.items ?? [];
  $: movable = items.filter((source) => !source.builtin);
  $: down = items.filter((source) => healthOf(source) === 'down');

  function actionDetail(reason: unknown) { return problemText(reason); }
</script>

<div bind:this={root} class="min-w-0">
  {#if loading}<Empty title="Loading sources…" state="loading" />
  {:else if error}<Notice class="mt-5" action="Try again" onclick={load}><p class="font-semibold text-fg">The sources could not be read.</p><p class="mt-1 break-words text-muted">{error}. Nothing was changed.</p></Notice>
  {:else if list}
    <div class="mt-5 flex flex-wrap items-start gap-3"><p class="min-w-[220px] flex-1 text-muted">You add a file from any of them to the queue, and its answer goes back to where it came from.</p>{#if items.length > 1}<button type="button" class="btn" data-add-source on:click={() => open(null)}><Icon name="plus" />Add source</button>{/if}</div>
    {#each down as source (source.id)}<Notice role="status" class="mt-4 flex flex-wrap items-center gap-3"><p class="min-w-[200px] flex-1 break-words text-fg"><b>{source.name} is down.</b>{#if source.status.last_error}{' '}{problemText(source.status.last_error)}.{/if}{#if source.schedule_by_name}{' '}The next start skips it if it is still down.{/if}</p><button type="button" class="btn" aria-label={`Look into ${source.name}`} on:click={() => open(source)}>Look into it</button></Notice>{/each}
    {#if items.length === 1}
      <Empty title="Prompts come from the inbox only" description="Add a shared folder or an S3 bucket, and its prompts show up under Prompts › Drafts. Nothing changes for the inbox."><div class="mt-4"><button type="button" class="btn" data-add-source on:click={() => open(null)}><Icon name="plus" />Add source</button></div></Empty>
    {:else}
      <div class="mt-5 overflow-hidden rounded-panel border border-line">
      <div class={`hidden h-8 items-center gap-x-2 border-b border-line bg-ink-850 px-3 text-xs font-semibold uppercase tracking-wider text-faint tab:grid ${columns}`} aria-hidden="true"><span></span><span>Source</span><span>On</span><span>By name</span><span>Health</span><span>Files</span><span></span></div>
      <ol class="divide-y divide-line" aria-label="Sources" aria-busy={busy}>
        {#each items as source (source.id)}
          {@const index = movable.findIndex((item) => item.id === source.id)}
          {@const health = healthOf(source)}
          <li class={`grid min-w-0 grid-cols-[auto_minmax(0,1fr)_auto] gap-x-2 gap-y-2 bg-ink-850 p-3 tab:items-center tab:gap-y-3 ${columns}`}>
            <div class="row-span-4 flex w-9 flex-col tab:row-span-1 tab:w-auto tab:flex-row">{#if !source.builtin}<button type="button" class="btn-icon" data-move={source.id} data-by="-1" aria-label={`Move ${source.name} up`} disabled={index === 0} on:click={() => move(source, -1)}><span aria-hidden="true">↑</span></button><button type="button" class="btn-icon" data-move={source.id} data-by="1" aria-label={`Move ${source.name} down`} disabled={index === movable.length - 1} on:click={() => move(source, 1)}><span aria-hidden="true">↓</span></button>{/if}</div>
            <button type="button" class="min-w-0 text-left" aria-label={`Open ${source.name}`} on:click={() => open(source)}><span class="flex min-w-0 flex-wrap items-center gap-x-2"><span class="truncate font-semibold">{source.name}</span><span class="font-mono text-xs text-faint">{source.id}</span></span><span class="mt-0.5 block break-all text-xs text-muted">{#if source.builtin}Set in Folders & history{:else}{source.kind === 's3' ? 'Bucket' : 'Folder'} <span class="font-mono">{sourcePlace(source, 'inbox')}</span>{/if}</span></button>
            <div class="tab:-ml-1.5"><Switch label={`${source.name} on`} checked={source.enabled} disabled={!!source.environment.enabled} title={source.environment.enabled && `Set by ${source.environment.enabled}`} onchange={() => toggle(source)} /></div>
            <div class={`col-start-2 row-start-2 flex items-center gap-2 tab:col-start-auto tab:row-start-auto ${source.builtin ? '' : '-ml-1.5'}`}>{#if source.builtin}<button type="button" class="link text-xs" title="By name is set in Settings › Working hours" on:click={onschedule}>{source.schedule_by_name ? 'On' : 'Off'} · Working hours</button><span class="text-xs text-faint tab:hidden">By name</span>{:else}<Switch label={`Run files of ${source.name} by name`} checked={source.schedule_by_name} disabled={!source.enabled || !!source.environment.schedule_by_name} title={source.environment.schedule_by_name && `Set by ${source.environment.schedule_by_name}`} onchange={(on) => replace(source, { schedule_by_name: on }, on ? `Each start now also takes files of ${source.name} by their names.` : `Files of ${source.name} now wait until you schedule them.`)} /><span class="text-xs text-faint tab:hidden">By name</span>{/if}</div>
            <div class="col-start-2 row-start-3 flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 text-xs tab:col-start-auto tab:row-start-auto"><span class="st"><i class={`dot ${healthDot(health)}`}></i>{healthLabel(health)}</span>{#if health === 'slow' && source.status.last_read_ms !== undefined}<span class="text-faint">took {duration(source.status.last_read_ms)}</span>{/if}{#if health !== 'unknown'}<span class="text-faint">{relative(source.status.last_read_at) || 'never'}</span>{/if}{#if source.status.pool}<div class="w-full min-w-0"><SourcePool pool={source.status.pool} readOnly={source.read_only} /></div>{/if}</div>
            <div class="col-span-2 col-start-2 row-start-4 flex flex-wrap gap-x-3 text-xs text-faint tab:col-span-1 tab:col-start-auto tab:row-start-auto tab:block">{#if source.status.waiting !== undefined}<span>{source.status.waiting} waiting</span>{:else}<span class="hidden tab:inline" title="Not counted yet">—</span>{/if}{#if source.status.copies_waiting}<span class="tab:block">{plural(source.status.copies_waiting, 'answer')} to copy</span>{/if}</div>
            <button type="button" class="btn-quiet col-start-3 row-start-2 tab:col-start-auto tab:row-start-auto" aria-label={`Edit ${source.name}`} on:click={() => open(source)}>Edit</button>
          </li>
        {/each}
      </ol>
      </div>
      <p class="help mt-3"><b class="text-fg">The arrows</b> only order the sources on Prompts; they never decide what runs first. <b class="text-fg">By name</b>: each start also takes this source’s files by their names, such as 1a-plan.md. With it off, a file waits until you add it to the queue.</p>
    {/if}
    <p class="mt-5 break-words text-xs text-faint">Sources are saved in <span class="font-mono text-muted">{list.saved_in}</span>. Keep that configuration folder on private storage; sources and keys are kept across restarts and reinstalls.</p>
  {/if}
</div>

{#if list && sheet}<SourceSheet {list} source={sheet.source} onclose={closeSheet} onlist={(next) => list = next} onsaved={saved} onremove={(source) => removing = source} />{/if}
{#if switchingOff}<SwitchOffSource source={switchingOff.source} queued={switchingOff.queued} note={switchingOff.note} onclose={() => switchingOff = null} onconfirm={confirmOff} />{/if}
{#if list && removing}<RemoveSource {list} source={removing} onclose={() => removing = null} onreload={reload} onremoved={removed} />{/if}
