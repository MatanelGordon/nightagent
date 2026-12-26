<script lang="ts">
  import { onMount, tick } from 'svelte';
  import {
    deletePrompt, findSource, readPrompt, savePrompt, sourceLabel, sourcePlace, swapPrompts, QueueClientError,
    type SourceBlock, type WaitingItem, type WaitingList
  } from '../../../lib/queue';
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

  export let waiting: WaitingList | null = null;
  export let loading = false;
  export let error = '';
  export let errorCode = '';
  export let source = '';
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
      if (waiting && error && !sources.length) notify({ tone: 'error', text: 'Waiting files could not be updated. Try again or check the Logs page.', key: 'load:waiting' });
      else if (!error) resolve('load:waiting');
    }
  }

  // Every field is named here, so a legacy-mode $: reruns on each keystroke (a call to content() would hide them).
  $: dirty = selected !== '' && compose(frontMatter, model, maxRetries, timeout, workdir, body) !== originalContent;
  $: timeoutError = refusedTimeout || (savedOptions?.timeout === timeout ? '' : timeoutProblem(timeout));
  $: retriesError = refusedRetries || (savedOptions?.retries === maxRetries ? '' : retriesProblem(maxRetries));
  $: editing = selected !== '';
  $: visible = (waiting?.items ?? []).filter((item) => `${item.name}\n${item.title}`.toLowerCase().includes(filter.trim().toLowerCase()));

  $: if (source !== shownSource) leaveSource(source);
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

  function optionValue(value: string) {
    const scalar = value.replace(/\s+#.*$/, '').trim();
    return /^(null|~)$/i.test(scalar) ? '' : scalar.replace(/^(['"])(.*)\1$/, '$2');
  }
  function timeoutProblem(value: string) {
    const duration = optionValue(value);
    if (!duration) return '';
    return /^(?:\+)?(?:(?:\d+(?:\.\d*)?|\.\d+)(?:ns|us|µs|μs|ms|s|m|h))+$/.test(duration) && /[1-9]/.test(duration)
      ? '' : 'Timeout must be a positive duration, such as 25m or 1h15m.';
  }
  function retriesProblem(value: string) {
    const count = optionValue(value);
    const number = Number(count.replace(/_/g, ''));
    return (!count || /\d/.test(count)) && Number.isInteger(number) && number >= 0 ? '' : 'Max retries must be zero or a positive whole number.';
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

  async function edit(item: WaitingItem) {
    if (dirty) { message = 'Save or discard the open draft before editing another prompt.'; return; }
    if (moving) { message = 'Wait until the new order is saved, then open a file.'; return; }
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
    selected = '';
    originalContent = '';
    deleteOpen = false;
    message = 'Waiting file deleted.';
    await onrefresh();
  });

  const scheduleAll = () => act(async (current) => {
    const count = await onimport();
    if (current()) message = count ? `${plural(count, 'file')} added to the chain by name.` : 'No file was added: none here has a name such as 1a-plan.md that is not in the chain yet.';
  });

  // runNow starts this file alone, as it was last saved.
  const runNow = (item: WaitingItem) => requestLeave(() => {
    selected = '';
    void act(async () => {
      const run = await runImmediately({ source, file: item.name });
      if (pageActive()) openRun(run);
    }, (caught) => startProblem(caught).text);
  });

  // A deletion that was asked for cannot be called off.
  function closeDelete() { if (!saving) deleteOpen = false; }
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

<svelte:window on:click|capture={interceptNavigation} on:keydown={(event) => { if (event.key === 'Escape') { closeDelete(); cancelLeave(); } }} />

<section class="mt-5" aria-labelledby="waiting-heading" aria-busy={loading}>
  <div class="flex flex-wrap items-start gap-3">
    <div class="min-w-0 flex-1"><h2 id="waiting-heading" class="font-display text-[20px] font-bold tracking-tight">Waiting files</h2><p class="mt-1 text-[13px] text-muted">A file marked Draft waits in its source. Nothing runs it until you choose when.</p></div>
    {#if waiting?.by_name && !block}<div class="flex flex-col items-end gap-1"><button type="button" class="btn" disabled={saving || noRun !== ''} aria-describedby={noRun ? 'schedule-all-reason' : undefined} on:click={scheduleAll}>Add all by name</button>{#if noRun}<p id="schedule-all-reason" class="text-right text-[12px] text-muted">{noRun}</p>{/if}</div>{/if}
  </div>
  {#if fault && !waiting?.by_name}<p class="mt-3 text-warn">{fault}</p>{/if}
  {#if editorError}<p class="mt-4 rounded-panel border border-bad/40 bg-bad/10 px-4 py-3 text-bad" role="alert">{editorError}</p>{/if}
  {#if message}<p class="mt-3 text-[12px] text-muted" role="status">{message}</p>{/if}
  {#if waiting?.by_name}<p class="mt-3 rounded-ctl border border-info/30 bg-info/10 px-3 py-2 text-[12px] text-muted">{source ? 'Files here also run by their names at each start. Adding one to the chain here does not run it twice.' : 'Files here run by their names at each start (Settings › Working hours).'}</p>{/if}
  {#if readOnly && !block}<p class="mt-3 rounded-ctl border border-line bg-ink-800 px-3 py-2 text-[12px] text-muted">Read only: you can add these files to the chain, but not edit or delete them here.</p>{/if}

  <div class="mt-4 flex flex-wrap items-center gap-2">
    {#if sources.length}<SourcePicker {sources} value={source} shownCount={waiting?.items.length} onpick={onpicksource} />
    {:else}<Segmented label="Waiting source" value={source || 'inbox'} options={[{ value: 'inbox', label: 'inbox' }]} />{/if}
    <label class="relative min-w-[190px] flex-1"><span class="sr-only">Filter waiting files</span><input class="input" bind:value={filter} placeholder="Filter by name or first line"></label>
  </div>

  {#if sources.length}<SourceNotice {sources} id={source} {block} listed={waiting !== null} {loading} {error} {errorCode} onrefresh={onrelist} />{/if}

  {#if block && selected}<p class="mt-3 rounded-ctl border border-line bg-ink-800 px-3 py-2 text-[12px] text-muted" role="status"><span class="font-mono text-fg">{selected}</span> is still open below{dirty ? ', with your changes' : ''}.</p>{/if}

  <!-- An open prompt stays on screen whatever a later read says about its list or its source. -->
  {#if selected === '' && sources.length && !waiting}<!-- SourceNotice says why there is no list. -->
  {:else if selected === '' && loading && !waiting}<p class="py-12 text-center text-muted" role="status">Loading waiting files…</p>
  {:else if selected === '' && error && !sources.length && !waiting}<div class="mt-4 rounded-panel border border-bad/40 bg-bad/10 px-4 py-3" role="alert"><p class="text-bad">{error}</p><button type="button" class="btn mt-3" on:click={onrefresh}>Try again</button></div>
  {:else if sources.length && visible.length === 0 && selected === ''}<Empty title={filter.trim() ? 'No file matches' : `Nothing waits in ${label}`} description={filter.trim() ? 'Try another word.' : place ? `Put a Markdown file into ${place}.` : 'Put a Markdown file into it, or use Add a prompt.'} />
  {:else if selected === '' && visible.length === 0}<Empty title="No waiting files" description="Drop a Markdown file here or use Add a prompt." />
  {:else}
    <div class="-mx-4 mt-4 desk:grid desk:h-[calc(100dvh-220px)] desk:grid-cols-[minmax(340px,430px)_minmax(0,1fr)] tab:-mx-6">
      <ul bind:this={listElement} class:hidden={selected !== ''} class="min-w-0 overflow-y-auto desk:!block desk:border-r desk:border-line" aria-label="Waiting files">
        {#each visible as item (item.name)}
          <WaitingRow {item} state={waitingState(item, next)} byName={!!waiting?.by_name} busy={saving || !!fault} onedit={() => edit(item)} onrun={() => runNow(item)} onschedule={() => onschedule(item)}>
            {#if ordered && /^0*\d+[a-z][-_]/i.test(item.name)}<span class="flex gap-1"><button type="button" class="btn-icon disabled:opacity-40" aria-label={`Move ${item.name} earlier`} title="Earlier in its chain" disabled={readOnly || saving || dirty || !neighbour(item, -1)} on:click={() => move(item, -1)}>↑</button><button type="button" class="btn-icon disabled:opacity-40" aria-label={`Move ${item.name} later`} title="Later in its chain" disabled={readOnly || saving || dirty || !neighbour(item, 1)} on:click={() => move(item, 1)}>↓</button></span>{/if}
          </WaitingRow>
        {/each}
      </ul>

      {#if selected}
        <section class="flex min-w-0 flex-col desk:min-h-0" aria-labelledby="prompt-editor-title">
          <header class="flex min-h-14 items-center gap-2 border-b border-line px-4 py-2 tab:px-6"><button type="button" class="btn-icon desk:hidden" aria-label="Back to waiting files" on:click={() => requestLeave(() => selected = '')}>←</button><div class="min-w-0 flex-1"><h3 id="prompt-editor-title" class="truncate font-mono text-[14px] font-medium">{selected}</h3><p class="st"><i class={`dot ${dirty ? 'bg-accent' : 'bg-ok'}`}></i>{readOnly ? 'Read only' : dirty ? 'Unsaved changes' : 'Saved'}</p></div><button type="button" class="btn-quiet disabled:opacity-50" disabled={readOnly} on:click={() => deleteOpen = true}>Delete</button><button type="button" class="btn-primary" disabled={!dirty || saving || readOnly || !!timeoutError || !!retriesError} on:click={save}>Save</button></header>
          <div class="min-h-0 flex-1 space-y-4 overflow-y-auto px-4 py-4 tab:px-6">
            <div class="grid gap-3 tab:grid-cols-2 desk:max-w-[680px] desk:grid-cols-4"><label class="field"><span class="label">Model</span><input class="input mt-1 font-mono" readonly={readOnly} bind:value={model} placeholder="Harness default"></label><div class="field"><label class="label" for="prompt-retries">Max retries</label><input id="prompt-retries" class="input mt-1 font-mono" inputmode="numeric" readonly={readOnly} bind:value={maxRetries} on:input={() => refusedRetries = ''} aria-invalid={retriesError ? 'true' : undefined} aria-describedby={retriesError ? 'prompt-retries-error' : undefined}>{#if retriesError}<p id="prompt-retries-error" class="mt-1 text-[12px] text-bad" role="alert">{retriesError}</p>{/if}</div>
            <div class="field"><label class="label" for="prompt-timeout">Timeout</label><input id="prompt-timeout" class="input mt-1 font-mono" readonly={readOnly} bind:value={timeout} placeholder="Harness default" on:input={() => refusedTimeout = ''} aria-invalid={timeoutError ? 'true' : undefined} aria-describedby={timeoutError ? 'prompt-timeout-error' : undefined}>{#if timeoutError}<p id="prompt-timeout-error" class="mt-1 text-[12px] text-bad" role="alert">{timeoutError}</p>{/if}</div><label class="field"><span class="label">Working folder</span><input class="input mt-1 font-mono" readonly={readOnly} bind:value={workdir} placeholder="Harness default"></label></div>
            <div class="flex items-center justify-between gap-3"><Segmented label="Editor view" value={view} options={[{ value: 'write', label: 'Write' }, { value: 'preview', label: 'Preview' }]} onchange={(next) => view = next as typeof view} /><span class="font-mono text-[11px] text-faint">Markdown · {plural(body.split(/\r?\n/).length, 'line')}</span></div>
            {#if view === 'write'}<label class="block"><span class="sr-only">Prompt text</span><textarea class="input min-h-[360px] resize-y bg-ink-950 py-3 font-mono text-[12.5px] leading-[1.75]" readonly={readOnly} bind:value={body} aria-label="Prompt text"></textarea></label>{:else}<section class="min-h-[360px] rounded-panel border border-line bg-ink-800 px-5 py-4 text-[14px] leading-[1.7] [&_blockquote]:border-l-2 [&_blockquote]:border-line-strong [&_blockquote]:pl-3 [&_code]:font-mono [&_h1]:text-xl [&_h2]:text-lg [&_h3]:font-semibold [&_p]:my-2" aria-label="Markdown preview">{@html markdown(body)}</section>{/if}
            {#if dirty}<button type="button" class="btn-quiet" on:click={discard}>Discard changes</button>{/if}
          </div>
        </section>
      {:else}<div class="hidden place-items-center text-muted desk:grid"><p>Select a waiting file to read or edit it.</p></div>{/if}
    </div>
  {/if}
</section>

{#if deleteOpen}<div class="fixed inset-0 z-40 grid place-items-center bg-black/60 p-4"><div class="float w-full max-w-[420px] p-4" role="alertdialog" aria-modal="true" aria-labelledby="delete-title"><h2 id="delete-title" class="text-[15px] font-semibold">Delete waiting file</h2><p class="mt-2 text-muted">Delete <span class="font-mono text-fg">{selected}</span> from {label}? A copy in the chain, if any, is unchanged.</p><div class="mt-4 flex justify-end gap-2"><button type="button" class="btn" disabled={saving} on:click={closeDelete}>Keep file</button><button type="button" class="btn-primary" disabled={saving} on:click={remove}>Delete</button></div></div></div>{/if}
{#if leaveOpen}<div class="fixed inset-0 z-50 grid place-items-center bg-black/60 p-4"><div class="float w-full max-w-[420px] p-4" role="alertdialog" aria-modal="true" aria-labelledby="leave-prompt-title"><h2 id="leave-prompt-title" class="text-[15px] font-semibold">Discard unsaved prompt changes?</h2><p class="mt-2 text-muted">Your edits to <span class="font-mono text-fg">{selected}</span> have not been saved.</p><div class="mt-4 flex justify-end gap-2"><button type="button" class="btn" on:click={cancelLeave}>Keep editing</button><button type="button" class="btn-primary" on:click={leave}>Discard and leave</button></div></div></div>{/if}
