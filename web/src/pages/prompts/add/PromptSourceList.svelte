<script context="module" lang="ts">
  import type { WaitingItem } from '../../../lib/queue';
  export type PromptSourceGroup = {
    id: string; name: string; items: WaitingItem[]; listed: boolean;
    loading: boolean; error: string; errorCode: string;
  };
</script>

<script lang="ts">
  import type { Source } from '../../../lib/sources';
  import SourceNotice from '../SourceNotice.svelte';

  export let groups: PromptSourceGroup[] = [];
  export let sources: Source[] = [];
  export let selectedSource = '';
  export let selectedFile = '';
  export let showHeaders = true;
  export let onpick: (item: PromptSourceGroup['items'][number], source: string) => void = () => undefined;
  export let onrefresh: (source: string) => void = () => undefined;

  let currentSource = '';
  let currentFile = '';
  $: optionCount = groups.reduce((count, group) => count + group.items.length, 0);
  $: activeSource = currentFile ? currentSource : selectedSource;
  $: activeFile = currentFile || selectedFile;
  const selected = (group: PromptSourceGroup, name: string, source: string, file: string) => group.id === source && name === file;

  function pick(item: PromptSourceGroup['items'][number], source: string) {
    currentSource = source;
    currentFile = item.name;
    onpick(item, source);
  }

  function keydown(event: KeyboardEvent) {
    if (!['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(event.key)) return;
    const options = [...(event.currentTarget as HTMLElement).closest('[role=listbox]')?.querySelectorAll<HTMLButtonElement>('[role=option]') ?? []];
    const current = options.indexOf(event.currentTarget as HTMLButtonElement);
    if (current < 0 || !options.length) return;
    event.preventDefault();
    const target = event.key === 'Home' ? 0 : event.key === 'End' ? options.length - 1
      : (current + (event.key === 'ArrowDown' ? 1 : -1) + options.length) % options.length;
    options[target].focus();
  }
</script>

<div class="mt-3 max-h-[430px] overflow-y-auto rounded-panel border border-line" role="listbox" aria-label="Waiting files">
  {#each groups as group (group.id)}
    <section role="group" aria-label={group.name} class:border-t={showHeaders} class="first:border-t-0 border-line">
      {#if showHeaders}<header class="sticky top-0 z-[1] bg-ink-800 px-3 py-2"><h4 class="text-[13px] font-semibold">{group.name}</h4></header>{/if}
      {#if showHeaders}<div class="px-3"><SourceNotice {sources} id={group.id} listed={group.listed} loading={group.loading} error={group.error} errorCode={group.errorCode} onrefresh={() => onrefresh(group.id)} /></div>{/if}
      {#each group.items as item (item.name)}
        <button
          type="button" role="option" aria-selected={selected(group, item.name, activeSource, activeFile)} aria-label={`${item.name}, ${item.title || 'no first line'}`}
          tabindex={selected(group, item.name, activeSource, activeFile) || (!activeFile && item === groups[0]?.items[0]) ? 0 : -1}
          class:shadow-[inset_2px_0_0_var(--color-accent)]={selected(group, item.name, activeSource, activeFile)} class:bg-ink-700={selected(group, item.name, activeSource, activeFile)}
          class="flex w-full items-start gap-3 border-t border-line/60 px-3 py-2.5 text-left hover:bg-ink-700"
          on:keydown={keydown} on:click={() => pick(item, group.id)}
        >
          <span class="mt-0.5 grid size-4 flex-none place-items-center rounded-full border border-line-strong">{selected(group, item.name, activeSource, activeFile) ? '✓' : ''}</span>
          <span class="min-w-0 flex-1"><span class="flex gap-2"><span class="truncate font-mono text-[13px]">{item.name}</span><span class="ml-auto font-mono text-[11px] text-faint">{item.bytes.toLocaleString()} B</span></span><span class:text-bad={item.issue} class="mt-0.5 block truncate text-[12px] text-muted">{item.issue || item.title || 'No first line'}</span></span>
        </button>
      {:else}
        {#if showHeaders && group.listed && !group.error}<p class="border-t border-line/60 px-3 py-3 text-[12px] text-muted">No waiting files.</p>{/if}
      {/each}
    </section>
  {/each}
  {#if optionCount === 0 && !showHeaders}<p class="px-3 py-3 text-[12px] text-muted">No waiting files.</p>{/if}
</div>
