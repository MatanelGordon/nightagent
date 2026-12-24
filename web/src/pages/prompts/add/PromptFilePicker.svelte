<script lang="ts">
  import { onMount } from 'svelte';
  import { getWaiting, QueueClientError, relistSource, storedSource, type WaitingItem, type WaitingList } from '../../../lib/queue';
  import type { Source } from '../../../lib/sources';
  import Segmented from '../../../lib/ui/Segmented.svelte';
  import PromptSourceList, { type PromptSourceGroup } from './PromptSourceList.svelte';

  export let sources: Source[] = [];
  export let selectedSource = '';
  export let selectedFile = '';
  export let initialFile: File | null = null;
  export let onwaiting: (item: WaitingItem, source: string) => void = () => undefined;
  export let onupload: (file?: File) => void = () => undefined;
  export let onclear: () => void = () => undefined;

  type State = { waiting: WaitingList | null; loading: boolean; error: string; errorCode: string };
  const blank = (): State => ({ waiting: null, loading: true, error: '', errorCode: '' });
  let states: Record<string, State> = {};
  let mode: 'device' | 'shared' = selectedSource ? 'shared' : 'device';
  let query = '';
  let mounted = false;
  let loadedSignature = '';
  let chosenFile: File | null = null;
  let chosenFirstLine = '';
  let fileInput: HTMLInputElement;

  $: enabled = sources.filter((source) => source.enabled);
  $: inboxSource = enabled.find((source) => source.builtin);
  $: added = enabled.filter((source) => !source.builtin);
  $: signature = ['', ...added.map((source) => storedSource(source.id))].join('\n');
  $: if (mounted && signature !== loadedSignature) loadAll(signature);
  $: inbox = states['']?.waiting?.items ?? [];
  $: inboxGroups = inbox.length ? [groupFor(inboxSource, '', states[''] ?? blank())] : [];
  $: sharedGroups = filterGroups(added.map((source) => groupFor(source, storedSource(source.id), states[storedSource(source.id)] ?? blank())), query);
  $: if (initialFile && initialFile !== chosenFile) void showDevice(initialFile);

  function groupFor(source: Source | undefined, id: string, state: State): PromptSourceGroup {
    return {
      id, name: source?.name || (id ? source?.id || id : 'Inbox'),
      items: state.waiting?.items ?? [], listed: state.waiting !== null, loading: state.loading,
      error: state.error, errorCode: state.errorCode
    };
  }

  function filterGroups(groups: PromptSourceGroup[], value: string): PromptSourceGroup[] {
    const word = value.trim().toLowerCase();
    if (!word) return groups;
    return groups.flatMap((group) => {
      if (group.name.toLowerCase().includes(word)) return [group];
      const items = group.items.filter((item) => `${item.name}\n${item.title}`.toLowerCase().includes(word));
      return items.length ? [{ ...group, items }] : [];
    });
  }

  function update(id: string, next: Partial<State>) {
    states = { ...states, [id]: { ...(states[id] ?? blank()), ...next } };
  }

  function loadAll(nextSignature: string) {
    loadedSignature = nextSignature;
    for (const id of nextSignature.split('\n')) if (!states[id]) void read(id);
  }

  async function read(id: string, refresh = false) {
    update(id, { loading: true, error: '', errorCode: '' });
    try {
      if (refresh && id) await relistSource(id);
      update(id, { waiting: await getWaiting(id), loading: false });
    } catch (caught) {
      update(id, {
        loading: false,
        error: caught instanceof Error ? caught.message : 'This source could not be read. Try again.',
        errorCode: caught instanceof QueueClientError ? caught.code : ''
      });
    }
  }

  function chooseMode(next: string) {
    const chosen = next as typeof mode;
    if (chosen === mode) return;
    mode = chosen;
    query = '';
    chosenFile = null;
    chosenFirstLine = '';
    onclear();
  }

  async function showDevice(file: File) {
    chosenFile = file;
    chosenFirstLine = (await file.text()).split(/\r?\n/, 1)[0] || 'No first line';
  }

  function chooseDevice(file?: File) {
    if (!file) return;
    void showDevice(file);
    onupload(file);
  }

  function chooseWaiting(item: WaitingItem, source: string) {
    chosenFile = null;
    chosenFirstLine = '';
    onwaiting(item, source);
  }

  onMount(() => { mounted = true; loadAll(signature); });
