<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import Icon from '../../lib/ui/Icon.svelte';
  import type { CountsResult, LogFilter } from '../engine';
  import { shortTime } from './time';

  export let counts: CountsResult = { levels: {}, events: {}, runs: {}, steps: {}, sources: {}, total: 0 };
  export let value: LogFilter = {};
  export let onchange: (filter: LogFilter) => void = () => undefined;
  export let onshowSql: (filter: LogFilter) => void = () => undefined;
  export let zone = Intl.DateTimeFormat().resolvedOptions().timeZone;

  const LEVELS = ['error', 'warn', 'info', 'debug'];
  const tidy = (input: LogFilter): LogFilter => Object.fromEntries(Object.entries(input).filter(([, item]) => Array.isArray(item) ? item.length : item !== '' && item !== null && item !== undefined));
  const same = (a: string[] = [], b: string[] = []) => a.length === b.length && a.every((item) => b.includes(item));
  const number = (value = 0) => value.toLocaleString('en-US');
  const filterKey = (filter: LogFilter) => JSON.stringify([
    [...(filter.levels || [])].sort(), [...(filter.events || [])].sort(), filter.run || '', filter.step || '', filter.session || '', filter.schedule || '',
    filter.source || '', String(filter.from ?? ''), String(filter.to ?? ''), filter.text || '', filter.sql || ''
  ]);
  const emit = (next: LogFilter) => onchange(withPendingSearch(next));
  const toggleLevel = (level: string) => emit({ ...value, levels: value.levels?.includes(level) ? value.levels.filter((item) => item !== level) : [...(value.levels || []), level] });
  let selectedRun = '';
  let selectedStep = '';
  let selectedSource = '';
  let sourceIDs: string[] = [];
  let visibleSteps: [string, number][] = [];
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
  $: problems = (counts.levels.error || 0) + (counts.levels.warn || 0);
  $: active = Object.keys(tidy(value)).length > 0;
  $: selectedRun = value.run || '';
  $: selectedStep = value.run && value.step ? `${value.run}/${value.step}` : '';
  $: visibleSteps = Object.entries(counts.steps).filter(([key]) => !value.run || key.startsWith(`${value.run}/`));
  $: selectedSource = value.source || '';
  $: sourceIDs = [...new Set([...Object.keys(counts.sources), ...(value.source ? [value.source] : [])])].sort();
  $: eventSelection = new Set(value.events || []);
  $: if (searchTimer !== undefined && filterKey(value) !== pendingSearchKey) cancelSearch();
  $: if (!searchFocused && searchText !== (value.text || '')) searchText = value.text || '';
</script>

