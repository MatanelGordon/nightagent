<script lang="ts">
  import { onDestroy, onMount, tick } from 'svelte';
  import { plural } from '../../lib/format';
  import { noticeClear } from '../../lib/notices';
  import type { LogRow, LogsDB } from '../engine';
  import { clockTime } from './time';
  import { virtualWindowTop } from './virtualizer';

  export let db: LogsDB;
  export let zone = Intl.DateTimeFormat().resolvedOptions().timeZone;
  export let count = 0;
  export let total = 0;
  export let rangeLoaded: boolean | null = null;
  export let revision = 0;
  export let loading = false;
  export let awaitingFirst = false;
  export let showSource = false;
  // A column that no loaded row fills is left out.
  export let showStep = true;
  export let showSession = true;
  export let error = '';
  export let selected: LogRow | null = null;
  export let onselect: (row: LogRow) => void = () => undefined;
  export let emptyTitle = 'No records in this range';
  export let emptyDescription = 'Choose another time or include another source.';
  export let emptyAction = '';
  export let onemptyaction: () => void = () => undefined;
  export let onretry: () => void = () => undefined;
  export let onstop: () => void = () => undefined;

  const DEFAULT_ROW = 36;
  const CAP = 4_000_000;
  const BUFFER = 30;
  const SLOW_MS = 1000;
  let viewport: HTMLDivElement;
  let rows: LogRow[] = [];
  let first = 0;
  let offset = 0;
  let rowHeight = DEFAULT_ROW;
  let active = 0;
  let request = 0;
  let ready = false;
  let pendingFocus = false;
  let priorCount = count;
  let priorRevision = revision;
  let unseen = 0;
  let slow = false;
  let slowTimer: number | undefined;

  // A quick load shows nothing. One that takes longer says so in the footer, with Stop.
  function watchLoad(on: boolean) {
    window.clearTimeout(slowTimer);
    slow = false;
    if (on) slowTimer = window.setTimeout(() => slow = true, SLOW_MS);
  }

  $: watchLoad(loading);
  $: height = Math.min(CAP, count * rowHeight);
  $: if (ready && (count !== priorCount || revision !== priorRevision)) {
    if (revision === priorRevision && count > priorCount && viewport?.scrollTop > rowHeight / 2) {
      void keepPosition(priorCount);
    } else {
      unseen = 0;
      void loadAt(active);
    }
    priorCount = count;
    priorRevision = revision;
  }

  async function keepPosition(previous: number) {
    const version = ++request;
    const top = viewport.scrollTop;
    const place = screenPlace(top, previous);
    const anchor = rows[Math.floor(place) - first];
    const index = anchor ? await db.place(anchor.id).catch(() => -1) : -1;
    await tick();
    if (version !== request || !viewport || viewport.scrollTop !== top) return;
    const added = index < 0 ? count - previous : count - 1 - index - Math.floor(place);
    unseen += Math.max(0, added);
    active += added;
    viewport.scrollTop = topOf(place + added);
    await loadAt(Math.floor(place + added));
  }

  function screenPlace(top: number, total = count): number {
    const visible = viewport?.clientHeight || 432;
    const virtual = total * rowHeight;
    const scroll = Math.min(CAP, virtual) - visible;
    return scroll > 0 ? top * (virtual - visible) / scroll / rowHeight : 0;
  }

  function topOf(place: number): number {
    const visible = viewport?.clientHeight || 432;
    const virtual = count * rowHeight;
    return virtual > visible ? Math.max(0, Math.min(height - visible, place * rowHeight * (height - visible) / (virtual - visible))) : 0;
  }

  async function loadAt(place: number) {
    const version = ++request;
    if (viewport) delete viewport.dataset.drawn;
    if (!count) {
      rows = []; first = 0; offset = 0;
      await tick();
      if (version === request && viewport) viewport.dataset.drawn = String(Math.round(viewport.scrollTop));
      return;
    }
    const visible = Math.max(12, Math.ceil((viewport?.clientHeight || 432) / rowHeight));
    const from = Math.max(0, Math.min(count - 1, place) - BUFFER);
    const to = Math.min(count, from + visible + BUFFER * 2);
    const answer = await db.page(count - to, to - from).catch(() => []);
    if (version !== request) return;
    first = from;
    const scrollTop = viewport?.scrollTop || 0;
    offset = virtualWindowTop({ count, first, rendered: answer.length, rowHeight, scrollTop, viewportHeight: viewport?.clientHeight || 432, place: screenPlace(scrollTop) });
    rows = [...answer].reverse();
    await tick();
    const measured = viewport?.querySelector<HTMLElement>('[role="row"][data-id]')?.getBoundingClientRect().height || rowHeight;
    if (Math.abs(measured - rowHeight) > 0.5) {
      rowHeight = measured;
      await tick();
      void loadAt(Math.floor(screenPlace(viewport?.scrollTop || 0)));
      return;
    }
    offset = virtualWindowTop({ count, first, rendered: rows.length, renderedHeight: viewport?.querySelector<HTMLElement>('.logs-rows')?.getBoundingClientRect().height, rowHeight, scrollTop, viewportHeight: viewport?.clientHeight || 432, place: screenPlace(scrollTop) });
    await tick();
    if (version !== request) return;
    if (viewport) viewport.dataset.drawn = String(Math.round(viewport.scrollTop));
    if (pendingFocus) {
      pendingFocus = false;
      viewport?.querySelector<HTMLElement>(`[data-place="${active}"]`)?.focus({ preventScroll: true });
    }
  }

  function scroll() {
    if (viewport.scrollTop < rowHeight / 2) unseen = 0;
    const place = Math.max(0, Math.min(count - 1, Math.floor(screenPlace(viewport.scrollTop))));
    if (place < first + 5 || place > first + rows.length - 8) void loadAt(place);
    else viewport.dataset.drawn = String(Math.round(viewport.scrollTop));
  }

  async function go(place: number, focus = true) {
    if (!count) return;
    active = Math.max(0, Math.min(count - 1, place));
    const visible = Math.max(1, Math.floor((viewport?.clientHeight || 432) / rowHeight));
    const current = screenPlace(viewport?.scrollTop || 0);
    if (active < current || active >= current + visible) viewport.scrollTop = topOf(active < current ? active : active - visible + 1);
    pendingFocus = focus;
    if (active < first || active >= first + rows.length) await loadAt(active);
    else {
      await tick();
      pendingFocus = false;
      viewport?.querySelector<HTMLElement>(`[data-place="${active}"]`)?.focus({ preventScroll: true });
    }
    if (selected) {
      const row = rows[active - first];
      if (row) onselect(row);
    }
  }

  function keydown(event: KeyboardEvent, place: number, row: LogRow) {
    if (event.altKey || event.ctrlKey || event.metaKey) return;
    const page = Math.max(1, Math.floor((viewport?.clientHeight || 432) / rowHeight) - 1);
    const target = ({ ArrowDown: place + 1, ArrowUp: place - 1, Home: 0, End: count - 1, PageDown: place + page, PageUp: place - page } as Record<string, number>)[event.key];
    if (target !== undefined) { event.preventDefault(); void go(target); }
    else if (event.key === 'Enter' || event.key === ' ') { event.preventDefault(); onselect(row); }
  }

  const levelClass = (level: string) => level === 'error' ? 'text-bad' : level === 'warn' ? 'text-warn' : level === 'info' ? 'text-muted' : 'text-faint';
  const dotClass = (level: string) => level === 'error' ? 'bg-bad' : level === 'warn' ? 'bg-warn' : 'bg-faint';
  const fields = (row: LogRow, inColumn: boolean) => Object.entries(row.data && typeof row.data === 'object' ? row.data as Record<string, unknown> : {}).filter(([key, value]) => !['last_lines', 'err', 'message'].includes(key) && !(key === 'source' && inColumn && row.source) && value !== null && typeof value !== 'object').slice(0, 4).map(([key, value]) => `${key}=${String(value).slice(0, 80)}`).join(' ');

  // On a phone the source stands after the event, so a row keeps its two lines and its height.
  // Beside open details only the message and what names the row stay, so the message keeps 300 px.
  $: wide = !selected;
  // Tailwind makes only the classes written out in full, so every set of columns stands here whole.
  const columnSets: Record<string, string> = {
    step_source_session: 'desk:grid-cols-[92px_56px_150px_112px_96px_62px_minmax(0,1fr)]',
    step_source: 'desk:grid-cols-[92px_56px_150px_112px_96px_minmax(0,1fr)]',
    step_session: 'desk:grid-cols-[92px_56px_160px_120px_76px_minmax(0,1fr)]',
    source_session: 'desk:grid-cols-[92px_56px_150px_96px_62px_minmax(0,1fr)]',
    step: 'desk:grid-cols-[92px_56px_160px_120px_minmax(0,1fr)]',
    source: 'desk:grid-cols-[92px_56px_150px_96px_minmax(0,1fr)]',
    session: 'desk:grid-cols-[92px_56px_160px_76px_minmax(0,1fr)]',
    '': 'desk:grid-cols-[92px_56px_160px_minmax(0,1fr)]'
  };
  $: deskColumns = wide
    ? columnSets[[showStep && 'step', showSource && 'source', showSession && 'session'].filter(Boolean).join('_')]
    : 'desk:grid-cols-[92px_56px_minmax(0,150px)_minmax(300px,1fr)]';
  $: phoneColumns = showSource ? 'grid-cols-[60px_48px_minmax(0,1fr)_auto]' : 'grid-cols-[60px_48px_minmax(0,1fr)]';

  onMount(() => { ready = true; void loadAt(0); });
  onDestroy(() => window.clearTimeout(slowTimer));