</script>

<section class="panel mt-5" aria-labelledby="add-file" on:dragover|preventDefault on:drop|preventDefault={(event) => { if (mode === 'device') chooseDevice(event.dataTransfer?.files?.[0]); }}>
  <header class="flex flex-wrap items-center gap-2 border-b border-line px-4 py-3">
    <span class="grid size-5 place-items-center rounded-full bg-ink-700 font-mono text-[11px]">1</span>
    <h3 id="add-file" class="text-[13px] font-semibold">The file</h3>
    <div class="ml-auto"><Segmented label="File source" value={mode} options={[{ value: 'device', label: 'From this device' }, { value: 'shared', label: 'From a share or bucket' }]} onchange={chooseMode} /></div>
  </header>

  {#if mode === 'device'}
    <div class="p-4">
      <div class="flex min-h-[170px] flex-col items-center justify-center gap-2 rounded-panel border border-dashed border-line-strong bg-ink-950/40 px-4 py-6 text-center">
        <span class="text-2xl text-muted">↑</span>
        {#if chosenFile}
          <span class="font-mono text-[13px] font-medium">{chosenFile.name}</span>
          <span class="text-[12px] text-muted">{chosenFile.size.toLocaleString()} bytes · {chosenFirstLine}</span>
          <button type="button" class="btn mt-1" aria-label="Choose another file" on:click={() => fileInput.click()}>Choose another file</button>
        {:else}
          <span class="text-[13px] font-medium">Drop a Markdown file here</span>
          <span class="help">It is used directly unless you keep it waiting.</span>
          <label class="btn mt-1 cursor-pointer" for="prompt-device-file">Choose a file…</label>
        {/if}
        <input id="prompt-device-file" bind:this={fileInput} class="sr-only" type="file" accept=".md,text/markdown" aria-label="Choose a Markdown file" on:change={(event) => chooseDevice(event.currentTarget.files?.[0])}>
      </div>
      {#if states['']?.error && !inbox.length}
        <div class="mt-3 rounded-panel border border-bad/40 bg-bad/10 px-4 py-3" role="alert"><p class="text-bad">The Inbox could not be read. Try again.</p><button type="button" class="btn mt-3" on:click={() => read('', true)}>Try again</button></div>
      {:else if states['']?.loading && !inbox.length}<p class="py-4 text-center text-muted" role="status">Reading the Inbox…</p>{/if}
      {#if inboxGroups.length}
        <h4 class="mt-5 text-[13px] font-semibold">In the inbox</h4>
        <PromptSourceList groups={inboxGroups} {sources} {selectedSource} {selectedFile} showHeaders={false} onpick={chooseWaiting} onrefresh={(id) => read(id, true)} />
      {/if}
    </div>
  {:else}
    <div class="p-4">
      {#if added.length === 0}
        <p class="rounded-panel border border-line bg-ink-800 px-4 py-5 text-[13px] text-muted">No share or bucket has been added. <a class="text-accent hover:underline" href="#settings/sources">Open Settings › Sources</a></p>
      {:else}
        <label><span class="sr-only">Search shared files</span><input class="input" type="search" bind:value={query} placeholder="Search by file, first line, or source"></label>
        {#if query.trim() && sharedGroups.length === 0}<p class="mt-4 text-[13px] text-muted">No file or source matches.</p>
        {:else}<PromptSourceList groups={sharedGroups} {sources} {selectedSource} {selectedFile} onpick={chooseWaiting} onrefresh={(id) => read(id, true)} />{/if}
      {/if}
    </div>
  {/if}
</section>