<div data-filters class="flex min-w-0 flex-col gap-2 tab:flex-row tab:flex-wrap tab:items-center">
  <div class="-mx-4 w-[calc(100%+2rem)] max-w-[calc(100%+2rem)] overflow-x-auto px-4 [contain:paint] [scrollbar-width:none] tab:contents">
    <div class="flex w-max items-center gap-2 tab:contents">
      <div class="seg flex-none" role="group" aria-label="Level">
        <button type="button" class="seg-item gap-1 max-tab:h-9 tab:h-[30px] tab:px-[7px]" aria-pressed={!value.levels?.length} on:click={() => emit({ ...value, levels: [] })}>All <span class="font-mono text-[10.5px] text-faint">{number(counts.total)}</span></button>
        <button type="button" class="seg-item gap-1 max-tab:h-9 tab:h-[30px] tab:px-[7px]" aria-label={`Problems ${number(problems)}`} aria-pressed={same(value.levels, ['error', 'warn'])} on:click={() => emit({ ...value, levels: same(value.levels, ['error', 'warn']) ? [] : ['error', 'warn'] })}><span class="flex -space-x-0.5" aria-hidden="true"><i class="dot bg-bad"></i><i class="dot bg-warn"></i></span>Problems <span data-count={number(problems)} class="font-mono text-[10.5px] text-faint after:content-[attr(data-count)]" aria-hidden="true"></span></button>
        {#each LEVELS as level}<button type="button" class="seg-item gap-1 max-tab:h-9 tab:h-[30px] tab:px-[7px]" aria-pressed={value.levels?.includes(level) || false} on:click={() => toggleLevel(level)}><i class={`dot ${level === 'error' ? 'bg-bad' : level === 'warn' ? 'bg-warn' : level === 'info' ? 'bg-info' : 'bg-faint'}`} aria-hidden="true"></i>{level} <span class="font-mono text-[10.5px] text-faint">{number(counts.levels[level])}</span></button>{/each}
      </div>
      <div class="flex flex-none items-center gap-2">
        <label class="sr-only" for="logs-run-filter">Run</label>
        <select id="logs-run-filter" data-log="run" aria-label="Run" bind:value={selectedRun} on:change={(event) => emit({ ...value, run: event.currentTarget.value, step: '' })} class="input h-9 w-auto max-w-[210px]"><option value="">Run</option>{#if value.run}<option value={value.run}>{value.run}{#if counts.runs[value.run] !== undefined}{' '}({number(counts.runs[value.run])}){/if}</option>{/if}{#each Object.entries(counts.runs).filter(([run]) => run !== value.run) as [run, count]}<option value={run}>{run} ({number(count)})</option>{/each}</select>
        <label class="sr-only" for="logs-step-filter">Step</label>
        <select id="logs-step-filter" data-log="step" aria-label="Step" bind:value={selectedStep} on:change={(event) => { const [run, ...step] = event.currentTarget.value.split('/'); emit({ ...value, run, step: step.join('/') }); }} class="input h-9 w-auto max-w-[190px]"><option value="">Step</option>{#if value.run && value.step}{@const key = `${value.run}/${value.step}`}<option value={key}>{value.step.replace(/\.md$/, '')}{#if counts.steps[key] !== undefined}{' '}({number(counts.steps[key])}){/if}</option>{/if}{#each visibleSteps.filter(([key]) => key !== selectedStep) as [key, count]}<option value={key}>{key.split('/').at(-1)?.replace(/\.md$/, '')} ({number(count)})</option>{/each}</select>
        {#if sourceIDs.length}
          <label class="sr-only" for="logs-source-filter">Source</label>
          <select id="logs-source-filter" data-log="source" aria-label="Source" bind:value={selectedSource} on:change={(event) => emit({ ...value, source: event.currentTarget.value })} class="input h-9 w-auto max-w-[190px]"><option value="">Source</option>{#each sourceIDs as id (id)}<option value={id}>{counts.sources[id] === undefined ? id : `${id} (${number(counts.sources[id])})`}</option>{/each}</select>
        {/if}
        <details class="relative">
          <summary class="btn h-9 cursor-pointer list-none [&::-webkit-details-marker]:hidden">Events{value.events?.length ? `: ${value.events.length}` : ''}<Icon name="chevron" size="size-3.5 text-faint" /></summary>
          <div class="float absolute right-0 z-30 mt-1 max-h-72 w-72 overflow-y-auto p-2" role="group" aria-label="Events">
            {#each Object.entries(counts.events).sort(([a], [b]) => a.localeCompare(b)) as [event, count]}<label class="flex min-h-9 items-center gap-2 rounded-ctl px-2 hover:bg-ink-700"><input type="checkbox" checked={eventSelection.has(event)} aria-label={`${event} ${number(count)}`} on:change={(change) => { const events = new Set(value.events || []); change.currentTarget.checked ? events.add(event) : events.delete(event); emit({ ...value, events: [...events] }); }} /><span class="min-w-0 flex-1 truncate font-mono text-[12px]">{event}</span><span class="font-mono text-[11px] text-faint">{number(count)}</span></label>{/each}
          </div>
        </details>
      </div>
    </div>
  </div>
  <div class="relative tab:basis-full desk:min-w-[13rem] desk:flex-1 desk:basis-0">
    <label for="log-search" class="sr-only">Search the rows</label><Icon name="search" size="pointer-events-none absolute left-2.5 top-1/2 size-4 -translate-y-1/2 text-faint" />
    <input id="log-search" data-log="search" type="search" class="input h-10 pl-8 tab:h-9" aria-label="Search the rows" placeholder="Search messages and fields" value={searchText} on:focus={() => searchFocused = true} on:blur={() => searchFocused = false} on:input={(event) => { searchText = event.currentTarget.value; scheduleSearch(searchText); }} on:keydown={(event) => { if (event.key === 'Enter') applySearch(searchText); }} />
  </div>
  <div class="flex flex-none items-center gap-1">
    {#if value.from || value.to}<button type="button" class="btn-quiet" on:click={() => emit({ ...value, from: undefined, to: undefined })}><Icon name="clock" />All times</button>{/if}
    <button type="button" class="btn-quiet" on:click={showSql}><Icon name="sql" />Show as SQL</button>
    {#if active}<button type="button" class="btn-quiet" on:click={() => onchange(withPendingSearch({}, false))}><Icon name="x" />Clear filters</button>{/if}
  </div>
  {#if value.from || value.to}<p class="basis-full text-[12px] text-faint">Rows from {shortTime(value.from, zone, true)} to {shortTime(value.to, zone, true)}.</p>{:else if value.sql}<p class="basis-full text-[12px] text-faint">Only the rows of a query. <button type="button" class="underline" on:click={() => emit({ ...value, sql: undefined })}>All rows</button></p>{/if}
</div>
