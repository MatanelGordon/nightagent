<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import Icon from '../../lib/ui/Icon.svelte';
  import Pick, { pickLook } from '../../lib/ui/Pick.svelte';
  import type { CountsResult, LogFilter } from '../engine';
  import { compact, levelButtons, number, runChoices, sourceChoices, stepChoices, stepKey } from './filter-view';
  import { shortTime } from './time';

  export let counts: CountsResult = { levels: {}, events: {}, runs: {}, steps: {}, sources: {}, total: 0 };
  // False until the first counts arrive: a count then keeps its room but says nothing, since 0 would be untrue.
  export let counted = true;
  export let value: LogFilter = {};
  export let onchange: (filter: LogFilter) => void = () => undefined;
  export let onshowSql: (filter: LogFilter) => void = () => undefined;
  export let zone = Intl.DateTimeFormat().resolvedOptions().timeZone;

  const tidy = (input: LogFilter): LogFilter => Object.fromEntries(Object.entries(input).filter(([, item]) => Array.isArray(item) ? item.length : item !== '' && item !== null && item !== undefined));
  const filterKey = (filter: LogFilter) => JSON.stringify([
    [...(filter.levels || [])].sort(), [...(filter.events || [])].sort(), filter.run || '', filter.step || '', filter.session || '', filter.schedule || '',
    filter.source || '', String(filter.from ?? ''), String(filter.to ?? ''), filter.text || '', filter.sql || ''
  ]);
  const emit = (next: LogFilter) => onchange(withPendingSearch(next));
  // Below 800 px the two buttons stand beside the search as icons; their names stay for a screen reader.
  const ACTION = 'btn-quiet disabled:pointer-events-none disabled:opacity-40 max-[800px]:size-11 max-[800px]:justify-center max-[800px]:px-0';
  let eventSelection = new Set<string>();
  let searchText = value.text || '';
  let searchFocused = false;
  let searchTimer: number | undefined;
  let pendingSearchText: string | undefined;
  let pendingSearchKey: string | undefined;

  function cancelSearch() {
    if (searchTimer !== undefined) window.clearTimeout(searchTimer);
    searchTimer = undefined;
    pendingSearchText = undefined;
    pendingSearchKey = undefined;
  }

  function withPendingSearch(next: LogFilter, preserve = true) {
    const text = pendingSearchText;
    cancelSearch();
    return tidy(preserve && text !== undefined ? { ...next, text } : next);
  }

  function searchFilter(next: LogFilter) {
    return tidy(pendingSearchText === undefined ? next : { ...next, text: pendingSearchText });
  }

  function showSql() {
    const pending = pendingSearchText !== undefined;
    const next = searchFilter(value);
    if (pending) {
      cancelSearch();
      onchange(next);
    }
    onshowSql(next);
  }

  function applySearch(text: string) {
    cancelSearch();
    emit({ ...value, text });
  }

  function scheduleSearch(text: string) {
    cancelSearch();
    pendingSearchText = text;
    pendingSearchKey = filterKey(value);
    searchTimer = window.setTimeout(() => applySearch(text), 300);
  }

  onDestroy(cancelSearch);
  onMount(() => {
    searchFocused = false;
    searchText = value.text || '';
  });
  $: active = Object.keys(tidy(value)).length > 0;
  $: eventCounts = Object.entries(counts.events).sort(([a], [b]) => a.localeCompare(b));
  // What narrows the list without a control of its own; each can be taken away here.
  $: limits = [
    ...(value.from || value.to ? [{ text: `Rows from ${shortTime(value.from, zone, true)} to ${shortTime(value.to, zone, true)}`, clear: 'All times', without: { from: undefined, to: undefined } }] : []),
    ...(value.sql ? [{ text: 'Only the rows of a query', clear: 'All rows', without: { sql: undefined } }] : [])
  ];
  $: eventSelection = new Set(value.events || []);
  $: if (searchTimer !== undefined && filterKey(value) !== pendingSearchKey) cancelSearch();
  $: if (!searchFocused && searchText !== (value.text || '')) searchText = value.text || '';
</script>

