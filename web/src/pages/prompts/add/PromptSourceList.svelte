<script lang="ts">
  import { bytes } from '../../../lib/format';
  import type { Source } from '../../../lib/sources';
  import SourceNotice from '../SourceNotice.svelte';
  import type { PromptSourceGroup } from './form';

  export let groups: PromptSourceGroup[] = [];
  export let sources: Source[] = [];
  export let selectedSource = '';
  export let selectedFile = '';
  export let showHeaders = true;
  export let onpick: (item: PromptSourceGroup['items'][number], source: string) => void = () => undefined;
  export let onrefresh: (source: string) => void = () => undefined;

  $: optionCount = groups.reduce((count, group) => count + group.items.length, 0);
  $: visible = groups.flatMap((group) => group.items.map((item) => ({ source: group.id, file: item.name })));
  $: tabOption = visible.find((item) => item.source === selectedSource && item.file === selectedFile) ?? visible[0];
  const selected = (group: PromptSourceGroup, name: string, source: string, file: string) => group.id === source && name === file;

  function pick(item: PromptSourceGroup['items'][number], source: string) {
    onpick(item, source);
  }

  function keydown(event: KeyboardEvent) {
    if (!['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(event.key)) return;
    const options = [...(event.currentTarget as HTMLElement).closest('[data-prompt-source-list]')?.querySelectorAll<HTMLButtonElement>('[role=option]') ?? []];
    const current = options.indexOf(event.currentTarget as HTMLButtonElement);
    if (current < 0 || !options.length) return;
    event.preventDefault();
    const target = event.key === 'Home' ? 0 : event.key === 'End' ? options.length - 1
      : (current + (event.key === 'ArrowDown' ? 1 : -1) + options.length) % options.length;
    options[target].focus();
  }
</script>

<div class="mt-3 max-h-[430px] overflow-y-auto rounded-panel border border-line" data-prompt-source-list>
  {#each groups as group (group.id)}
    <section role="group" aria-label={group.name} class:border-t={showHeaders} class="first:border-t-0 border-line">
      {#if showHeaders}<header class="sticky top-0 z-[1] bg-ink-800 px-3 py-2"><h4 class="text-sm font-semibold">{group.name}</h4></header>{/if}
      {#if showHeaders && group.id}<div class="px-3"><SourceNotice {sources} id={group.id} listed={group.listed} loading={group.loading} error={group.error} errorCode={group.errorCode} onrefresh={() => onrefresh(group.id)} /></div>{/if}
      {#if group.items.length}
        <div role="listbox" aria-label={group.name}>
          {#each group.items as item (item.name)}
            <button
              type="button" role="option" aria-selected={selected(group, item.name, selectedSource, selectedFile)} aria-label={`${item.name}, ${item.title || 'no first line'}`}
              tabindex={tabOption?.source === group.id && tabOption.file === item.name ? 0 : -1}
              class:shadow-[inset_2px_0_0_var(--color-accent)]={selected(group, item.name, selectedSource, selectedFile)} class:bg-ink-700={selected(group, item.name, selectedSource, selectedFile)}
              class="flex w-full items-start gap-3 border-t border-line/60 px-3 py-2.5 text-left hover:bg-ink-700"
              on:keydown={keydown} on:click={() => pick(item, group.id)}
            >
              <span class="mt-0.5 grid size-4 flex-none place-items-center rounded-full border border-line-strong">{selected(group, item.name, selectedSource, selectedFile) ? '✓' : ''}</span>
              <span class="min-w-0 flex-1"><span class="flex gap-2"><span class="truncate font-mono text-sm">{item.name}</span><span class="ml-auto font-mono text-xs text-faint">{bytes(item.bytes)}</span></span><span class:text-bad={item.issue} class="mt-0.5 block truncate text-xs text-muted">{item.issue || item.title || 'No first line'}</span></span>
            </button>
          {/each}
        </div>
      {:else if showHeaders && group.listed && !group.error}<p class="border-t border-line/60 px-3 py-3 text-xs text-muted">No waiting files.</p>{/if}
    </section>
  {/each}
  {#if optionCount === 0 && !showHeaders}<p class="px-3 py-3 text-xs text-muted">No waiting files.</p>{/if}
</div>
