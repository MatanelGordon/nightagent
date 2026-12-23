<script lang="ts">
  import { onMount } from 'svelte';
  import { requestJSON } from '../../lib/api';
  import Empty from '../../lib/ui/Empty.svelte';
  import Icon from '../../lib/ui/Icon.svelte';
  import Segmented from '../../lib/ui/Segmented.svelte';
  import Tabs from '../../lib/ui/Tabs.svelte';

  type PromptOptions = { model?: string; max_retries?: number; timeout?: string; workdir?: string };
  type Prompt = { name: string; chain: string; order: number; slug: string; issue?: string; ignored?: boolean; options?: PromptOptions };
  type PromptFile = { name: string; content: string };

  export let title = 'Prompts';
  let prompts: Prompt[] = [];
  let loading = true;
  let error = '';
  let tab: 'queue' | 'waiting' | 'history' = 'queue';
  let addOpen = false;
  let selected = '';
  let originalContent = '';
  let body = '';
  let model = '';
  let maxRetries = '';
  let timeout = '';
  let workdir = '';
  let view: 'write' | 'preview' = 'write';
  let saving = false;
  let message = '';
  let deleteOpen = false;
  let dirty = false;
  let leaveOpen = false;
  let pendingHash = '';
  let poll: ReturnType<typeof setInterval> | undefined;

  $: {
    body;
    model;
    maxRetries;
    timeout;
    workdir;
    dirty = selected !== '' && content() !== originalContent;
  }
  $: groups = prompts.reduce<Record<string, Prompt[]>>((all, prompt) => {
    const chain = prompt.ignored ? 'ignored' : prompt.chain || 'default';
    (all[chain] ||= []).push(prompt);
    return all;
  }, {});

  function splitContent(value: string) {
    const match = /^---\r?\n([\s\S]*?)\r?\n---(?:\r?\n|$)([\s\S]*)$/.exec(value);
    const front = match?.[1] ?? '';
    body = match?.[2] ?? value;
    model = /^model:\s*(.*)$/m.exec(front)?.[1]?.trim() ?? '';
    maxRetries = /^max_retries:\s*(.*)$/m.exec(front)?.[1]?.trim() ?? '';
    timeout = /^timeout:\s*(.*)$/m.exec(front)?.[1]?.trim() ?? '';
    workdir = /^workdir:\s*(.*)$/m.exec(front)?.[1]?.trim() ?? '';
  }

  function content() {
    const front = [
      model && `model: ${model}`,
      maxRetries !== '' && `max_retries: ${maxRetries}`,
      timeout && `timeout: ${timeout}`,
      workdir && `workdir: ${workdir}`
    ].filter(Boolean);
    return front.length ? `---\n${front.join('\n')}\n---\n${body}` : body;
  }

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

  async function load(background = false) {
    if (!background) loading = true;
    try {
      prompts = await requestJSON<Prompt[]>('prompts');
      error = '';
    } catch (reason) {
      error = reason instanceof Error ? reason.message : String(reason);
    } finally {
      loading = false;
    }
  }

  async function edit(prompt: Prompt) {
    if (dirty) {
      message = 'Save or discard the open draft before editing another prompt.';
      return;
    }
    try {
      const file = await requestJSON<PromptFile>(`prompts/${encodeURIComponent(prompt.name)}`);
      selected = file.name;
      originalContent = file.content;
      splitContent(file.content);
      view = 'write';
      message = '';
    } catch (reason) {
      error = reason instanceof Error ? reason.message : String(reason);
    }
  }

  async function save() {
    saving = true;
    try {
      const next = content();
      await requestJSON(`prompts/${encodeURIComponent(selected)}`, { method: 'PUT', body: { content: next, original: selected } });
      originalContent = next;
      message = 'Prompt saved.';
      await load(true);
    } catch (reason) {
      error = reason instanceof Error ? reason.message : String(reason);
    } finally {
      saving = false;
    }
  }

  async function remove() {
    saving = true;
    try {
      await requestJSON(`prompts/${encodeURIComponent(selected)}`, { method: 'DELETE' });
      selected = '';
      originalContent = '';
      deleteOpen = false;
      message = 'Prompt deleted.';
      await load(true);
    } catch (reason) {
      error = reason instanceof Error ? reason.message : String(reason);
    } finally {
      saving = false;
    }
  }

  function discard() {
    splitContent(originalContent);
    message = 'Draft discarded.';
  }

  function beforeUnload(event: BeforeUnloadEvent) {
    if (dirty) event.preventDefault();
  }

  function interceptNavigation(event: MouseEvent) {
    if (!dirty || event.defaultPrevented || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    const anchor = (event.target as Element | null)?.closest<HTMLAnchorElement>('a[href^="#"]');
    if (!anchor || anchor.hash === window.location.hash) return;
    event.preventDefault();
    event.stopPropagation();
    pendingHash = anchor.hash;
    leaveOpen = true;
  }

  function leave() {
    originalContent = content();
    leaveOpen = false;
    window.location.hash = pendingHash;
  }

  onMount(() => {
    load();
    poll = setInterval(() => load(true), 6000);
    window.addEventListener('beforeunload', beforeUnload);
    return () => {
      if (poll) clearInterval(poll);
      window.removeEventListener('beforeunload', beforeUnload);
    };
  });
</script>

<svelte:window on:click|capture={interceptNavigation} on:keydown={(event) => { if (event.key === 'Escape') { deleteOpen = false; leaveOpen = false; } }} />

<section data-route="prompts" aria-label={title} class="min-w-0 px-4 py-5 tab:px-6 tab:py-6">
  <h1 class="sr-only">{title}</h1>
  <div class="flex flex-wrap items-end justify-between gap-3">
    <Tabs
      label="Prompt views"
      value={tab}
      tabs={[{ value: 'queue', label: 'Queue', count: prompts.length }, { value: 'waiting', label: 'Waiting' }, { value: 'history', label: 'History' }]}
      onchange={(next) => { tab = next as typeof tab; addOpen = false; }}
    />
    <button type="button" class="btn-primary" on:click={() => addOpen = true}><Icon name="plus" />Add a prompt</button>
  </div>

  {#if error}<p class="mt-4 rounded-panel border border-bad/40 bg-bad/10 px-4 py-3 text-bad" role="alert">{error}</p>{/if}
  {#if message}<p class="mt-3 text-[12px] text-muted" role="status">{message}</p>{/if}

  {#if addOpen}
    <Empty title="Add a prompt is coming next" description="The scheduler is being built here: choose a file, decide when it runs, then join or start a chain.">
      <button type="button" class="btn mt-4" on:click={() => addOpen = false}>Close</button>
    </Empty>
  {:else if tab === 'waiting'}
    <Empty title="No waiting-file browser yet" description="This slot will show waiting files from every configured source." />
  {:else if tab === 'history'}
    <Empty title="History is ready for its page" description="Past prompts, reruns and details will appear in this slot." />
  {:else if loading}
    <p class="py-12 text-center text-muted" role="status">Loading prompts…</p>
  {:else if prompts.length === 0}
    <Empty title="Queue is empty" description="The next run has no scheduled prompts." />
  {:else}
    <div class="-mx-4 mt-5 desk:grid desk:h-[calc(100dvh-146px)] desk:grid-cols-[minmax(300px,380px)_minmax(0,1fr)] tab:-mx-6">
      <section class:hidden={selected !== ''} class="min-w-0 overflow-y-auto desk:!block desk:border-r desk:border-line" aria-label="Next run queue">
        <div class="px-4 pb-3 tab:px-6">
          <h2 class="text-[13px] font-semibold">Next run <span class="font-normal text-faint">· {prompts.length} prompts</span></h2>
          <p class="mt-1 text-[12px] text-muted">Grouped by chain in the order today’s prompts API will run them. Queue order is read-only.</p>
        </div>
        {#each Object.entries(groups) as [chain, items]}
          <section class="mt-3" aria-labelledby={`chain-${chain}`}>
            <div class="flex h-8 items-center gap-2 px-4 tab:px-6">
              <span class="grid size-5 place-items-center rounded-ctl bg-ink-700 font-mono text-[11px]">{chain === 'ignored' ? '–' : chain}</span>
              <h3 id={`chain-${chain}`} class="text-[12px] font-semibold">{chain === 'ignored' ? 'Ignored files' : `Chain ${chain}`}</h3>
              <span class="text-[12px] text-faint">{items.length} {items.length === 1 ? 'step' : 'steps'}</span>
            </div>
            <ol class="mt-1">
              {#each items as prompt}
                <li class:shadow-[inset_2px_0_0_var(--color-accent)]={selected === prompt.name} class:bg-ink-700={selected === prompt.name}>
                  <button type="button" class="flex min-h-14 w-full min-w-0 items-center gap-3 px-4 py-2 text-left hover:bg-ink-800 tab:px-6" aria-label={`Edit ${prompt.name}`} on:click={() => edit(prompt)}>
                    <span class="grid size-5 shrink-0 place-items-center rounded-full border border-line-strong font-mono text-[10px]">{prompt.order || '–'}</span>
                    <span class="min-w-0 flex-1"><span class="block truncate font-mono text-[13px]">{prompt.name}</span><span class:text-bad={prompt.issue} class="block truncate text-[12px] text-muted">{prompt.issue || prompt.slug}</span></span>
                    {#if prompt.options?.timeout}<span class="font-mono text-[11px] text-faint">{prompt.options.timeout}</span>{/if}
                  </button>
                </li>
              {/each}
            </ol>
          </section>
        {/each}
      </section>

      {#if selected}
        <section class="flex min-w-0 flex-col desk:min-h-0" aria-labelledby="prompt-editor-title">
          <header class="flex min-h-14 items-center gap-2 border-b border-line px-4 py-2 tab:px-6">
            <button type="button" class="btn-icon desk:hidden" aria-label="Back to queue" on:click={() => selected = ''}><Icon name="back" /></button>
            <div class="min-w-0 flex-1"><h2 id="prompt-editor-title" class="truncate font-mono text-[14px] font-medium">{selected}</h2><p class="st"><i class={`dot ${dirty ? 'bg-accent' : 'bg-ok'}`}></i>{dirty ? 'Unsaved changes' : 'Saved'}</p></div>
            <button type="button" class="btn-quiet" on:click={() => deleteOpen = true}><Icon name="trash" />Delete</button>
            <button type="button" class="btn-primary" disabled={!dirty || saving} on:click={save}>Save</button>
          </header>
          <div class="min-h-0 flex-1 space-y-4 overflow-y-auto px-4 py-4 tab:px-6">
            <div class="grid gap-3 tab:grid-cols-2 desk:max-w-[680px] desk:grid-cols-4">
              <label class="field"><span class="label">Model</span><input class="input mt-1 font-mono" bind:value={model} placeholder="Harness default"></label>
              <label class="field"><span class="label">Max retries</span><input class="input mt-1 font-mono" type="number" min="0" bind:value={maxRetries}></label>
              <label class="field"><span class="label">Timeout</span><input class="input mt-1 font-mono" bind:value={timeout} placeholder="Harness default"></label>
              <label class="field"><span class="label">Working folder</span><input class="input mt-1 font-mono" bind:value={workdir} placeholder="Harness default"></label>
            </div>
            <div class="flex items-center justify-between gap-3">
              <Segmented label="Editor view" value={view} options={[{ value: 'write', label: 'Write' }, { value: 'preview', label: 'Preview' }]} onchange={(next) => view = next as typeof view} />
              <span class="font-mono text-[11px] text-faint">Markdown · {body.split(/\r?\n/).length} lines</span>
            </div>
            {#if view === 'write'}
              <label class="block"><span class="sr-only">Prompt text</span><textarea class="input min-h-[360px] resize-y bg-ink-950 py-3 font-mono text-[12.5px] leading-[1.75]" bind:value={body} aria-label="Prompt text"></textarea></label>
            {:else}
              <section class="min-h-[360px] rounded-panel border border-line bg-ink-800 px-5 py-4 text-[14px] leading-[1.7] [&_blockquote]:border-l-2 [&_blockquote]:border-line-strong [&_blockquote]:pl-3 [&_code]:font-mono [&_h1]:text-xl [&_h2]:text-lg [&_h3]:font-semibold [&_p]:my-2" aria-label="Markdown preview">{@html markdown(body)}</section>
            {/if}
            {#if dirty}<button type="button" class="btn-quiet" on:click={discard}>Discard changes</button>{/if}
          </div>
        </section>
      {:else}
        <div class="hidden place-items-center text-muted desk:grid"><p>Select a prompt to read or edit it.</p></div>
      {/if}
    </div>
  {/if}

  {#if deleteOpen}
    <div class="fixed inset-0 z-40 grid place-items-center bg-black/60 p-4">
      <div class="float w-full max-w-[420px] p-4" role="alertdialog" aria-modal="true" aria-labelledby="delete-title">
        <h2 id="delete-title" class="text-[15px] font-semibold">Delete prompt</h2>
        <p class="mt-2 text-muted">Delete <span class="font-mono text-fg">{selected}</span> from the inbox? This cannot be undone.</p>
        <div class="mt-4 flex justify-end gap-2"><button type="button" class="btn" on:click={() => deleteOpen = false}>Keep prompt</button><button type="button" class="btn-primary" disabled={saving} on:click={remove}>Delete</button></div>
      </div>
    </div>
  {/if}
  {#if leaveOpen}
    <div class="fixed inset-0 z-50 grid place-items-center bg-black/60 p-4">
      <div class="float w-full max-w-[420px] p-4" role="alertdialog" aria-modal="true" aria-labelledby="leave-prompt-title">
        <h2 id="leave-prompt-title" class="text-[15px] font-semibold">Discard unsaved prompt changes?</h2>
        <p class="mt-2 text-muted">Your edits to <span class="font-mono text-fg">{selected}</span> have not been saved.</p>
        <div class="mt-4 flex justify-end gap-2"><button type="button" class="btn" on:click={() => leaveOpen = false}>Keep editing</button><button type="button" class="btn-primary" on:click={leave}>Discard and leave</button></div>
      </div>
    </div>
  {/if}
</section>
