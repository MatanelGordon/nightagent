<script lang="ts">
  import { onMount } from 'svelte';
  import { requestJSON } from '../../../lib/api';
  import type { WaitingItem, WaitingList } from '../../../lib/queue';
  import Empty from '../../../lib/ui/Empty.svelte';
  import Segmented from '../../../lib/ui/Segmented.svelte';

  type PromptFile = { name: string; content: string };

  export let waiting: WaitingList | null = null;
  export let loading = false;
  export let error = '';
  export let source = '';
  export let onschedule: (item: WaitingItem) => void = () => undefined;
  export let onimport: () => Promise<void> = async () => undefined;
  export let onrefresh: () => Promise<void> = async () => undefined;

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
  let message = '';
  let editorError = '';
  let deleteOpen = false;
  let leaveOpen = false;
  let pendingLeave: (() => void) | null = null;

  // Every field is named here, so a legacy-mode $: reruns on each keystroke (a call to content() would hide them).
  $: dirty = selected !== '' && compose(frontMatter, model, maxRetries, timeout, workdir, body) !== originalContent;
  $: visible = (waiting?.items ?? []).filter((item) => `${item.name}\n${item.title}`.toLowerCase().includes(filter.trim().toLowerCase()));

  function splitContent(value: string) {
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

  function byNameLabel(name: string) {
    const match = /^0*(\d+)([a-z])[-_]/i.exec(name);
    return match ? `chain ${match[2].toLowerCase()}, step ${Number(match[1])}` : 'name does not select a chain';
  }

  async function edit(item: WaitingItem) {
    if (dirty) { message = 'Save or discard the open draft before editing another prompt.'; return; }
    editorError = '';
    try {
      const file = await requestJSON<PromptFile>(`prompts/${encodeURIComponent(item.name)}`);
      selected = file.name;
      originalContent = file.content;
      splitContent(file.content);
      view = 'write';
      message = '';
    } catch (caught) { editorError = caught instanceof Error ? caught.message : String(caught); }
  }

  async function save() {
    saving = true;
    editorError = '';
    try {
      const next = content();
      await requestJSON(`prompts/${encodeURIComponent(selected)}`, { method: 'PUT', body: { content: next, original: selected } });
      originalContent = next;
      message = 'Prompt saved.';
      await onrefresh();
    } catch (caught) { editorError = caught instanceof Error ? caught.message : String(caught); }
    finally { saving = false; }
  }

  async function remove() {
    saving = true;
    editorError = '';
    try {
      await requestJSON(`prompts/${encodeURIComponent(selected)}`, { method: 'DELETE' });
      selected = '';
      originalContent = '';
      deleteOpen = false;
      message = 'Waiting file deleted.';
      await onrefresh();
    } catch (caught) { editorError = caught instanceof Error ? caught.message : String(caught); }
    finally { saving = false; }
  }

  function discard() { splitContent(originalContent); message = 'Draft discarded.'; }
  function beforeUnload(event: BeforeUnloadEvent) { if (dirty) event.preventDefault(); }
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

<svelte:window on:click|capture={interceptNavigation} on:keydown={(event) => { if (event.key === 'Escape') { deleteOpen = false; cancelLeave(); } }} />

<section class="mt-5" aria-labelledby="waiting-heading" aria-busy={loading}>
  <div class="flex flex-wrap items-start gap-3">
    <div class="min-w-0 flex-1"><h2 id="waiting-heading" class="font-display text-[20px] font-bold tracking-tight">Waiting files</h2><p class="mt-1 text-[13px] text-muted">A file waits in its source until you schedule it.</p></div>
    {#if waiting?.by_name}<button type="button" class="btn" disabled={saving} on:click={async () => { saving = true; try { await onimport(); message = 'Waiting files scheduled by name.'; } finally { saving = false; } }}>Schedule all by name</button>{/if}
  </div>
  {#if error}<p class="mt-4 rounded-panel border border-bad/40 bg-bad/10 px-4 py-3 text-bad" role="alert">{error}</p>{/if}
  {#if editorError}<p class="mt-4 rounded-panel border border-bad/40 bg-bad/10 px-4 py-3 text-bad" role="alert">{editorError}</p>{/if}
  {#if message}<p class="mt-3 text-[12px] text-muted" role="status">{message}</p>{/if}
  {#if waiting?.by_name}<p class="mt-3 rounded-ctl border border-info/30 bg-info/10 px-3 py-2 text-[12px] text-muted">Files here run by their names at each start (Settings › Folders).</p>{/if}

  <div class="mt-4 flex flex-wrap items-center gap-2">
    <Segmented label="Waiting source" value={source || 'inbox'} options={[{ value: 'inbox', label: 'inbox' }]} />
    <label class="relative min-w-[190px] flex-1"><span class="sr-only">Filter waiting files</span><input class="input" bind:value={filter} placeholder="Filter by name or first line"></label>
  </div>

  {#if loading && !waiting}<p class="py-12 text-center text-muted" role="status">Loading waiting files…</p>
  {:else if visible.length === 0}<Empty title="No waiting files" description="Drop a Markdown file here or use Add a prompt." />
  {:else}
    <div class="-mx-4 mt-4 desk:grid desk:h-[calc(100dvh-220px)] desk:grid-cols-[minmax(340px,430px)_minmax(0,1fr)] tab:-mx-6">
      <ul class:hidden={selected !== ''} class="min-w-0 overflow-y-auto desk:!block desk:border-r desk:border-line" aria-label="Waiting files">
        {#each visible as item (item.name)}
          <li class="border-b border-line/60 px-4 py-3 tab:px-6">
            <div class="flex min-w-0 items-start gap-3">
              <button type="button" class="min-w-0 flex-1 text-left" aria-label={`Edit ${item.name}`} on:click={() => edit(item)}><span class="block truncate font-mono text-[13px]">{item.name}</span><span class:text-bad={item.issue} class="mt-0.5 block truncate text-[12px] text-muted">{item.issue || item.title || 'No first line'}</span><span class="mt-1 block text-[11px] text-faint">{item.bytes.toLocaleString()} bytes · {new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' }).format(new Date(item.modified))}{#if waiting?.by_name} · {byNameLabel(item.name)}{/if}</span></button>
              <div class="flex flex-col items-end gap-1"><button type="button" class="btn" on:click={() => onschedule(item)}>Schedule…</button>{#if item.queued}<span class="text-[11px] text-ok">copy queued</span>{/if}</div>
            </div>
          </li>
        {/each}
      </ul>

      {#if selected}
        <section class="flex min-w-0 flex-col desk:min-h-0" aria-labelledby="prompt-editor-title">
          <header class="flex min-h-14 items-center gap-2 border-b border-line px-4 py-2 tab:px-6"><button type="button" class="btn-icon desk:hidden" aria-label="Back to waiting files" on:click={() => requestLeave(() => selected = '')}>←</button><div class="min-w-0 flex-1"><h3 id="prompt-editor-title" class="truncate font-mono text-[14px] font-medium">{selected}</h3><p class="st"><i class={`dot ${dirty ? 'bg-accent' : 'bg-ok'}`}></i>{dirty ? 'Unsaved changes' : 'Saved'}</p></div><button type="button" class="btn-quiet" on:click={() => deleteOpen = true}>Delete</button><button type="button" class="btn-primary" disabled={!dirty || saving} on:click={save}>Save</button></header>
          <div class="min-h-0 flex-1 space-y-4 overflow-y-auto px-4 py-4 tab:px-6">
            <div class="grid gap-3 tab:grid-cols-2 desk:max-w-[680px] desk:grid-cols-4"><label class="field"><span class="label">Model</span><input class="input mt-1 font-mono" bind:value={model} placeholder="Harness default"></label><label class="field"><span class="label">Max retries</span><input class="input mt-1 font-mono" type="number" min="0" bind:value={maxRetries}></label><label class="field"><span class="label">Timeout</span><input class="input mt-1 font-mono" bind:value={timeout} placeholder="Harness default"></label><label class="field"><span class="label">Working folder</span><input class="input mt-1 font-mono" bind:value={workdir} placeholder="Harness default"></label></div>
            <div class="flex items-center justify-between gap-3"><Segmented label="Editor view" value={view} options={[{ value: 'write', label: 'Write' }, { value: 'preview', label: 'Preview' }]} onchange={(next) => view = next as typeof view} /><span class="font-mono text-[11px] text-faint">Markdown · {body.split(/\r?\n/).length} lines</span></div>
            {#if view === 'write'}<label class="block"><span class="sr-only">Prompt text</span><textarea class="input min-h-[360px] resize-y bg-ink-950 py-3 font-mono text-[12.5px] leading-[1.75]" bind:value={body} aria-label="Prompt text"></textarea></label>{:else}<section class="min-h-[360px] rounded-panel border border-line bg-ink-800 px-5 py-4 text-[14px] leading-[1.7] [&_blockquote]:border-l-2 [&_blockquote]:border-line-strong [&_blockquote]:pl-3 [&_code]:font-mono [&_h1]:text-xl [&_h2]:text-lg [&_h3]:font-semibold [&_p]:my-2" aria-label="Markdown preview">{@html markdown(body)}</section>{/if}
            {#if dirty}<button type="button" class="btn-quiet" on:click={discard}>Discard changes</button>{/if}
          </div>
        </section>
      {:else}<div class="hidden place-items-center text-muted desk:grid"><p>Select a waiting file to read or edit it.</p></div>{/if}
    </div>
  {/if}
</section>

{#if deleteOpen}<div class="fixed inset-0 z-40 grid place-items-center bg-black/60 p-4"><div class="float w-full max-w-[420px] p-4" role="alertdialog" aria-modal="true" aria-labelledby="delete-title"><h2 id="delete-title" class="text-[15px] font-semibold">Delete waiting file</h2><p class="mt-2 text-muted">Delete <span class="font-mono text-fg">{selected}</span> from the inbox? A queued copy, if any, is unchanged.</p><div class="mt-4 flex justify-end gap-2"><button type="button" class="btn" on:click={() => deleteOpen = false}>Keep file</button><button type="button" class="btn-primary" disabled={saving} on:click={remove}>Delete</button></div></div></div>{/if}
{#if leaveOpen}<div class="fixed inset-0 z-50 grid place-items-center bg-black/60 p-4"><div class="float w-full max-w-[420px] p-4" role="alertdialog" aria-modal="true" aria-labelledby="leave-prompt-title"><h2 id="leave-prompt-title" class="text-[15px] font-semibold">Discard unsaved prompt changes?</h2><p class="mt-2 text-muted">Your edits to <span class="font-mono text-fg">{selected}</span> have not been saved.</p><div class="mt-4 flex justify-end gap-2"><button type="button" class="btn" on:click={cancelLeave}>Keep editing</button><button type="button" class="btn-primary" on:click={leave}>Discard and leave</button></div></div></div>{/if}
