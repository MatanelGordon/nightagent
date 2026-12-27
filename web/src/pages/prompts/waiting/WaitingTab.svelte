<script lang="ts">
  import Dialog from '../../../lib/ui/Dialog.svelte';
  import { onMount, tick } from 'svelte';
  import {
    deletePrompt, findSource, readPrompt, savePrompt, sourceLabel, sourcePlace, swapPrompts, QueueClientError,
    type SourceBlock, type WaitingItem, type WaitingList
  } from '../../../lib/queue';
  import { retriesProblem, timeoutProblem } from '../../../lib/queue/options';
  import { plural } from '../../../lib/format';
  import type { Source } from '../../../lib/sources';
  import { notify, resolve, resolveLoadsOnDestroy } from '../../../lib/notices';
  import { runImmediately, startProblem } from '../../../lib/runs';
  import { hasNextRun, noNextRun, noRunReason, runNowFault, unreadRun, waitingState, type NextRun } from '../../../lib/runs/hours';
  import { openRun } from '../../../lib/runs/open';
  import Empty from '../../../lib/ui/Empty.svelte';
  import Segmented from '../../../lib/ui/Segmented.svelte';
  import SourceNotice from '../SourceNotice.svelte';
  import SourcePicker from '../SourcePicker.svelte';
  import WaitingRow from './WaitingRow.svelte';
  import DraftOptions from './DraftOptions.svelte';

  export let waiting: WaitingList | null = null;
  export let loading = false;
  export let error = '';
  export let errorCode = '';
  export let source = '';
  export let name: string | undefined = undefined;
  export let onselect: ((name: string) => void) | undefined = undefined;
  // sources is empty when only the Inbox is configured; the page then has no picker and no source state.
  export let sources: Source[] = [];
  export let block: SourceBlock = '';
  export let next: NextRun = noNextRun;
  export let onpicksource: (id: string) => void = () => undefined;
  export let onrelist: () => Promise<void> = async () => undefined;
  export let onschedule: (item: WaitingItem) => void = () => undefined;
  export let onimport: () => Promise<number> = async () => 0;
  export let onrefresh: () => Promise<void> = async () => undefined;
  const pageActive = resolveLoadsOnDestroy('waiting');

  // editing tells the page that a prompt is open here.
  export let editing = false;

  let filter = '';
  let selected = '';
  let requested = '';
  let originalContent = '';
  let frontMatter = '';
  let body = '';
  let model = '';
  let maxRetries = '';
  let timeout = '';
  let workdir = '';
  let view: 'write' | 'preview' = 'write';
  let saving = false;
  let moving = false;
  let message = '';
  let editorError = '';
  let refusedTimeout = '';
  let refusedRetries = '';
  let savedOptions: { timeout: string; retries: string } | null = null;
  let deleteOpen = false;
  let leaveOpen = false;
  let pendingLeave: (() => void) | null = null;
  let shownSource = source;
  let editVersion = 0;
  let listElement: HTMLUListElement | undefined;
  let feedbackState = '';

  $: {
    const nextFeedback = `${waiting !== null}:${error}`;
    if (nextFeedback !== feedbackState) {
      feedbackState = nextFeedback;
      if (waiting && error && !sources.length) notify({ tone: 'error', text: 'Drafts could not be updated. Try again or check the Activity page.', key: 'load:waiting' });
      else if (!error) resolve('load:waiting');
    }
  }

  // Every field is named here, so a legacy-mode $: reruns on each keystroke (a call to content() would hide them).
  $: dirty = selected !== '' && compose(frontMatter, model, maxRetries, timeout, workdir, body) !== originalContent;
  $: timeoutError = refusedTimeout || (savedOptions?.timeout === timeout ? '' : timeoutProblem(timeout));
  $: retriesError = refusedRetries || (savedOptions?.retries === maxRetries ? '' : retriesProblem(maxRetries));
  $: editing = selected !== '';
  $: selectedItem = waiting?.items.find((item) => item.name === selected);
  $: visible = (waiting?.items ?? []).filter((item) => `${item.name}\n${item.title}`.toLowerCase().includes(filter.trim().toLowerCase()));

  $: if (source !== shownSource) leaveSource(source);
  $: syncSelection(name, source, waiting);
  $: current = findSource(source, sources);
  $: readOnly = !!current?.read_only;
  $: label = sources.length ? sourceLabel(source, sources) : 'the inbox';
  $: place = current ? sourcePlace(current, 'inbox') : '';
  $: fault = runNowFault(next);
  $: noRun = hasNextRun(next) ? '' : noRunReason(next) || unreadRun;
  $: ordered = !!waiting?.by_name && current?.kind === 'folder';

  // The open prompt, its messages and its late answers belong to the source that was shown.
  function leaveSource(next: string) {
    shownSource = next;
    requested = '';
    editVersion += 1;
    selected = '';
    originalContent = '';
    splitContent('');
    savedOptions = null;
    filter = '';
    message = '';
    editorError = '';
    saving = false;
    moving = false;
    deleteOpen = false;
  }

  function splitContent(value: string) {
    refusedRetries = '';
    refusedTimeout = '';
    const match = /^---\r?\n([\s\S]*?)\r?\n---(?:\r?\n|$)([\s\S]*)$/.exec(value);
    const front = match?.[1] ?? '';
    frontMatter = front;
    body = match?.[2] ?? value;
    model = /^model:\s*(.*)$/m.exec(front)?.[1]?.trim() ?? '';
    maxRetries = /^max_retries:\s*(.*)$/m.exec(front)?.[1]?.trim() ?? '';
    timeout = /^timeout:\s*(.*)$/m.exec(front)?.[1]?.trim() ?? '';
    workdir = /^workdir:\s*(.*)$/m.exec(front)?.[1]?.trim() ?? '';
  }

  function setFrontMatterField(front: string, key: string, value: string) {
    const lines = front ? front.split(/\r?\n/) : [];
    const index = lines.findIndex((line) => new RegExp(`^${key}:\\s*`).test(line));
    const current = index === -1 ? '' : lines[index].replace(new RegExp(`^${key}:\\s*`), '').trim();
    if (current === value) return front;
    if (index !== -1) {
      if (value === '') lines.splice(index, 1);
      else lines[index] = `${key}: ${value}`;
    } else if (value !== '') lines.push(`${key}: ${value}`);
    return lines.join('\n');
  }
  function compose(front: string, model: string, maxRetries: string, timeout: string, workdir: string, body: string) {
    front = setFrontMatterField(front, 'model', model);
    front = setFrontMatterField(front, 'max_retries', maxRetries);
    front = setFrontMatterField(front, 'timeout', timeout);
    front = setFrontMatterField(front, 'workdir', workdir);
    return front ? `---\n${front}\n---\n${body}` : body;
  }
  function content() { return compose(frontMatter, model, maxRetries, timeout, workdir, body); }

  function markdown(value: string) {
    const inline = (line: string) => line
      .replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
      .replace(/`([^`]+)`/g, '<code>$1</code>')
      .replace(/\*\*([^*]+)\*\*/g, '<strong>$1</strong>')
      .replace(/_([^_]+)_|\*([^*]+)\*/g, '<em>$1$2</em>');
    return value.split(/\r?\n/).map((line) => {
      const heading = /^(#{1,6})\s+(.+)$/.exec(line);
      if (heading) return `<h${heading[1].length}>${inline(heading[2])}</h${heading[1].length}>`;
      if (/^>\s?/.test(line)) return `<blockquote>${inline(line.replace(/^>\s?/, ''))}</blockquote>`;
      if (/^[-*]\s+/.test(line)) return `<p>• ${inline(line.replace(/^[-*]\s+/, ''))}</p>`;
      return line ? `<p>${inline(line)}</p>` : '<br>';
    }).join('');
  }

  function choose(item: WaitingItem) {
    if (item.name === selected) return;
    if (dirty) { message = 'Save or discard the open draft before editing another prompt.'; return; }
    if (moving) { message = 'Wait until the new order is saved, then open a prompt.'; return; }
    if (onselect) onselect(item.name);
    else void edit(item);
  }

  function closeEditor() {
    editVersion += 1;
    selected = '';
    originalContent = '';
    if (onselect) onselect('');
  }

  function syncSelection(name: string | undefined, from: string, list: WaitingList | null) {
    if (name === undefined) return;
    const address = JSON.stringify([from, name]);
    if (address === requested) return;
    if (!name) {
      requested = address;
      editVersion += 1;
      selected = '';
      originalContent = '';
      return;
    }
    if (!list) return;
    requested = address;
    const item = list.items.find((item) => item.name === name);
    if (item) void edit(item);
    else editorError = `Prompt ${name} is no longer available.`;
  }

  async function edit(item: WaitingItem) {
    editorError = '';
    const version = ++editVersion;
    try {
      const file = await readPrompt(source, item.name);
      if (version !== editVersion) return;
      selected = file.name;
      originalContent = file.content;
      splitContent(file.content);
      savedOptions = item.issue ? null : { timeout, retries: maxRetries };
      view = 'write';
      message = '';
    } catch (caught) { if (version === editVersion) editorError = problem(caught); }
  }

  function problem(caught: unknown) { return caught instanceof Error ? caught.message : String(caught); }

  // neighbour is the step of the same chain that runs just before or after this one.
  function neighbour(item: WaitingItem, step: -1 | 1) {
    const position = (name: string) => /^0*(\d+)([a-z])[-_]/i.exec(name);
    const own = position(item.name);
    if (!own) return undefined;
    const chain = (waiting?.items ?? [])
      .filter((other) => position(other.name)?.[2].toLowerCase() === own[2].toLowerCase())
      .sort((a, b) => Number(position(a.name)![1]) - Number(position(b.name)![1]));
    return chain[chain.findIndex((other) => other.name === item.name) + step];
  }

  async function move(item: WaitingItem, step: -1 | 1) {
    const other = neighbour(item, step);
    if (!other || saving) return;
    const from = source;
    // Both files get another name, so none of them stays open or is opened meanwhile.
    editVersion += 1;
    selected = '';
    originalContent = '';
    saving = true;
    moving = true;
    editorError = '';
    try {
      await swapPrompts(from, item.name, other.name);
      if (from !== source) return;
      moving = false;
      message = `${item.name} and ${other.name} changed places.`;
      await onrefresh();
      if (from !== source) return;
      await tick();
      const moved = item.name.replace(/^\d+/, /^\d+/.exec(other.name)![0]);
      const row = [...listElement?.children ?? []].find((element) => (element as HTMLElement).dataset.file === moved);
      row?.querySelector<HTMLButtonElement>('button')?.focus();
    } catch (caught) { if (from === source) editorError = problem(caught); }
    finally { if (from === source) { saving = false; moving = false; } }
  }

  // act does one thing with the source shown. Once another source is picked, its end changes nothing here.
  async function act(work: (current: () => boolean) => Promise<void>, explain = problem) {
    const from = source;
    const current = () => from === source;
    saving = true;
    editorError = '';
    message = '';
    try { await work(current); }
    catch (caught) { if (current()) editorError = explain(caught); }
    finally { if (current()) saving = false; }
  }

  const save = () => act(async (current) => {
    const name = selected, next = content();
    if (timeoutError || retriesError) return;
    const submittedTimeout = timeout, submittedRetries = maxRetries;
    try {
      await savePrompt(source, name, next);
    } catch (caught) {
      if (caught instanceof QueueClientError && caught.code === 'invalid_prompt' && current() && selected === name) {
        const { fields } = caught;
        if (fields?.timeout && timeout === submittedTimeout) { refusedTimeout = fields.timeout; return; }
        if (fields?.max_retries && maxRetries === submittedRetries) { refusedRetries = fields.max_retries; return; }
      }
      throw caught;
    }
    if (!current()) return;
    if (selected === name) {
      originalContent = next;
      savedOptions = { timeout: submittedTimeout, retries: submittedRetries };
    }
    message = 'Prompt saved.';
    await onrefresh();
  });

  const remove = () => act(async (current) => {
    await deletePrompt(source, selected);
    if (!current()) return;
    originalContent = content();
    closeEditor();
    deleteOpen = false;
    message = 'Draft deleted.';
    await onrefresh();
  });

  const scheduleAll = () => act(async (current) => {
    const count = await onimport();
    if (current()) message = count ? `${plural(count, 'prompt')} added to the queue by name.` : 'No prompt was added: none here has a name such as 1a-plan.md that is not in the queue yet.';
  });

  // runNow starts this file alone, as it was last saved.
  const runNow = (item: WaitingItem) => requestLeave(() => {
    closeEditor();
    void act(async () => {
      const run = await runImmediately({ source, file: item.name });
      if (pageActive()) openRun(run);
    }, (caught) => startProblem(caught).text);
  });

  // A deletion that was asked for cannot be called off.
  function closeDelete() { if (!saving) { deleteOpen = false; editorError = ''; } }
  function discard() { splitContent(originalContent); message = 'Draft discarded.'; }
  function beforeUnload(event: BeforeUnloadEvent) { if (dirty) event.preventDefault(); }
  export const isDirty = () => dirty;
  export function requestLeave(action: () => void) {
    if (!dirty) { action(); return; }
    pendingLeave = action;
    leaveOpen = true;
  }
  function interceptNavigation(event: MouseEvent) {
    if (!dirty || event.defaultPrevented || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    const anchor = (event.target as Element | null)?.closest<HTMLAnchorElement>('a[href^="#"]');
    if (!anchor || anchor.hash === window.location.hash) return;
    event.preventDefault();
    event.stopPropagation();
    requestLeave(() => { window.location.hash = anchor.hash; });
  }
  function cancelLeave() { pendingLeave = null; leaveOpen = false; }
  function leave() {
    originalContent = content();
    leaveOpen = false;
    const action = pendingLeave;
    pendingLeave = null;
    action?.();
  }

  onMount(() => {
    window.addEventListener('beforeunload', beforeUnload);
    return () => window.removeEventListener('beforeunload', beforeUnload);
  });
</script>

<svelte:window on:click|capture={interceptNavigation} />

<section class="mt-5" aria-labelledby="waiting-heading" aria-busy={loading}>
  <div class="flex flex-wrap items-start gap-3">
    <div class="min-w-0 flex-1"><h2 id="waiting-heading" class="font-display text-xl font-bold tracking-tight">Drafts</h2><p class="mt-1 text-sm text-muted">Drafts are prompts that are not queued. Pick one to edit, queue or run.</p></div>
    {#if waiting?.by_name && !block}<div class="flex flex-col items-end gap-1"><button type="button" class="btn" disabled={saving || noRun !== ''} aria-describedby={noRun ? 'schedule-all-reason' : undefined} on:click={scheduleAll}>Add all by name</button>{#if noRun}<p id="schedule-all-reason" class="text-right text-xs text-muted">{noRun}</p>{/if}</div>{/if}
  </div>
  {#if fault && !waiting?.by_name}<p class="mt-3 text-warn">{fault}</p>{/if}
  {#if editorError && !deleteOpen}<p class="mt-4 rounded-panel border border-bad/40 bg-bad/10 px-4 py-3 text-bad" role="alert">{editorError}</p>{/if}
  {#if message}<p class="mt-3 text-xs text-muted" role="status">{message}</p>{/if}
  {#if waiting?.by_name}<p class="mt-3 rounded-ctl border border-line bg-ink-800 px-3 py-2 text-xs text-muted">{source ? 'Prompts here also run by their names at each start. Adding one to the queue here does not run it twice.' : 'Prompts here run by their names at each start (Settings › Working hours).'}</p>{/if}
  {#if readOnly && !block}<p class="mt-3 rounded-ctl border border-line bg-ink-800 px-3 py-2 text-xs text-muted">Read only: you can add these prompts to the queue, but not edit or delete them here.</p>{/if}

  <div class="mt-4 flex flex-wrap items-center gap-2">
    {#if sources.length}<SourcePicker {sources} value={source} shownCount={waiting?.items.length} onpick={onpicksource} />
    {:else}<Segmented label="Draft location" value={source || 'inbox'} options={[{ value: 'inbox', label: 'inbox' }]} />{/if}
    <label class="relative min-w-[190px] flex-1"><span class="sr-only">Filter drafts</span><input class="input" bind:value={filter} placeholder="Filter by name or first line"></label>
  </div>

  {#if sources.length}<SourceNotice {sources} id={source} {block} listed={waiting !== null} {loading} {error} {errorCode} onrefresh={onrelist} />{/if}

  {#if block && selected}<p class="mt-3 rounded-ctl border border-line bg-ink-800 px-3 py-2 text-xs text-muted" role="status"><span class="font-mono text-fg">{selected}</span> is still open below{dirty ? ', with your changes' : ''}.</p>{/if}

  <!-- An open prompt stays on screen whatever a later read says about its list or its source. -->
  {#if selected === '' && sources.length && !waiting}<!-- SourceNotice says why there is no list. -->
  {:else if selected === '' && loading && !waiting}<p class="py-12 text-center text-muted" role="status">Loading drafts…</p>
  {:else if selected === '' && error && !sources.length && !waiting}<div class="mt-4 rounded-panel border border-bad/40 bg-bad/10 px-4 py-3" role="alert"><p class="text-bad">{error}</p><button type="button" class="btn mt-3" on:click={onrefresh}>Try again</button></div>
  {:else if sources.length && visible.length === 0 && selected === ''}<Empty title={filter.trim() ? 'No prompt matches' : `No drafts in ${label}`} description={filter.trim() ? 'Try another word.' : place ? `Put a Markdown prompt into ${place}.` : 'Put a Markdown prompt into it, or use Add a prompt.'} />
  {:else if selected === '' && visible.length === 0}<Empty title="No drafts" description="Drop a Markdown file here or use Add a prompt." />
  {:else}
    <div class="mt-4">
      <ul bind:this={listElement} class="min-w-0" aria-label="Drafts">
        {#each (selected ? (waiting?.items ?? []).filter((item) => item.name === selected) : visible) as item (item.name)}
          <WaitingRow {item} state={waitingState(item, next)} byName={!!waiting?.by_name} active={item.name === selected} onedit={() => choose(item)}>
            {#if !selected && ordered && /^0*\d+[a-z][-_]/i.test(item.name)}<span class="flex gap-1"><button type="button" class="btn-icon" aria-label={`Move ${item.name} earlier`} title="Earlier in its chain" disabled={readOnly || saving || dirty || !neighbour(item, -1)} on:click={() => move(item, -1)}>↑</button><button type="button" class="btn-icon" aria-label={`Move ${item.name} later`} title="Later in its chain" disabled={readOnly || saving || dirty || !neighbour(item, 1)} on:click={() => move(item, 1)}>↓</button></span>{/if}
          </WaitingRow>
        {/each}
      </ul>

      {#if selected}
        <section class="flex min-w-0 flex-col desk:min-h-0" aria-labelledby="prompt-editor-title">
          <header class="flex min-h-14 flex-wrap items-center gap-2 border-b border-line px-4 py-2 tab:px-6"><button type="button" class="btn-icon" aria-label="Back to drafts" on:click={() => requestLeave(closeEditor)}>←</button><div class="min-w-0 flex-1"><h3 id="prompt-editor-title" class="truncate font-mono text-sm font-medium">{selected}</h3><p class="st"><i class={`dot ${dirty ? 'bg-muted' : 'bg-ok'}`}></i>{readOnly ? 'Read only' : dirty ? 'Unsaved changes' : 'Saved'}</p></div>{#if selectedItem}
            {#if !selectedItem.issue}<button type="button" class="btn" disabled={saving || !!fault || !!block} on:click={() => selectedItem && runNow(selectedItem)}>Run now</button>{/if}
            <button type="button" class="btn-primary" disabled={saving || !!block} on:click={() => selectedItem && onschedule(selectedItem)}>Add to the queue…</button>
          {/if}<button type="button" class="btn-danger" disabled={readOnly || saving} on:click={() => deleteOpen = true}>Delete</button><button type="button" class="btn-primary" disabled={!dirty || saving || readOnly || !!timeoutError || !!retriesError} on:click={save}>Save</button></header>
          <div class="min-h-0 flex-1 space-y-4 overflow-y-auto px-4 py-4 tab:px-6">
            {#key selected}<DraftOptions bind:model bind:maxRetries bind:timeout bind:workdir {readOnly} {timeoutError} {retriesError} ontimeout={() => refusedTimeout = ''} onretries={() => refusedRetries = ''} />{/key}
            <div class="flex items-center justify-between gap-3"><Segmented label="Editor view" value={view} options={[{ value: 'write', label: 'Write' }, { value: 'preview', label: 'Preview' }]} onchange={(next) => view = next as typeof view} /><span class="font-mono text-xs text-faint">Markdown · {plural(body.split(/\r?\n/).length, 'line')}</span></div>
            {#if view === 'write'}<label class="block"><span class="sr-only">Prompt text</span><textarea class="input min-h-[360px] resize-y bg-ink-950 py-3 font-mono text-xs leading-[1.75]" readonly={readOnly} bind:value={body} aria-label="Prompt text"></textarea></label>{:else}<section class="min-h-[360px] rounded-panel border border-line bg-ink-800 px-5 py-4 text-sm leading-[1.7] [&_blockquote]:border-l-2 [&_blockquote]:border-line-strong [&_blockquote]:pl-3 [&_code]:font-mono [&_h1]:text-xl [&_h2]:text-lg [&_h3]:font-semibold [&_p]:my-2" aria-label="Markdown preview">{@html markdown(body)}</section>{/if}
            {#if dirty}<button type="button" class="btn-quiet" on:click={discard}>Discard changes</button>{/if}
          </div>
        </section>
      {/if}
    </div>
  {/if}
</section>

{#if deleteOpen}<Dialog title="Delete draft" cancel="Keep file" confirm="Delete" danger busy={saving} error={editorError} onclose={closeDelete} onconfirm={remove}><p class="mt-2 text-muted">Delete <span class="font-mono text-fg">{selected}</span> from {label}? A copy in the queue, if any, is unchanged.</p></Dialog>{/if}
{#if leaveOpen}<Dialog title="Discard unsaved prompt changes?" cancel="Keep editing" confirm="Discard and leave" danger onclose={cancelLeave} onconfirm={leave}><p class="mt-2 text-muted">Your edits to <span class="font-mono text-fg">{selected}</span> have not been saved.</p></Dialog>{/if}
