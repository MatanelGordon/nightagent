<script lang="ts">
  import { onMount, tick } from 'svelte';
  import { apiURL, requestJSON } from '../../lib/api';
  import type { Run, StatusResponse } from '../../lib/timeline/run-data';
  import Empty from '../../lib/ui/Empty.svelte';
  import Icon from '../../lib/ui/Icon.svelte';
  import { createLogsEngine, type CountsResult, type LogFilter, type LogRange, type LogRow, type LogsDB, type LogsInfo, type LogsPageHooks } from '../engine';
  import Details from './Details.svelte';
  import Filters from './Filters.svelte';
  import LogList from './LogList.svelte';
  import TimeBar from './TimeBar.svelte';
  import { shortTime } from './time';

  type Engine = { db: LogsDB; page: LogsPageHooks; chat: unknown };
  type Info = LogsInfo & { log?: { writable?: boolean; error?: string; since?: string; newest?: string }; chat?: Record<string, unknown> };
  type Fetcher = (input: RequestInfo | URL, init?: RequestInit) => Promise<Response>;

  export let title = 'Logs';
  export let fetcher: Fetcher = fetch;
  export let poll = true;
  export let engineFactory: (options?: Parameters<typeof createLogsEngine>[0]) => Engine = createLogsEngine;

  const engine = engineFactory({ fetcher, baseURI: window.location.href });
  const { db, page } = engine;
  const EMPTY_COUNTS: CountsResult = { levels: {}, events: {}, runs: {}, steps: {}, total: 0 };
  const DAY = 86_400_000;
  let info: Info | null = null;
  let dbState = { ...db.state };
  let counts = EMPTY_COUNTS;
  let filter: LogFilter = {};
  let selected: LogRow | null = null;
  let loading = false;
  let error = '';
  let note = '';
  let view: 'list' | 'sql' = 'list';
  let askOpen = false;
  let following = false;
  let followTimer: number | undefined;
  let infoTimer: number | undefined;
  let frame: HTMLElement;
  let sqlSlot: HTMLElement;
  let askSlot: HTMLElement;
  let rawText = '';
  let rawTitle = '';
  let rawRow: LogRow | null = null;
  let rawView: 'text' | 'line' = 'text';
  let rawNext = 0;
  let pending: { range: LogRange; filter: LogFilter } | null = null;
  let downloadOpen = false;

  $: zone = dbState.range?.zone || localStorage.getItem('nightagent.logs.zone') || Intl.DateTimeFormat().resolvedOptions().timeZone;
  $: range = dbState.range || ({ from: Date.now() - DAY, to: null, app: true, allSteps: true, steps: [], preset: 'day', zone } satisfies LogRange);
  $: summary = dbState.load ? `${dbState.rows.toLocaleString('en-US')} ${dbState.rows === 1 ? 'row' : 'rows'} · loaded ${(dbState.bytes / 1_048_576).toFixed(1)} MB` : 'Nothing is loaded yet.';
  $: if (downloadOpen) void downloadToggle();

  const options = () => ({ fetcher, baseURI: window.location.href });
  const isTime = (value?: string) => Boolean(value && !value.startsWith('0001-') && Number.isFinite(Date.parse(value)));
  const sync = () => dbState = { ...db.state };

  async function readInfo() {
    try {
      const [answer, registry] = await Promise.all([
        requestJSON<Info>('logs', options()), requestJSON<{ events: NonNullable<LogsInfo['events']> }>('logs/events', options())
      ]);
      info = { ...answer, events: registry.events };
      page.setInfo(info);
      if (info.log?.writable === false) error = `NightAgent cannot write its log${info.log.since ? ` since ${shortTime(info.log.since, answer.timezone || zone)}` : ''}: ${info.log.error || 'unknown error'}`;
    } catch (caught) {
      error = caught instanceof Error ? caught.message : String(caught);
    } finally {
      if (poll) infoTimer = window.setTimeout(readInfo, error ? 5_000 : 60_000);
    }
  }

  async function routedRange(): Promise<{ range: LogRange; filter: LogFilter }> {
    let parts: string[];
    try { parts = window.location.hash.replace(/^#\/?logs\/?/, '').split('/').filter(Boolean).map(decodeURIComponent); }
    catch { parts = []; }
    const fallback = { range: { from: Date.now() - DAY, to: null, app: true, allSteps: true, steps: [], preset: 'day', zone } as LogRange, filter: {} };
    if (!['run', 'step'].includes(parts[0]) || !parts[1]) return fallback;
    const status = await requestJSON<StatusResponse>('status?limit=20', options());
    let run = status.runs.find((item) => item.id === parts[1]);
    if (!run && status.runs.length) run = await requestJSON<Run>(`runs/${encodeURIComponent(parts[1])}`, options()).catch(() => undefined);
    const step = parts[0] === 'step' ? run?.steps.find((item) => item.name === parts[2]) : undefined;
    if (!run || parts[0] === 'step' && !step) throw new Error(parts[0] === 'step' ? 'This step could not be found.' : 'This run could not be found.');
    const subject = step || run;
    const started = Date.parse(subject.started) || Date.parse(run.started) || Date.now();
    const finished = isTime(subject.finished) ? Date.parse(subject.finished) : Date.now();
    return {
      range: { from: started - 60_000, to: finished + 60_000, app: true, allSteps: parts[0] !== 'step', steps: step ? [`${run.id}/${step.name}`] : [], preset: 'custom', zone },
      filter: step ? { run: run.id, step: step.name } : { run: run.id }
    };
  }

  async function refreshCounts() {
    counts = await db.counts(filter).catch(() => EMPTY_COUNTS);
    sync();
  }

  function rangeQuery(next: LogRange): string {
    const query = new URLSearchParams({ from: new Date(Number(next.from)).toISOString() });
    if (next.to !== null && next.to !== undefined && next.to !== '') query.set('to', new Date(Number(next.to)).toISOString());
    if (next.app) query.set('app', '1');
    if (next.allSteps) query.set('steps', 'all');
    for (const step of next.steps || []) query.append('step', step);
    return query.toString();
  }

  async function load(next: LogRange, nextFilter: LogFilter = {}, confirmed = false) {
    if (!confirmed) {
      try {
        const estimate = await requestJSON<{ rows: number; bytes: number }>(`logs/size?${rangeQuery(next)}`, options());
        if (estimate.rows > 100_000 || estimate.bytes > 100 * 1_048_576) {
          const rows = Math.round(estimate.rows / 1000) * 1000;
          note = `About ${rows.toLocaleString('en-US')} rows, ${Math.round(estimate.bytes / 1_048_576).toLocaleString('en-US')} MB to read on the server.`;
          pending = { range: next, filter: nextFilter };
          return;
        }
      } catch { /* the range request gives the authoritative error */ }
    }
    pending = null;
    if (next.to !== null && next.to !== undefined && next.to !== '' && Math.abs(Date.now() - Number(next.to)) > 60_000) {
      following = false;
      if (followTimer) window.clearTimeout(followTimer);
    }
    loading = true;
    error = '';
    note = '';
    selected = null;
    sync();
    try {
      const result = await page.load(next);
      if (result.reason && result.reason !== 'replaced') {
        const until = result.moreFrom || db.state.moreFrom;
        if (result.reason === 'stopped') note = `Stopped.${until ? ` Loaded up to ${shortTime(until, String(next.zone || zone))}.` : ''}`;
        else if (result.reason === 'cut') note = until ? `Loaded up to ${shortTime(until, String(next.zone || zone))}.` : 'The connection broke off.';
        else if (result.reason === 'limit') note = `Loaded ${shortTime(next.from, String(next.zone || zone))} to ${shortTime(until, String(next.zone || zone))}. The rest of the range is not loaded.`;
        else error = result.message || `The range stopped: ${result.reason}.`;
      }
      filter = nextFilter;
      await page.setFilter(filter);
      await refreshCounts();
      if (result.note) note = [note, result.note].filter(Boolean).join(' ');
      if (result.damaged) note = [note, `${result.damaged.toLocaleString('en-US')} damaged ${result.damaged === 1 ? 'line was' : 'lines were'} skipped.`].filter(Boolean).join(' ');
    } catch (caught) {
      error = caught instanceof Error ? caught.message : String(caught);
    } finally { loading = false; sync(); }
  }

  async function initial() {
    try {
      if (db.state.load && window.location.hash === '#logs') { await refreshCounts(); return; }
      const target = await routedRange();
      await load(target.range, target.filter);
    } catch (caught) { error = caught instanceof Error ? caught.message : String(caught); }
  }

  async function applyFilter(next: LogFilter) {
    filter = next;
    selected = null;
    try { await page.setFilter(filter); await refreshCounts(); }
    catch (caught) { error = caught instanceof Error ? caught.message : String(caught); }
  }

  async function continueRange(kind: 'continue' | 'from') {
    loading = true;
    note = '';
    try {
      const result = await page.more(kind);
      sync();
      if (result.reason) {
        const until = result.moreFrom || db.state.moreFrom;
        note = until ? `Loaded up to ${shortTime(until, zone)}.` : result.message || `The range stopped: ${result.reason}.`;
      }
      await refreshCounts();
    } catch (caught) { error = caught instanceof Error ? caught.message : String(caught); }
    finally { loading = false; sync(); }
  }

  function showSQL(wanted: LogFilter) {
    view = 'sql';
    page.openSql(db.sqlOf(wanted));
  }

  function tabKey(event: KeyboardEvent, current: 'list' | 'sql') {
    if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) return;
    event.preventDefault();
    view = event.key === 'Home' || event.key === 'ArrowLeft' && current === 'sql' ? 'list' : 'sql';
    frame.querySelector<HTMLButtonElement>(`[data-log-tab="${view}"]`)?.focus();
  }

  async function tickFollow() {
    if (!following || document.hidden) return;
    try {
      const result = await page.more('follow');
      sync();
      if (result.reason === 'limit') { following = false; note = 'The page reached its row limit. Choose a shorter range.'; }
      await refreshCounts();
    } catch (caught) { note = caught instanceof Error ? caught.message : String(caught); }
    if (following) followTimer = window.setTimeout(tickFollow, 2_000);
  }

  function follow() {
    if (range.to !== null && range.to !== undefined && range.to !== '' && Math.abs(Date.now() - Number(range.to)) > 60_000) return;
    following = !following;
    if (followTimer) window.clearTimeout(followTimer);
    if (following) {
      void load({ ...range, to: null });
      void tickFollow();
    }
  }

  async function saveRows(kind: 'csv' | 'jsonl') {
    try {
      const file = await db.export(db.sqlOf(filter), kind);
      const href = URL.createObjectURL(file.blob);
      const stamp = new Date().toISOString().slice(0, 16).replace(/[-:T]/g, (mark) => mark === 'T' ? '-' : '');
      const link = document.createElement('a');
      link.href = href; link.download = `nightagent-rows-${stamp}.${kind === 'csv' ? 'csv' : 'jsonl'}`; link.click();
      URL.revokeObjectURL(href);
      note = `${file.rows.toLocaleString('en-US')} ${file.rows === 1 ? 'row' : 'rows'} saved.`;
    } catch (caught) { error = caught instanceof Error ? caught.message : String(caught); }
  }

  async function failedCommands(row: LogRow) {
    selected = null;
    const run = String(row.run || '');
    const step = String(row.step || '');
    if (!run || !step) return;
    if (!db.state.range?.allSteps && !db.state.sources.includes(`${run}/${step}`)) {
      try {
        const added = await page.addStep(run, step);
        if (added.reason && !added.added) {
          note = `The session of ${step.replace(/\.md$/, '')} could not be added: ${added.message || added.reason}.`;
          return;
        }
      } catch (caught) {
        note = `The session of ${step.replace(/\.md$/, '')} could not be added: ${caught instanceof Error ? caught.message : String(caught)}`;
        return;
      }
    }
    let answer = await page.setFilter({ run, step, events: ['session.tool_failed'] });
    filter = { run, step, events: ['session.tool_failed'] };
    if (!answer.count) {
      filter = { run, step, sql: `select id from logs where run = '${run.replaceAll("'", "''")}' and step = '${step.replaceAll("'", "''")}' and area = 'session' order by ts desc, id desc limit 20` };
      answer = await page.setFilter(filter);
      note = 'No command failed in this session. Its last 20 rows are shown instead.';
    } else note = `${answer.count === 1 ? 'The command' : `The ${answer.count} commands`} that failed in the session of ${step.replace(/\.md$/, '')}.`;
    await refreshCounts();
  }

  async function raw(row: LogRow, kind: 'text' | 'line') {
    try {
      const result = await db.raw({ ref: row.ref, view: kind, offset: 0, length: 262_144 });
      rawTitle = kind === 'text' ? 'Full text' : 'Raw line';
      rawText = result.text;
      rawRow = row;
      rawView = kind;
      rawNext = result.next;
    } catch (caught) { rawTitle = 'Raw text unavailable'; rawText = caught instanceof Error ? caught.message : String(caught); }
  }

  async function moreRaw() {
    if (!rawRow || !rawNext) return;
    try {
      const result = await db.raw({ ref: rawRow.ref, view: rawView, offset: rawNext, length: 262_144 });
      rawText += result.text;
      rawNext = result.next;
    } catch (caught) { rawText += `\n${caught instanceof Error ? caught.message : String(caught)}`; rawNext = 0; }
  }

  function closeAsk() {
    askOpen = false;
    void tick().then(() => frame.querySelector<HTMLElement>('[data-log=open-ask]')?.focus());
  }

  function windowKey(event: KeyboardEvent) {
    downloadKey(event);
    if (event.key === 'Escape' && askOpen) { event.preventDefault(); closeAsk(); }
  }

  function downloadKey(event: KeyboardEvent) {
    if (!downloadOpen) return;
    const items = [...frame.querySelectorAll<HTMLElement>('[role=menuitem]')];
    const current = items.indexOf(document.activeElement as HTMLElement);
    const target = ({ ArrowDown: (current + 1) % items.length, ArrowUp: (current - 1 + items.length) % items.length, Home: 0, End: items.length - 1 } as Record<string, number>)[event.key];
    if (target !== undefined) { event.preventDefault(); items[target]?.focus(); return; }
    if (event.key === ' ' && document.activeElement?.tagName === 'A') { event.preventDefault(); (document.activeElement as HTMLElement).click(); return; }
    if (event.key !== 'Escape' && event.key !== 'Tab') return;
    if (event.key === 'Escape') event.preventDefault();
    downloadOpen = false;
    if (event.key === 'Escape') frame.querySelector<HTMLElement>('[data-log=download]')?.focus();
  }

  async function downloadToggle() {
    if (!downloadOpen) return;
    await tick();
    frame.querySelector<HTMLElement>('[role=menuitem]')?.focus();
  }

  onMount(() => {
    const off = [
      page.on('load', () => { loading = true; sync(); }),
      page.on('progress', () => sync()), page.on('reading', () => sync()),
      page.on('rows', () => { loading = false; sync(); void refreshCounts(); }),
      page.on('filter', (event) => { const value = event as { filter: LogFilter }; filter = value.filter; sync(); })
    ];
    page.register('list', { show(input) { const id = Number((input as { id?: number })?.id); if (Number.isFinite(id)) void db.row(id).then((row) => { if (row) selected = row; }); } });
    page.mount('sql', sqlSlot, frame);
    page.mount('ask', askSlot, frame);
    page.enter();
    void readInfo();
    void initial();
    return () => {
      off.forEach((stop) => stop());
      page.leave();
      if (followTimer) window.clearTimeout(followTimer);
      if (infoTimer) window.clearTimeout(infoTimer);
    };
  });
</script>

<svelte:window on:keydown={windowKey} />
<section bind:this={frame} data-route="logs" data-log-page aria-label={title} aria-busy={loading} class="min-w-0">
  <h1 class="sr-only">{title}</h1>
  <div class="mb-3 flex flex-wrap items-center gap-2">
    <div class="seg" role="tablist" aria-label="Views of the log"><button type="button" role="tab" id="logs-tab-list" data-log-tab="list" class="seg-item max-tab:h-9" aria-selected={view === 'list'} tabindex={view === 'list' ? 0 : -1} on:click={() => view = 'list'} on:keydown={(event) => tabKey(event, 'list')}><Icon name="list" />List</button><button type="button" role="tab" id="logs-tab-sql" data-log-tab="sql" class="seg-item max-tab:h-9" aria-selected={view === 'sql'} tabindex={view === 'sql' ? 0 : -1} on:click={() => view = 'sql'} on:keydown={(event) => tabKey(event, 'sql')}><Icon name="sql" />SQL</button></div>
    <div class="ml-auto flex items-center gap-1 desk:order-last"><button type="button" data-log="open-ask" class="btn-quiet max-tab:size-10 max-tab:justify-center max-tab:px-0" aria-label="Ask about these rows" aria-expanded={askOpen} on:click={() => { askOpen = !askOpen; if (askOpen) page.ask(''); }}><Icon name="ask" size="text-accent" /><span class="sr-only tab:not-sr-only">Ask</span></button><button type="button" data-log="follow" class="btn-quiet max-tab:size-10 max-tab:justify-center max-tab:px-0" aria-pressed={following} disabled={range.to !== null && range.to !== undefined && range.to !== '' && Math.abs(Date.now() - Number(range.to)) > 60_000} on:click={follow}><Icon name="follow" /><span class="sr-only tab:not-sr-only">Follow</span></button><details class="relative" bind:open={downloadOpen}><summary data-log="download" class="btn-icon max-tab:size-10 cursor-pointer list-none [&::-webkit-details-marker]:hidden" aria-label="Download this range"><Icon name="download" /></summary><div class="float absolute right-0 z-30 mt-1 w-64 p-1.5" role="menu" aria-label="Download"><button type="button" role="menuitem" class="btn-quiet w-full" on:click={() => saveRows('csv')}>These rows as CSV</button><button type="button" role="menuitem" class="btn-quiet w-full" on:click={() => saveRows('jsonl')}>These rows as JSON lines</button><a role="menuitem" class="btn-quiet w-full" download href={apiURL(`logs/download?format=jsonl&${rangeQuery(range)}`)}>The whole range as JSON lines</a><a role="menuitem" class="btn-quiet w-full" download href={apiURL(`logs/download?format=text&${rangeQuery(range)}`)}>The whole range as plain text</a>{#each Object.keys(counts.runs) as run}<a role="menuitem" class="btn-quiet w-full" download href={apiURL(`logs/download?run=${encodeURIComponent(run)}`)}>Run {run} as ZIP</a>{/each}</div></details></div>
    <TimeBar value={range} {loading} onstop={() => db.stopLoad()} onchange={(next) => load(next)} />
  </div>

  {#if info && !db.supported}<section class="panel mb-3 p-5"><h2 class="text-[15px] font-semibold">This browser cannot show the log</h2><p class="mt-1 text-muted">It has no WebAssembly or no web workers. NightAgent can still make files for you.</p><a class="btn mt-3" data-log-downloads download href={apiURL(`logs/download?format=jsonl&from=${encodeURIComponent(new Date(Date.now() - DAY).toISOString())}&app=1`)}>The last 24 hours as JSON lines</a></section>{/if}
  <div data-area="banner" class="mb-3 space-y-2" aria-live="polite">{#if error}<p class="rounded-ctl border border-bad/30 bg-bad/10 px-3 py-2 text-bad" role="alert">{error}</p>{/if}{#if note}<div class="flex flex-wrap items-center gap-2 rounded-ctl border border-warn/30 bg-warn/10 px-3 py-2 text-warn" role="status"><span>{note}</span>{#if pending}<button type="button" class="btn ml-auto" on:click={() => load(pending!.range, pending!.filter, true)}>Load</button>{:else if dbState.reason === 'stopped' || dbState.reason === 'cut'}<button type="button" class="btn ml-auto" on:click={() => continueRange('continue')}>Continue</button>{:else if dbState.reason === 'limit' && dbState.moreFrom}<button type="button" class="btn ml-auto" on:click={() => continueRange('from')}>Load from {shortTime(dbState.moreFrom, zone)}</button><button type="button" class="btn-quiet" on:click={() => document.querySelector<HTMLInputElement>('[data-log=from]')?.focus()}>Choose a shorter range</button>{/if}</div>{/if}</div>

  <div data-area="list" role="tabpanel" aria-labelledby="logs-tab-list" hidden={view !== 'list'} class="space-y-3">
    <Filters {counts} value={filter} {zone} onchange={applyFilter} onshowSql={showSQL} />
    <div class={`desk:grid desk:h-[calc(100dvh-196px)] desk:min-h-[440px] desk:gap-4 ${selected ? 'desk:grid-cols-[minmax(0,1fr)_408px]' : 'desk:grid-cols-1'}`}>
      <LogList {db} count={dbState.shown} {loading} error="" {selected} onselect={(row) => selected = row} />
      <Details row={selected} {info} open={Boolean(selected)} onclose={() => selected = null} onnarrow={applyFilter} onask={(text) => { askOpen = true; page.ask(text); }} onfailed={failedCommands} onraw={raw} />
    </div>
  </div>

  <div bind:this={sqlSlot} data-testid="logs-sql-slot" data-slot="sql" data-area="sql" role="tabpanel" aria-labelledby="logs-tab-sql" hidden={view !== 'sql'}><slot name="sql"><Empty title="SQL is loading" description="The SQL workspace is supplied by the Logs SQL module." /></slot></div>
  <div id="logs-panel-ask" class="fixed bottom-20 right-4 z-40 w-[min(430px,calc(100vw-32px))] desk:bottom-6 desk:right-6" role="dialog" aria-label="Ask" hidden={!askOpen}><div class="float max-h-[min(680px,calc(100dvh-100px))] overflow-auto"><header class="flex h-12 items-center border-b border-line px-4"><h2 class="font-semibold">Ask</h2><button type="button" data-log="close-ask" class="btn-icon ml-auto" aria-label="Close Ask" on:click={closeAsk}><Icon name="x" /></button></header><div bind:this={askSlot} data-testid="logs-ask-slot" data-slot="ask" data-area="ask"><slot name="ask"><Empty title="Ask is loading" description="The Ask workspace is supplied by the Logs Ask module." /></slot></div></div></div>
  {#if rawTitle}<div class="logs-raw fixed inset-0 z-50 grid place-items-center bg-ink-950/70 p-4" role="dialog" aria-modal="true" aria-label={rawTitle}><section class="float flex max-h-[80dvh] w-full max-w-4xl flex-col"><header class="flex h-12 items-center border-b border-line px-4"><h2 class="font-semibold">{rawTitle}</h2><button type="button" class="btn-icon ml-auto" aria-label="Close raw text" on:click={() => rawTitle = ''}><Icon name="x" /></button></header><pre class="min-h-0 overflow-auto whitespace-pre-wrap p-4 font-mono text-[12px] text-muted">{rawText}</pre>{#if rawNext}<footer class="border-t border-line p-3"><button type="button" class="btn" on:click={moreRaw}>More</button></footer>{/if}</section></div>{/if}
  <p class="sr-only" id="logs-summary">{summary}</p>
</section>