</script>

<div class="-mx-4 flex min-h-[360px] flex-col overflow-hidden border-y border-line bg-ink-950 tab:mx-0 tab:rounded-panel tab:border desk:min-h-0">
  <div role="grid" aria-readonly="true" aria-label="Log rows" aria-rowcount={count + 1} class="flex min-h-0 flex-1 flex-col">
    <div role="rowgroup" class="sr-only desk:not-sr-only">
      <div role="row" aria-rowindex="1" class={`grid h-8 items-center gap-x-3 border-b border-line px-3 text-xs font-semibold uppercase tracking-wider text-faint ${deskColumns}`}><span role="columnheader">Time</span><span role="columnheader">Level</span><span role="columnheader">Event</span>{#if wide}{#if showStep}<span role="columnheader">Step</span>{/if}{#if showSource}<span role="columnheader">Source</span>{/if}{#if showSession}<span role="columnheader">Session</span>{/if}{/if}<span role="columnheader">Message</span></div>
    </div>
    {#if error}<div class="grid flex-1 place-items-center p-6 text-center" role="alert"><div><h2 class="heading text-bad">Activity could not be loaded</h2><p class="mt-1 text-muted">{error}</p><button type="button" class="btn mt-3" on:click={onretry}>Try again</button></div></div>
    {:else if (loading || awaitingFirst) && !count}
      <div class="flex flex-1 flex-col gap-3 p-4 text-muted" role="status">
        <p>Loading log rows</p>
        <div class="space-y-3 motion-safe:animate-pulse" aria-hidden="true">
          {#each Array(5) as _}<div class="h-7 rounded-ctl bg-ink-800"></div>{/each}
        </div>
      </div>
    {:else}
      <div bind:this={viewport} role="rowgroup" class={`logs-viewport [overflow-anchor:none] relative max-h-[60vh] min-h-0 flex-1 overflow-y-auto ${selected ? 'desk:max-h-[360px]' : 'desk:max-h-none'}`} on:scroll={scroll}>
        {#if !count && emptyTitle}<div class="grid min-h-[320px] place-items-center p-6 text-center" role="status"><div><h2 class="heading">{emptyTitle}</h2>{#if emptyDescription}<p class="mt-1 text-muted">{emptyDescription}</p>{/if}{#if emptyAction}<button type="button" class="btn mt-3" on:click={onemptyaction}>{emptyAction}</button>{/if}</div></div>
        {:else if count}<div class="logs-space relative" style={`height:${height}px`}>
          <div class="logs-rows absolute inset-x-0" style={`transform:translateY(${offset}px)`}>
            {#each rows as row, index (row.id)}
              {@const place = first + index}
              <div role="row" aria-rowindex={place + 2} aria-selected={selected?.id === row.id} data-id={row.id} data-place={place} tabindex={place === active ? 0 : -1} on:focus={() => active = place} on:click={() => onselect(row)} on:keydown={(event) => keydown(event, place, row)} class={`logs-row grid min-h-11 min-w-0 cursor-pointer items-baseline gap-x-3 gap-y-0.5 border-b border-line/50 px-4 py-2 font-mono text-xs hover:bg-ink-800 focus-visible:outline-offset-[-2px] aria-selected:bg-ink-700 aria-selected:shadow-[inset_2px_0_0_var(--color-accent)] tab:px-3 desk:h-9 desk:min-h-0 desk:items-center desk:py-0 ${phoneColumns} ${deskColumns}`}>
                <span role="gridcell" class="logs-time text-faint" title={row.exact === 0 ? 'The time is estimated' : undefined}>{row.exact === 0 ? '≈ ' : ''}{clockTime(row.ts, zone)}{#if row.exact !== 0}<span class="hidden text-faint desk:inline">.{String(new Date(row.ts).getMilliseconds()).padStart(3, '0')}</span>{/if}</span>
                <span role="gridcell" class={`logs-level inline-flex items-center gap-1.5 uppercase ${levelClass(row.level)}`}><i class={`dot ${dotClass(row.level)}`} aria-hidden="true"></i>{row.level}</span>
                <span role="gridcell" class="logs-event truncate text-fg">{row.event}</span>
                {#if showStep}<span role="gridcell" class={`logs-step col-span-2 truncate text-muted desk:col-span-1 ${wide ? '' : 'desk:hidden'}`}>{String(row.step || row.schedule || '').replace(/\.md$/, '') || '—'}</span>{/if}
                {#if showSource}<span role="gridcell" data-col="source" class={`max-w-[110px] truncate text-muted max-desk:col-start-4 max-desk:row-start-1 ${wide ? '' : 'desk:hidden'}`}>{row.source || '—'}</span>{/if}
                <span role="gridcell" data-col="session" class={`hidden truncate text-muted ${wide && showSession ? 'desk:block' : ''}`}>{row.session ? String(row.session).slice(0, 8) : '—'}</span>
                <span role="gridcell" class={`logs-message min-w-0 truncate text-muted ${showStep ? showSource ? 'max-desk:col-span-2' : '' : 'max-desk:col-span-full'}`}>{row.message}{#if fields(row, showSource && wide)}{' '}<span class="logs-fields hidden text-faint tab:inline"> {fields(row, showSource && wide)}</span>{/if}</span>
              </div>
            {/each}
          </div>
        </div>{/if}
        {#if unseen}<button type="button" use:noticeClear class="logs-newest sticky bottom-3 left-1/2 z-10 -translate-x-1/2 rounded-full border border-line-strong bg-ink-700 px-3 py-1.5 text-xs text-fg shadow-float" on:click={() => { unseen = 0; void go(0); }}>{unseen} newer {unseen === 1 ? 'row' : 'rows'} ↑</button>{/if}
      </div>
    {/if}
  </div>
  <p class="flex h-10 flex-none items-center gap-2 border-t border-line px-4 text-xs text-faint tab:px-3 desk:h-8"><span><span class="font-mono text-muted">{count.toLocaleString('en-US')}</span> of {plural(total, 'row')}</span>{#if rangeLoaded !== null}<span aria-hidden="true">·</span><span class="truncate">{rangeLoaded ? 'range loaded' : 'partial range'}</span>{/if}{#if slow}<span class="ml-auto flex h-full flex-none items-center gap-1"><span role="status">Loading…</span><button type="button" data-log="stop" class="h-full rounded-ctl px-2 font-medium text-muted hover:text-fg" on:click={onstop}>Stop</button></span>{/if}</p>
</div>
