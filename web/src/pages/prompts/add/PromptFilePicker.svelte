<script lang="ts">
  import { sourceLabel, type SourceBlock, type WaitingItem, type WaitingList } from '../../../lib/queue';
  import type { Source } from '../../../lib/sources';
  import Segmented from '../../../lib/ui/Segmented.svelte';
  import SourceNotice from '../SourceNotice.svelte';
  import SourcePicker from '../SourcePicker.svelte';

  export let waiting: WaitingList | null;
  export let sources: Source[] = [];
  export let waitingSource = '';
  export let block: SourceBlock = '';
  export let waitingLoading = false;
  export let waitingError = '';
  export let waitingCode = '';
  export let selectedSource = '';
  export let selectedFile = '';
  export let onwaiting: (item: WaitingItem) => void = () => undefined;
  export let onupload: (file?: File) => void = () => undefined;
  export let onpicksource: (id: string) => void = () => undefined;
  export let onrefreshsource: () => Promise<void> = async () => undefined;

  let filter = '';
  let localSource = '';
  let localFile = '';
  let shownSource = waitingSource;
  $: shown = (waiting?.items ?? []).filter((item) => `${item.name}\n${item.title}`.toLowerCase().includes(filter.trim().toLowerCase()));
  $: if (shownSource !== waitingSource) { shownSource = waitingSource; localSource = ''; localFile = ''; }
  $: selectedKey = localSource === waitingSource && localFile ? localFile
    : selectedSource === waitingSource ? selectedFile : '';
  const picked = (item: WaitingItem, key: string) => key === item.name;

  function choose(item: WaitingItem) {
    localSource = waitingSource;
    localFile = item.name;
    onwaiting(item);
  }
</script>

<section class="panel mt-5" aria-labelledby="add-file">
  <header class="flex items-center gap-2 border-b border-line px-4 py-3">
    <span class="grid size-5 place-items-center rounded-full bg-ink-700 font-mono text-[11px]">1</span>
    <h3 id="add-file" class="text-[13px] font-semibold">The file</h3>
    <span class="ml-auto text-[12px] text-faint">Drop one, or pick a waiting file</span>
  </header>
  <div class="grid gap-4 p-4 desk:grid-cols-[minmax(0,320px)_minmax(0,1fr)]">
    <label class="flex min-h-[190px] cursor-pointer flex-col items-center justify-center gap-2 rounded-panel border border-dashed border-line-strong bg-ink-950/40 px-4 py-6 text-center" on:dragover|preventDefault on:drop|preventDefault={(event) => onupload(event.dataTransfer?.files?.[0])}>
      <span class="text-2xl text-muted">↑</span><span class="text-[13px] font-medium">Drop a Markdown file here</span>
      <span class="help max-w-[30ch]">NightAgent saves it as a waiting file first, then copies it into the queue.</span>
      <span class="btn mt-1">Choose a file…</span>
      <input class="sr-only" type="file" accept=".md,text/markdown" aria-label="Choose a Markdown file" on:change={(event) => onupload(event.currentTarget.files?.[0])}>
    </label>
    <div class="min-w-0">
      <div class="flex flex-wrap items-center gap-2">
        {#if sources.length}<SourcePicker {sources} value={waitingSource} shownCount={waiting?.items.length} onpick={onpicksource} />
        {:else}<Segmented label="Source" value="inbox" options={[{ value: 'inbox', label: 'inbox' }]} />{/if}
        <label class="min-w-[160px] flex-1"><span class="sr-only">Filter waiting files</span><input class="input" bind:value={filter} placeholder="Filter by name or first line"></label>
      </div>
      {#if sources.length}<SourceNotice {sources} id={waitingSource} {block} listed={waiting !== null} loading={waitingLoading} error={waitingError} errorCode={waitingCode} onrefresh={onrefreshsource} />
      {:else if waitingLoading && !waiting}<p class="py-8 text-center text-muted" role="status">Loading waiting files…</p>
      {:else if waitingError && !waiting}<div class="mt-2 rounded-ctl border border-bad/40 bg-bad/10 px-3 py-3" role="alert"><p class="text-bad">Waiting files could not be read. Try again.</p><button type="button" class="btn mt-3" on:click={onrefreshsource}>Try again</button></div>
      {:else}<p class="help mt-2">Inbox · {waiting?.items.length ?? 0} waiting</p>{/if}
      {#if waiting}
        <ul class="mt-2 max-h-[250px] divide-y divide-line/60 overflow-y-auto rounded-panel border border-line" role="listbox" aria-label="Waiting files">
          {#each shown as item}
            <li><button type="button" role="option" aria-selected={picked(item, selectedKey)} aria-label={`${item.name}, ${item.title || 'no first line'}`} class:shadow-[inset_2px_0_0_var(--color-accent)]={picked(item, selectedKey)} class:bg-ink-700={picked(item, selectedKey)} class="flex w-full items-start gap-3 px-3 py-2.5 text-left hover:bg-ink-700" on:click={() => choose(item)}>
              <span class="mt-0.5 grid size-4 flex-none place-items-center rounded-full border border-line-strong">{picked(item, selectedKey) ? '✓' : ''}</span>
              <span class="min-w-0 flex-1"><span class="flex gap-2"><span class="truncate font-mono text-[13px]">{item.name}</span><span class="ml-auto font-mono text-[11px] text-faint">{item.bytes.toLocaleString()} B</span></span><span class:text-bad={item.issue} class="mt-0.5 block truncate text-[12px] text-muted">{item.issue || item.title || 'No first line'}</span></span>
            </button></li>
          {:else}{#if sources.length}<li class="px-3 py-4 text-[12.5px] text-muted">{filter.trim() ? 'No file matches.' : `Nothing waits in ${sourceLabel(waitingSource, sources)}.`}</li>{/if}{/each}
        </ul>
      {/if}
    </div>
  </div>
</section>