<!-- Every control is here from the start and keeps its place: a count has room for four characters, and a list without choices is switched off, not left out. -->
<div data-filters class="grid min-w-0 grid-cols-[minmax(0,1fr)_auto] items-center gap-2 min-[800px]:grid-cols-[auto_minmax(0,1fr)_auto]">
  <div class="seg col-span-2 grid grid-cols-3 border-line-strong min-[800px]:col-span-1 min-[800px]:col-start-1 min-[800px]:row-start-1 min-[800px]:flex" role="group" aria-label="Level">
    {#each levelButtons(counts, value.levels) as level (level.label)}<button type="button" class="seg-item justify-start gap-1 pl-[7px] pr-1 max-tab:h-11 tab:h-[30px]" aria-label={counted ? `${level.label} ${number(level.count)}` : level.label} title={level.count > 999 ? number(level.count) : undefined} aria-pressed={level.pressed} on:click={() => emit({ ...value, levels: level.levels })}>{#if level.dots.length}<span class="flex -space-x-0.5" aria-hidden="true">{#each level.dots as dot}<i class={`dot ${dot}`}></i>{/each}</span>{/if}{level.label}<span data-count={counted ? compact(level.count) : ''} class="w-[4ch] flex-none text-left font-mono text-[10.5px] text-faint after:content-[attr(data-count)]" aria-hidden="true"></span></button>{/each}
  </div>
  <!-- Below 800 px the four stand in two columns, so a chosen run or step is read in full. -->
  <div class="col-span-2 grid min-w-0 grid-cols-2 items-center gap-2 min-[800px]:col-start-1 min-[800px]:row-start-2 min-[800px]:flex">
    <Pick data-log="run" label="Run" all="All runs" value={value.run || ''} options={runChoices(counts, value)} onchange={(run) => emit({ ...value, run, step: '' })} />
    <Pick data-log="step" label="Step" all="All steps" value={stepKey(value)} options={stepChoices(counts, value)} onchange={(key) => { const [run, ...step] = key.split('/'); emit(key ? { ...value, run, step: step.join('/') } : { ...value, step: '' }); }} />
    <Pick data-log="source" label="Source" all="All sources" value={value.source || ''} options={sourceChoices(counts, value)} onchange={(source) => emit({ ...value, source })} />
    <details class="relative min-w-0 flex-none">
      <summary data-pick data-set={value.events?.length ? '' : undefined} class={`${pickLook} cursor-pointer list-none [&::-webkit-details-marker]:hidden`}>Events{value.events?.length ? `: ${value.events.length}` : ''}<Icon name="chevron" size="text-muted" /></summary>
      <div class="float absolute right-0 z-30 mt-1 max-h-72 w-72 overflow-y-auto p-2" role="group" aria-label="Events">
        {#each eventCounts as [event, count]}<label class="flex min-h-9 items-center gap-2 rounded-ctl px-2 hover:bg-ink-700"><input type="checkbox" checked={eventSelection.has(event)} aria-label={`${event} ${number(count)}`} on:change={(change) => { const events = new Set(value.events || []); change.currentTarget.checked ? events.add(event) : events.delete(event); emit({ ...value, events: [...events] }); }} /><span class="min-w-0 flex-1 truncate font-mono text-[12px]">{event}</span><span class="font-mono text-[11px] text-faint">{number(count)}</span></label>{:else}<p class="help px-2 py-1.5">No events in this range.</p>{/each}
      </div>
    </details>
    {#each limits as limit (limit.clear)}<span data-limit class="inline-flex h-11 min-w-[5rem] shrink-[20] items-center gap-0.5 max-[800px]:col-span-2 max-[800px]:justify-between rounded-ctl border border-accent/50 bg-accent/10 pl-2.5 pr-0.5 text-[12px] text-fg tab:h-9 tab:pr-1"><span class="min-w-0 truncate">{limit.text}</span><button type="button" class="btn-icon size-7 flex-none max-tab:size-10" aria-label={limit.clear} title={limit.clear} on:click={() => emit({ ...value, ...limit.without })}><Icon name="x" size="size-3.5" /></button></span>{/each}
  </div>
  <div class="relative min-w-0 min-[800px]:col-span-2 min-[800px]:col-start-2 min-[800px]:row-start-1">
    <label for="log-search" class="sr-only">Search the rows</label><Icon name="search" size="pointer-events-none absolute left-2.5 top-1/2 size-4 -translate-y-1/2 text-faint" />
    <input id="log-search" data-log="search" type="search" class="input h-11 pl-8 tab:h-9" aria-label="Search the rows" placeholder="Search messages and fields" value={searchText} on:focus={() => searchFocused = true} on:blur={() => searchFocused = false} on:input={(event) => { searchText = event.currentTarget.value; scheduleSearch(searchText); }} on:keydown={(event) => { if (event.key === 'Enter') applySearch(searchText); }} />
  </div>
  <div class="flex flex-none items-center gap-1 min-[800px]:col-start-3 min-[800px]:row-start-2">
    <button type="button" class={ACTION} on:click={showSql}><Icon name="sql" /><span class="sr-only min-[800px]:not-sr-only">Show as SQL</span></button>
    <button type="button" class={ACTION} disabled={!active} on:click={() => onchange(withPendingSearch({}, false))}><Icon name="x" /><span class="sr-only min-[800px]:not-sr-only">Clear filters</span></button>
  </div>
</div>
