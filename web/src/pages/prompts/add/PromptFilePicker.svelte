<script lang="ts">
  import { onMount } from 'svelte';
  import { bytes } from '../../../lib/format';
  import { QueueClientError, storedSource, type WaitingItem, type WaitingList } from '../../../lib/queue';
  import type { Source } from '../../../lib/sources';
  import { waitingLoaders } from '../waiting-loader';
  import Field from '../../../lib/ui/Field.svelte';
  import SourceNotice from '../SourceNotice.svelte';
  import PromptEditor from '../../../lib/ui/PromptEditor.svelte';
  import SearchField from '../../../lib/ui/SearchField.svelte';
  import Segmented from '../../../lib/ui/Segmented.svelte';
  import { words } from '../../../lib/words';
  import type { DeviceChoice, PromptSourceGroup } from './form';
  import PromptSourceList from './PromptSourceList.svelte';

  export let sources: Source[] = [];
  export let selectedSource = '';
  export let selectedFile = '';
  export let device: DeviceChoice | null = null;
  // fileError names a refused file; it shows where the file was dropped.
  export let fileError = '';
  export let writtenName = '';
  export let writtenContent = '';
  export let onwrite: (name: string, content: string) => void = () => undefined;
  // selectedItem tells the page what the lists say about the selected file.
  export let selectedItem: WaitingItem | undefined = undefined;
  export let onwaiting: (item: WaitingItem, source: string) => void = () => undefined;
  export let onupload: (file?: File) => void = () => undefined;
  export let onclear: () => void = () => undefined;

  type State = { waiting: WaitingList | null; loading: boolean; error: string; errorCode: string };
  const blank = (): State => ({ waiting: null, loading: true, error: '', errorCode: '' });
  const loader = waitingLoaders();
  let states: Record<string, State> = {};
  let mode: 'write' | 'device' | 'shared' = selectedFile ? 'shared' : device ? 'device' : 'write';
  let query = '';
  let mounted = false;
  let loadedSignature = '';
  let fileInput: HTMLInputElement;

  $: if (selectedFile) mode = 'shared';
  $: if (device) mode = 'device';
  $: if (fileError) mode = 'device'; // A refused file is named in the upload area, also when it was dropped on the page.
  $: enabled = sources.filter((source) => source.enabled);
  $: inboxSource = enabled.find((source) => source.builtin);
  $: added = enabled.filter((source) => !source.builtin);
  $: inboxEnabled = !sources.length || !!inboxSource;
  $: signature = JSON.stringify([...(inboxEnabled ? [''] : []), ...added.map((source) => storedSource(source.id))]);
  $: if (mounted && signature !== loadedSignature) loadAll(signature);
  $: inbox = inboxEnabled ? states['']?.waiting?.items ?? [] : [];
  $: listing = states[selectedSource];
  $: chosenItem = listing?.waiting?.items.find((item) => item.name === selectedFile);
  $: chosen = mode === 'device' ? device : mode === 'shared' && selectedFile ? { name: selectedFile, bytes: chosenItem?.bytes, title: chosenItem?.title } : null;
  $: selectedItem = listing && !listing.loading && !listing.error && (selectedSource ? added.some(({ id }) => id === selectedSource) : inboxEnabled)
    ? listing.waiting?.items.find((item) => item.name === selectedFile) : undefined;
  $: inboxGroups = inbox.length ? [groupFor(inboxSource, '', states[''] ?? blank())] : [];
  $: sharedGroups = filterGroups([...inboxGroups, ...added.map((source) => groupFor(source, storedSource(source.id), states[storedSource(source.id)] ?? blank()))], query);

  function groupFor(source: Source | undefined, id: string, state: State): PromptSourceGroup {
    return {
      id, name: id ? source?.name || id : 'Drafts',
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
    for (const id of JSON.parse(nextSignature) as string[]) if (!states[id]) void read(id);
  }

  async function read(id: string, mode?: 'refresh') {
    update(id, { loading: true, error: '', errorCode: '' });
    try {
      update(id, { waiting: await loader(id).read(mode), loading: false });
    } catch (caught) {
      update(id, {
        loading: false,
        error: caught instanceof QueueClientError && caught.status < 500 ? caught.message : 'This share could not be read. Try again.',
        errorCode: caught instanceof QueueClientError ? caught.code : ''
      });
    }
  }

  export function refreshSelected() {
    return read(selectedSource, 'refresh');
  }

  function chooseMode(next: string) {
    const chosen = next as typeof mode;
    if (chosen === mode) return;
    mode = chosen;
    query = '';
    onclear();
    if (mode === 'write' && (writtenName || writtenContent)) onwrite(writtenName, writtenContent);
  }

  // The page adds the .md that a typed name lacks, so the editor names the file as it will be saved.
  function savedName(value: string) {
    const trimmed = value.trim();
    return trimmed && !/\.md$/i.test(trimmed) ? `${trimmed}.md` : trimmed;
  }

  function chooseDevice(file?: File) {
    if (!file) return;
    // What was written is no longer the choice, as when Upload is opened by its button.
    if (mode !== 'device') onclear();
    mode = 'device';
    query = '';
    onupload(file);
  }

  function chooseWaiting(item: WaitingItem, source: string) {
    onwaiting(item, source);
  }

  onMount(() => { mounted = true; loadAll(signature); });
</script>

<section class="panel mt-5" aria-labelledby="add-file" on:dragover|preventDefault on:drop|preventDefault={(event) => chooseDevice(event.dataTransfer?.files?.[0])}>
  <header class="flex flex-wrap items-center gap-2 border-b border-line px-4 py-3">
    <span class="grid size-5 place-items-center rounded-full bg-ink-700 font-mono text-xs">1</span>
    <h3 id="add-file" class="subheading">The prompt</h3>
    <div class="ml-auto"><Segmented label="Prompt source" value={mode} options={[{ value: 'write', label: 'New prompt' }, { value: 'device', label: 'Upload' }, { value: 'shared', label: words.drafts }]} onchange={chooseMode} /></div>
  </header>

  {#if chosen}
    <div role="group" aria-label="Chosen prompt" class="flex h-14 items-center gap-3 px-4">
      <div class="min-w-0 flex-1">
        <p class="truncate font-mono text-sm font-medium">{chosen.name}</p>
        <p class="truncate text-xs text-muted">{chosen.bytes === undefined ? '' : bytes(chosen.bytes) + ' · '}{chosen.title || 'No first line'}</p>
      </div>
      <button type="button" class="btn shrink-0" on:click={() => mode === 'device' ? fileInput.click() : onclear()}>Change</button>
    </div>
    {#if fileError}<p class="[overflow-wrap:anywhere] px-4 pb-3 text-sm text-bad" role="alert">{fileError}</p>{/if}
    {#if mode === 'shared' && listing?.error}
      {#if selectedSource}
        <div class="px-4 pb-3"><SourceNotice {sources} id={selectedSource} listed={false} loading={listing.loading} error={listing.error} errorCode={listing.errorCode} onrefresh={refreshSelected} /></div>
      {:else}
        <div class="px-4 pb-3" role="alert"><p class="text-bad">Drafts could not be read. Try again.</p><button type="button" class="btn mt-2" on:click={refreshSelected}>Try again</button></div>
      {/if}
    {/if}
  {:else if mode === 'write'}
    <div class="space-y-3 p-4">
      <Field id="written-name" label="Name" value={writtenName} required onchange={(value) => onwrite(value, writtenContent)} />
      <PromptEditor name={savedName(writtenName)} dirty={!!writtenName || !!writtenContent} body={writtenContent} onedit={(content) => onwrite(writtenName, content)} />
    </div>
  {:else if mode === 'device'}
    <div class="p-4">
      <div class="flex min-h-[170px] flex-col items-center justify-center gap-2 rounded-panel border border-dashed border-line-strong bg-ink-950/40 px-4 py-6 text-center">
        <span class="text-2xl text-muted pointer-coarse:hidden">↑</span>
        <span class="text-sm font-medium pointer-coarse:hidden" data-drop-copy>Drop a Markdown file here</span>
        <span class="help">NightAgent copies it to its own machine, never to a share or bucket.</span>
        <button type="button" class="btn mt-1" on:click={() => fileInput.click()}>Choose a file…</button>
        {#if fileError}<p class="[overflow-wrap:anywhere] text-sm text-bad" role="alert">{fileError}</p>{/if}
      </div>
    </div>
  {:else}
    <div class="p-4">
      {#if inboxEnabled && states['']?.error}
        <div class="mt-3 rounded-panel border border-bad/40 bg-bad/10 px-4 py-3" role="alert"><p class="text-bad">Drafts could not be read. Try again.</p><button type="button" class="btn mt-3" on:click={() => read('', 'refresh')}>Try again</button></div>
      {/if}
      {#if inboxEnabled || added.length}
        <SearchField label="Search prompts" placeholder="Search by name, first line, or share" bind:value={query} />
        {#if query.trim() && sharedGroups.length === 0}<p class="mt-4 text-sm text-muted">No prompt or share matches.</p>
        {:else}<PromptSourceList groups={sharedGroups} {sources} {selectedSource} {selectedFile} onpick={chooseWaiting} onrefresh={(id) => read(id, 'refresh')} />{/if}
      {:else}<p class="text-sm text-muted">No drafts or shares available. <a class="link" href="#settings/sources">Open Settings › Sources</a></p>{/if}
    </div>
  {/if}
  {#if mode === 'device'}<input id="prompt-device-file" bind:this={fileInput} hidden type="file" tabindex="-1" accept=".md,text/markdown" aria-label="Choose a Markdown file" on:change={(event) => { chooseDevice(event.currentTarget.files?.[0]); event.currentTarget.value = ''; }}>{/if}
</section>
