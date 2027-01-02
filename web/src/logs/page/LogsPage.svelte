<script context="module" lang="ts">
  import { createLogsEngine } from '../engine';

  const sharedEngine = createLogsEngine({ fetcher: window.fetch.bind(window), baseURI: window.location.href });
  const loadedTargets = new WeakMap<object, {
    address: string;
    range: import('../engine').LogRange;
  }>();
  // When the page was left or its tab hidden, for the rows of a relative range (staleAfterAway).
  const leftAt = new WeakMap<object, number>();
  type ControlState = { view: 'list' | 'sql'; filter: import('../engine').LogFilter };
  const controlStates = new WeakMap<object, ControlState>();

  function controlStateFor(engine: object): ControlState {
    const found = controlStates.get(engine);
    if (found) return found;
    const created: ControlState = { view: 'list', filter: {} };
    controlStates.set(engine, created);
    return created;
  }

  function sharedEngineFactory(_options?: Parameters<typeof createLogsEngine>[0]) {
    return sharedEngine;
  }
</script>

<script lang="ts">
  import { words } from '../../lib/words';
  import { onMount, tick } from 'svelte';
  import { apiURL, requestJSON } from '../../lib/api';
  import { bytes, plural } from '../../lib/format';
  import { notify, resolve, resolveLoadsOnDestroy } from '../../lib/notices';
  import { parseHash } from '../../lib/router';
  import { getSources } from '../../lib/sources';
  import type { OutputState, Run, StatusResponse } from '../../lib/timeline/run-data';
  import Dialog from '../../lib/ui/Dialog.svelte';
  import Notice from '../../lib/ui/Notice.svelte';
  import Icon from '../../lib/ui/Icon.svelte';
  import AskPanel from '../ask/AskPanel.svelte';
  import type { ChatLoop } from '../ask';
  import { type CountsResult, type LogFilter, type LogRange, type LogRow, type LogsDB, type LogsInfo, type LogsPageHooks } from '../engine';
  import { loadMonaco } from '../monaco';
  import SqlTab from '../sql/SqlTab.svelte';
  import { logsHash, rangeFromAddress, renewedRange, sameAddressRange, staleAfterAway } from './address';
  import Details from './Details.svelte';
  import Filters from './Filters.svelte';
  import { tuckedCount } from './filter-view';
  import LogList from './LogList.svelte';
  import TimeBar from './TimeBar.svelte';
  import { shortTime } from './time';

  type Engine = { db: LogsDB; page: LogsPageHooks; chat: ChatLoop };
  type Info = LogsInfo & { log?: { writable?: boolean; error?: string; since?: string; newest?: string }; chat?: Record<string, unknown> };
  type Fetcher = (input: RequestInfo | URL, init?: RequestInit) => Promise<Response>;

  export let title: string = words.activity;
  export let route = 'logs';
  export let scope: 'all' | 'run' | 'step' = 'all';
  export let fetcher: Fetcher = window.fetch.bind(window);
  export let poll = true;
  // Whether Level and Filters start open; a person opens them with their buttons.
  export let controlsOpen = false;
  export let engineFactory: (options?: Parameters<typeof sharedEngineFactory>[0]) => Engine = sharedEngineFactory;
  resolveLoadsOnDestroy('logs', 'logs-info');

  const engine = engineFactory({ fetcher, baseURI: window.location.href });
  const sharesEngine = engineFactory === sharedEngineFactory;
  const controlState = controlStateFor(engine);
  const { db, page, chat } = engine;
  const EMPTY_COUNTS: CountsResult = { levels: {}, events: {}, runs: {}, steps: {}, sources: {}, total: 0 };
  const DAY = 86_400_000;
  const openedAt = Date.now();
  let info: Info | null = null;
  let dbState = { ...db.state };
  let counts = EMPTY_COUNTS;
  let logRoute = parseHash(window.location.hash);
  let filter: LogFilter = controlState.filter;
  let selected: LogRow | null = null;
  // sourceIDs is null until a row with a source is opened, and when the sources cannot be read.
  let sourceIDs: string[] | null = null;
  let loading = false;
  let infoError = '';
  let error = '';
  let note = '';
  let actionNote = '';
  let view: 'list' | 'sql' = controlState.view;
  let askOpen = false;
  let filtersOpen = controlsOpen;
  let levelOpen = controlsOpen;
  let following = false;
  let followReading = false;
  let followTimer: number | undefined;
  let infoTimer: number | undefined;
  let disposed = false;
  let frame: HTMLElement;
  let sqlSlot: HTMLElement;
  let askSlot: HTMLElement;
  let rawError = '';
  let rawText = '';
  let rawTitle = '';
  let rawRow: LogRow | null = null;
  let rawView: 'text' | 'line' = 'text';
  let rawNext = 0;
  let pending: { range: LogRange; filter: LogFilter } | null = null;
  let downloadOpen = false;
  let compact = window.innerWidth < 620;
  let listRevision = 0;
  let lastRun: { from: number; to: number | null } | undefined;
  let lastRunID = '';
  let stepOutputs: Record<string, OutputState> = {};
  let selectedStepStart = 0;
  let selectedStepEnd: number | null = null;
  let selectedStepKey = '';
  let selectedStepSession = '';
  let hiddenSelected = false;
  let requestedRange: LogRange | null = null;
  let rangeRequest = 0;
  let filterRequest = 0;
  // The newest filter this page asked for that has no answer yet. The database answers in order: an older answer is not drawn.
  let asked: LogFilter | null = null;
  let reply: Promise<unknown> = Promise.resolve(); // Done when asked has its answer, or has failed.
  let ranges = 0, askedIn = 0; // A filter that was asked before a new range took over is older than the filter of that range.
  // The filter of the rows on the screen: what the controls show again when a newer filter fails.
  let answered: LogFilter = filter;
  let scopeLoaded = false;
  let replacingRows = false;
  let infoRequest = 0;
  let infoDue = false;

  $: zone = dbState.range?.zone || localStorage.getItem('nightagent.logs.zone') || Intl.DateTimeFormat().resolvedOptions().timeZone;
  $: range = dbState.range || ({ from: openedAt - DAY, to: openedAt, app: true, ui: true, allSteps: true, steps: [], preset: 'day', zone } satisfies LogRange);
  $: controlRange = requestedRange || pending?.range || range;
  $: displayedRange = { ...controlRange, ...(following ? { to: null } : {}) };
  $: summary = dbState.load ? `${dbState.rows.toLocaleString('en-US')} ${dbState.rows === 1 ? 'row' : 'rows'} · loaded ${bytes(dbState.bytes)}` : 'Nothing is loaded yet.';
  $: routeFilter = scope === 'all' || logRoute.id === 'logs' ? {} : logRoute.params;
  $: shownFilter = Object.keys(routeFilter).length ? { ...filter, ...routeFilter } : filter;
  $: problemsOnly = shownFilter.levels?.length === 2 && shownFilter.levels.includes('error') && shownFilter.levels.includes('warn') && Object.keys(shownFilter).every((key) => key === 'levels');
  $: newest = Date.parse(String(info?.log?.newest || ''));
  $: waitingForFirstRange = !scopeLoaded && !pending && !error && !infoError;
  $: emptyTitle = !scopeLoaded || error || !dbState.rows && !dbState.complete ? '' : dbState.rows
    ? problemsOnly ? 'No problems in this range' : 'No rows match'
    : `No records between ${shortTime(range.from, zone)} and ${shortTime(range.to ?? Date.now(), zone)}.`;
  $: emptyDescription = !dbState.rows && Number.isFinite(newest) ? `The newest record is from ${shortTime(newest, zone, true)}.` : '';
  $: emptyAction = dbState.rows ? problemsOnly ? 'Show everything' : 'Clear filters' : Number.isFinite(newest) ? 'Load around it' : '';
  $: selectedOutputNote = outputStatus(selected, stepOutputs, selectedStepKey, selectedStepSession, zone).message;
  $: tucked = tuckedCount(view === 'list' ? shownFilter : {}, controlRange);
  $: controlState.view = view;
  $: controlState.filter = filter;

  const options = () => ({ fetcher, baseURI: window.location.href });
  const isTime = (value?: string) => Boolean(value && !value.startsWith('0001-') && Number.isFinite(Date.parse(value)));
  const isActive = (origin: typeof logRoute) => !disposed && origin === logRoute;
  const sync = () => dbState = { ...db.state };

  function rememberLoaded(address: string, loadedRange: LogRange) {
    loadedTargets.set(engine, {
      address,
      range: { ...loadedRange, steps: [...(loadedRange.steps || [])] }
    });
  }

  function hashChanged() {
    const next = parseHash(window.location.hash);
    // The shell remounts other pages, but reuses this one between runs or steps.
    const expected = scope === 'all' ? 'logs' : `logs-${scope}`;
    if (next.id !== expected || next.hash === logRoute.hash) return;
    logRoute = next;
    scopeLoaded = false;
    requestedRange = null;
    pending = null;
    error = '';
    note = '';
    void initial(false);
  }

  async function readInfo() {
    // Try again may come while the next poll waits: one chain of polls, not one more for each click.
    if (infoTimer !== undefined) window.clearTimeout(infoTimer);
    infoTimer = undefined;
    infoDue = false;
    const request = ++infoRequest;
    const hadInfo = info !== null || db.state.rows > 0;
    try {
      const [answer, registry, status] = await Promise.all([
        requestJSON<Info>('logs', options()), requestJSON<{ events: NonNullable<LogsInfo['events']> }>('logs/events', options()),
        requestJSON<StatusResponse>('status?limit=20', options()).catch(() => null)
      ]);
      if (disposed || request !== infoRequest) return;
      if (status?.runs) {
        const latest = status.runs.filter(run => isTime(run.started)).sort((a, b) => Date.parse(b.started) - Date.parse(a.started))[0];
        lastRun = latest ? { from: Date.parse(latest.started) - 60_000, to: isTime(latest.finished) ? Date.parse(latest.finished) + 60_000 : null } : undefined;
        lastRunID = latest?.id || '';
      }
      stepOutputs = Object.fromEntries((status?.runs || []).flatMap((run) => run.steps.filter((step) => step.output).map((step) => [`${run.id}/${step.name}`, step.output!] as const)));
      info = { ...answer, events: registry.events, step_outputs: stepOutputs };
      page.setInfo(info);
      infoError = info.log?.writable === false ? `NightAgent cannot write its log${info.log.since ? ` since ${shortTime(info.log.since, answer.timezone || zone)}` : ''}: ${info.log.error || 'unknown error'}` : '';
      resolve('load:logs-info');
    } catch (caught) {
      if (disposed || request !== infoRequest) return;
      if (hadInfo) notify({ tone: 'error', text: 'Log information could not be updated. Try again or check the Activity page.', key: 'load:logs-info' });
      else infoError = caught instanceof Error ? caught.message : String(caught);
    } finally {
      if (poll && !disposed && request === infoRequest) infoTimer = window.setTimeout(pollInfo, infoError ? 5_000 : 60_000);
    }
  }

  // A hidden tab asks the server for nothing; the read that was due happens when the tab is shown again.
  function pollInfo() {
    infoTimer = undefined;
    if (document.hidden) { infoDue = true; return; }
    void readInfo();
  }

  function tabShown() {
    if (disposed) return;
    if (document.hidden) {
      if (!leftAt.has(engine)) leftAt.set(engine, Date.now());
      return;
    }
    const left = leftAt.get(engine);
    leftAt.delete(engine);
    // Follow brings the new rows itself; a range that waits for an answer or is being read is left alone.
    if (scopeLoaded && !following && !loading && !pending && !requestedRange && logRoute.id === 'logs' && staleAfterAway(db.state.range, left)) {
      changeRange(renewedRange(db.state.range!), filter);
    }
    if (!infoDue) return;
    infoDue = false;
    void readInfo();
  }

  async function routedRange({ run: runID, step: stepName }: LogFilter): Promise<{ range: LogRange; filter: LogFilter }> {
    // The page may be open since the morning: the last 24 hours end at the moment of this load.
    const now = Date.now();
    const fallback = { range: { from: now - DAY, to: now, app: true, ui: true, allSteps: true, steps: [], preset: 'day', zone } as LogRange, filter: {} };
    if (!runID) return fallback;
    const status = await requestJSON<StatusResponse>('status?limit=20', options());
    let run = status.runs.find((item) => item.id === runID);
    if (!run && status.runs.length) run = await requestJSON<Run>(`runs/${encodeURIComponent(runID)}`, options()).catch(() => undefined);
    const step = stepName ? run?.steps.find((item) => item.name === stepName) : undefined;
    if (!run || stepName && !step) throw new Error(stepName ? 'This step could not be found.' : 'This run could not be found.');
    const subject = step || run;
    const started = Date.parse(subject.started) || Date.parse(run.started) || Date.now();
    const finished = isTime(subject.finished) ? Date.parse(subject.finished) : null;
    return {
      range: { from: started - 60_000, to: finished === null ? null : finished + 60_000, app: true, ui: true, allSteps: false, steps: step ? [`${run.id}/${step.name}`] : [], preset: 'custom', zone },
      filter: step ? { run: run.id, step: step.name } : { run: run.id }
    };
  }

  async function refreshCounts(origin = logRoute): Promise<boolean> {
    const next = await db.counts({}).catch(() => counts);
    if (!isActive(origin)) return false;
    counts = next;
    sync();
    return true;
  }

  function rangeQuery(next: LogRange): string {
    const query = new URLSearchParams({ from: new Date(Number(next.from)).toISOString() });
    if (next.to !== null && next.to !== undefined && next.to !== '') query.set('to', new Date(Number(next.to)).toISOString());
    if (next.app) query.set('app', '1');
    if (next.ui) query.set('ui', '1');
    if (next.allSteps) query.set('steps', 'all');
    for (const step of next.steps || []) query.append('step', step);
    return query.toString();
  }

  async function load(next: LogRange, nextFilter: LogFilter = {}, confirmed = false) {
    const origin = logRoute;
    const request = ++rangeRequest;
    if (pending) { pending = null; note = ''; }
    let estimate: { rows: number; bytes: number } | undefined;
    if (!confirmed) {
      try {
        estimate = await requestJSON(`logs/size?${rangeQuery(next)}`, options());
      } catch { /* Ask before loading an unknown amount of data. */ }
    }
    if (disposed || origin !== logRoute || request !== rangeRequest) return;
    if (!confirmed && (!estimate || !Number.isFinite(estimate.rows) || !Number.isFinite(estimate.bytes))) {
      note = 'The size of this range could not be estimated. Load it anyway?';
      pending = { range: next, filter: nextFilter };
      return;
    }
    if (estimate && (estimate.rows > 50_000 || estimate.bytes > 20 * 1_048_576)) {
      const rows = Math.round(estimate.rows / 1000) * 1000;
      note = `About ${rows.toLocaleString('en-US')} rows, ${bytes(estimate.bytes)} to read on the server.`;
      pending = { range: next, filter: nextFilter };
      return;
    }
    pending = null;
    if (!canFollow(next)) {
      following = false;
      if (followTimer !== undefined) window.clearTimeout(followTimer);
      followTimer = undefined;
    }
    loading = true;
    const hadContent = scopeLoaded || dbState.rows > 0;
    error = '';
    note = ''; actionNote = '';
    selected = null;
    answered = filter = nextFilter; filterRequest++; ranges++;
    sync();
    let loadFailed = false;
    let outcome: Awaited<ReturnType<typeof page.load>> | undefined;
    try {
      const result = outcome = await page.load(next);
      if (!isActive(origin) || request !== rangeRequest) return result;
      if (result.reason === 'replaced') return result;
      rememberLoaded(origin.hash, next);
      if (result.reason) {
        const until = result.moreFrom || db.state.moreFrom;
        if (result.reason === 'stopped') note = `Stopped.${until ? ` Loaded up to ${shortTime(until, String(next.zone || zone))}.` : ''}`;
        else if (result.reason === 'cut') note = until ? `Loaded up to ${shortTime(until, String(next.zone || zone))}.` : 'The connection broke off.';
        else if (result.reason === 'limit') note = `Loaded ${shortTime(next.from, String(next.zone || zone))} to ${shortTime(until, String(next.zone || zone))}. The rest of the range is not loaded.`;
        else {
          loadFailed = true;
          const message = result.message || `The range stopped: ${result.reason}.`;
          if (hadContent || db.state.rows > 0) notify({ tone: 'error', text: 'The log range could not be loaded. Try again or choose a shorter range.', key: 'load:logs' });
          else error = message;
        }
      }
      if (asked) { // A newer choice is still out: its answer, or its failure, decides which filter is set.
        while (asked) await reply;
        if (!isActive(origin) || request !== rangeRequest) return result;
      }
      await ask(filter);
      if (!isActive(origin) || request !== rangeRequest) return result;
      scopeLoaded = true;
      if (!await refreshCounts(origin) || request !== rangeRequest) return result;
      if (result.note) note = [note, result.note].filter(Boolean).join(' ');
      if (result.damaged) note = [note, `${result.damaged.toLocaleString('en-US')} damaged ${result.damaged === 1 ? 'line was' : 'lines were'} skipped.`].filter(Boolean).join(' ');
      if (!loadFailed) resolve('load:logs');
    } catch (caught) {
      if (isActive(origin)) {
        if (hadContent || db.state.rows > 0) notify({ tone: 'error', text: 'The log range could not be loaded. Try again or choose a shorter range.', key: 'load:logs' });
        else error = caught instanceof Error ? caught.message : String(caught);
      }
    } finally {
      if (isActive(origin)) {
        if (request === rangeRequest) replacingRows = false;
        loading = db.state.loading;
        sync();
      }
    }
    if (isActive(origin) && request === rangeRequest) checkScope(); // A filter drawn before the scope was loaded may have left the run.
    return outcome;
  }

  async function initial(preserveLoaded = true) {
    let origin = logRoute;
    const address = origin.hash;
    try {
      const loaded = loadedTargets.get(engine);
      // One rule for every way back: after a long time away the rows of a relative range are read again.
      const stale = preserveLoaded && Boolean(db.state.load) && staleAfterAway(db.state.range, leftAt.get(engine));
      if (preserveLoaded) leftAt.delete(engine);
      if (stale && address === '#activity') {
        const renewed = renewedRange(db.state.range!);
        replaceLogsAddress(logsHash(renewed));
        origin = logRoute;
        await load(renewed, {});
        return;
      }
      if (preserveLoaded && db.state.load && address === '#activity') {
        replaceLogsAddress(db.state.range ? logsHash(db.state.range) : '#activity');
        origin = logRoute;
        if (await refreshCounts(origin)) scopeLoaded = true;
        return;
      }
      let target: { range: LogRange; filter: LogFilter };
      if (origin.id === 'logs' && address.includes('?')) {
        const addressed = rangeFromAddress(origin.params, zone, lastRun);
        target = addressed ? { range: addressed, filter: {} } : await routedRange({});
        const canonical = addressed ? logsHash(addressed) : '#activity';
        if (canonical !== address) {
          replaceLogsAddress(canonical);
          origin = logRoute;
        }
        if (db.state.load && !stale && sameAddressRange(db.state.range, target.range)) {
          if (await refreshCounts(origin)) scopeLoaded = true;
          return;
        }
      } else {
        if (db.state.load && !stale && loaded?.address === address && sameAddressRange(db.state.range, loaded.range)) {
          if (await refreshCounts(origin)) scopeLoaded = true;
          return;
        }
        target = await routedRange(origin.params);
      }
      if (disposed || origin !== logRoute) return;
      await load(target.range, target.filter);
    } catch (caught) {
      if (origin === logRoute) {
        if (scopeLoaded) notify({ tone: 'error', text: 'The log range could not be loaded. Try again or choose a shorter range.', key: 'load:logs' });
        else error = caught instanceof Error ? caught.message : String(caught);
      }
    }
  }

  // Returns the engine's own promise: a wrapper would resume the callers later, and scopeLoaded would be set too late.
  function ask(next: LogFilter) {
    const mine = asked = { ...next };
    askedIn = ranges;
    const answer = page.setFilter(mine);
    // A side branch: the callers get the engine's own promise. On a failure the controls go back to the rows on the screen.
    reply = answer.then(() => { if (asked === mine) asked = null; }, (error) => {
      if (asked !== mine) return;
      asked = null;
      if (disposed || error?.kind === 'replaced') return; // A new range turned it away and asks its own.
      draw(answered);
    });
    return answer;
  }

  function draw(next: LogFilter) {
    // The end of a range applies the filter that is set once more: the note of Failed commands stays with it.
    if (JSON.stringify(next) !== JSON.stringify(filter)) actionNote = '';
    filter = next;
    checkScope();
    listRevision++;
    sync();
  }

  function checkScope() {
    const { run, step } = logRoute.params;
    if (scopeLoaded && run && (filter.run !== run || step && filter.step !== step)) leaveScope();
  }

  // SQL and Ask count when they ask: a Failed commands that still waits is older.
  const panels: LogsPageHooks = Object.create(page, { setFilter: { value: (next: LogFilter) => { filterRequest++; return ask(next); } } });

  async function applyFilter(next: LogFilter, keepSelected = false) {
    const origin = logRoute;
    if (!isActive(origin)) return;
    filter = next; filterRequest++;
    if (!keepSelected) selected = null;
    actionNote = '';
    try { await ask(filter); if (!isActive(origin)) return; resolve('filter:logs'); }
    catch { if (isActive(origin)) notify({ tone: 'error', text: 'The log filter could not be applied. Try again or check the Activity page.', key: 'filter:logs' }); }
  }

  function narrow(next: LogFilter) {
    void applyFilter(next, Boolean(next.from || next.to) && !compact);
  }

  async function stepMetadata(row: LogRow) {
    if (!row.run || !row.step) return null;
    const run = String(row.run).replaceAll("'", "''");
    const step = String(row.step).replaceAll("'", "''");
    const answer = await db.query(`select started, finished, session from steps where run = '${run}' and step = '${step}'`, { owner: 'page', limit: 1 }).catch(() => null);
    return answer?.rows[0] || null;
  }

  async function readSourceIDs() {
    try { sourceIDs = (await getSources(fetcher)).items.map((item) => item.id); }
    catch { sourceIDs = null; } // The row then keeps its link; Settings says what is wrong with the sources.
  }

  async function selectRow(row: LogRow, hidden = false) {
    rawError = '';
    askOpen = false;
    selected = row;
    hiddenSelected = hidden;
    selectedStepStart = 0;
    selectedStepEnd = null;
    selectedStepKey = '';
    selectedStepSession = '';
    if (row.source) void readSourceIDs();
    if (!row.run || !row.step) return;
    const metadata = await stepMetadata(row);
    if (selected?.id === row.id) {
      selectedStepStart = Number(metadata?.[0]) || 0;
      selectedStepEnd = Number(metadata?.[1]) || null;
      selectedStepKey = `${row.run}/${row.step}`;
      selectedStepSession = String(metadata?.[2] || '');
    }
  }

  function loadWholeStep(row: LogRow) {
    if (!row.run || !row.step || !selectedStepStart) return;
    const run = String(row.run);
    const step = String(row.step);
    changeRange({ ...range, from: selectedStepStart - 60_000, to: selectedStepEnd === null ? null : selectedStepEnd + 60_000, app: true, allSteps: false, steps: [`${run}/${step}`], preset: 'custom' }, { run, step });
  }

  function clearHidden() {
    hiddenSelected = false;
    void applyFilter({}, true);
  }

  function closeDetails() {
    const id = selected?.id;
    selected = null;
    if (id !== undefined) void tick().then(() => frame.querySelector<HTMLElement>(`[data-area=list] [role=row][data-id="${id}"]`)?.focus());
  }

  function emptyAct() {
    if (dbState.rows || !Number.isFinite(newest)) { void applyFilter({}); return; }
    // An hour after a record of ten minutes ago is in the future, and the address of such a range is refused on a reload.
    // The range then has no end, so it holds the record even when that is ahead of this browser's clock, and Follow works.
    const now = Date.now();
    const open = newest + 3_600_000 > now;
    changeRange({ ...range, from: Math.min(newest, now) - 3_600_000, to: open ? null : newest + 3_600_000, preset: 'custom' });
  }

  // This page still stands while the next one is fetched: the address is the next page's by then.
  function replaceLogsAddress(hash: string, keepActive = false) {
    if (window.location.hash === hash || !parseHash(window.location.hash).id.startsWith('logs')) return;
    window.history.replaceState(window.history.state, '', hash);
    const next = parseHash(hash);
    if (keepActive) Object.assign(logRoute, next);
    else logRoute = next;
  }

  function leaveScope(next = range) {
    if (!logRoute.params.run && logRoute.id === 'logs') {
      replaceLogsAddress(logsHash(next));
      return;
    }
    replaceLogsAddress(logsHash(next));
    scopeLoaded = false;
    loadedTargets.delete(engine);
  }

  function changeRange(next: LogRange, nextFilter: LogFilter = {}) {
    if (following && !canFollow(next)) {
      following = false;
      if (followTimer !== undefined) window.clearTimeout(followTimer);
      followTimer = undefined;
    }
    leaveScope(next);
    const requested = requestedRange = next;
    void load(requested, nextFilter).finally(() => { if (requestedRange === requested) requestedRange = null; });
  }

  function focusShorterRange() {
    (frame.querySelector<HTMLElement>('[data-log=from]') || frame.querySelector<HTMLElement>('[data-log=preset]'))?.focus();
  }

  async function continueRange(kind: 'continue' | 'from') {
    const origin = logRoute;
    loading = true;
    note = '';
    try {
      const result = await page.more(kind);
      if (!isActive(origin)) return;
      sync();
      // Loading from a moment empties the database and turns a waiting filter away: it is asked again.
      if (kind === 'from' && result.reason !== 'replaced' && !asked && JSON.stringify(filter) !== JSON.stringify(answered)) {
        await applyFilter(filter, true);
        if (!isActive(origin)) return;
      }
      if (result.reason) {
        const until = result.moreFrom || db.state.moreFrom;
        note = result.reason === 'stopped'
          ? `Stopped.${until ? ` Loaded up to ${shortTime(until, zone)}.` : ''}`
          : until ? `Loaded up to ${shortTime(until, zone)}.` : result.message || `The range stopped: ${result.reason}.`;
      }
      await refreshCounts(origin);
      resolve('continue:logs');
    } catch { if (isActive(origin)) notify({ tone: 'error', text: 'More log rows could not be loaded. Try again or choose a shorter range.', key: 'continue:logs' }); }
    finally { if (isActive(origin)) { loading = false; sync(); } }
  }

  function showSQL(wanted: LogFilter) {
    view = 'sql';
    page.openSql(db.sqlOf(wanted));
  }

  function showList() {
    view = 'list';
    askOpen = false;
    selected = null;
  }

  function tabKey(event: KeyboardEvent, current: 'list' | 'sql') {
    if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) return;
    event.preventDefault();
    view = event.key === 'Home' || event.key === 'ArrowLeft' && current === 'sql' ? 'list' : 'sql';
    frame.querySelector<HTMLButtonElement>(`[data-log-tab="${view}"]`)?.focus();
  }

  function scheduleFollow() {
    if (disposed || !following || followReading || followTimer !== undefined) return;
    followTimer = window.setTimeout(() => {
      followTimer = undefined;
      void tickFollow();
    }, 2_000);
  }

  async function tickFollow() {
    const origin = logRoute;
    if (disposed || !following || followReading) return;
    if (document.hidden) { scheduleFollow(); return; }
    followReading = true;
    try {
      const result = await page.more('follow');
      if (isActive(origin)) {
        sync();
        if (result.reason === 'limit') {
          following = false;
          const until = result.moreFrom || db.state.moreFrom;
          note = `Loaded ${shortTime(range.from, zone)} to ${shortTime(until, zone)}. The rest of the range is not loaded.`;
        }
        await refreshCounts(origin);
      }
    } catch (caught) { if (isActive(origin)) note = caught instanceof Error ? caught.message : String(caught); }
    finally {
      followReading = false;
      scheduleFollow();
    }
  }

  function canFollow({ preset, to }: LogRange) {
    if (preset === 'run') return to === null;
    return preset === 'quarter' || preset === 'hour' || preset === 'six-hours' || preset === 'day' || preset === 'week'
      || to === null || to === undefined || to === '' || Math.abs(Date.now() - Number(to)) <= 60_000;
  }

  function follow() {
    if (!canFollow(range)) return;
    following = !following;
    if (followTimer !== undefined) window.clearTimeout(followTimer);
    followTimer = undefined;
    if (following && !followReading) void tickFollow();
  }

  async function saveRows(kind: 'csv' | 'jsonl') {
    downloadOpen = false;
    try {
      const file = await db.export(db.sqlOf(filter), kind);
      const href = URL.createObjectURL(file.blob);
      const stamp = new Date().toISOString().slice(0, 16).replace(/[-:T]/g, (mark) => mark === 'T' ? '-' : '');
      const link = document.createElement('a');
      link.href = href; link.download = `nightagent-rows-${stamp}.${kind === 'csv' ? 'csv' : 'jsonl'}`; link.click();
      URL.revokeObjectURL(href);
      note = `${file.rows.toLocaleString('en-US')} ${file.rows === 1 ? 'row' : 'rows'} saved.`;
      resolve('download:logs');
    } catch { notify({ tone: 'error', text: 'The log rows could not be downloaded. Try again or check the Activity page.', key: 'download:logs' }); }
  }

  async function failedCommands(row: LogRow) {
    const origin = logRoute;
    const request = ++filterRequest; // A filter or a range chosen meanwhile is newer: this then changes nothing.
    const current = () => isActive(origin) && request === filterRequest;
    actionNote = '';
    let partialSession = '';
    const run = String(row.run || '');
    const step = String(row.step || '');
    if (!run || !step) return;
    const metadata = await stepMetadata(row);
    if (!current()) return;
    const outputKey = `${run}/${step}`;
    const output = outputStatus(row, stepOutputs, outputKey, String(metadata?.[2] || ''), zone);
    selected = null;
    if (output.state === 'removed' || output.state === 'none') { note = output.message; return; }
    if (output.state === 'cut') partialSession = stepOutputs[outputKey] ? output.message : 'it reached its limit.';
    const hasSession = await db.query(`select count(*) from logs where run = '${run.replaceAll("'", "''")}' and step = '${step.replaceAll("'", "''")}' and ref like 's:%'`, { owner: 'page', limit: 1 })
      .then((answer) => Number(answer.rows[0]?.[0]) > 0, () => false);
    if (!current()) return;
    if (!hasSession || db.state.partial.includes(`${run}/${step}`)) {
      try {
        const added = await page.addStep(run, step);
        if (!current()) return;
        if (added.reason && !added.added) {
          if (hasSession && db.state.partial.includes(`${run}/${step}`)) partialSession = added.message || added.reason;
          else {
            actionNote = `The session of ${step.replace(/\.md$/, '')} could not be added: ${String(added.message || added.reason).replace(/\.*$/, '')}.`;
            return;
          }
        }
        if (added.reason && added.added) partialSession = added.message || added.reason;
        if (added.session === 'cut' && !partialSession) partialSession = 'it reached its limit.';
      } catch (caught) {
        if (!current()) return;
        actionNote = `The session of ${step.replace(/\.md$/, '')} could not be added: ${caught instanceof Error ? caught.message : String(caught)}`;
        return;
      }
    }
    let answer = await ask({ run, step, events: ['session.tool_failed'] });
    if (!current()) return;
    filter = { run, step, events: ['session.tool_failed'] };
    if (!answer.count) {
      filter = { run, step, sql: `select id from logs where run = '${run.replaceAll("'", "''")}' and step = '${step.replaceAll("'", "''")}' and area = 'session' order by ts desc, id desc limit 20` };
      answer = await ask(filter);
      if (!current()) return;
      actionNote = partialSession
        ? `No command failed in the part of this session that could be loaded. Its last 20 rows are shown instead. Only part of the session could be added: ${partialSession}`
        : 'No command failed in this session. Its last 20 rows are shown instead.';
    } else {
      actionNote = `${answer.count === 1 ? 'The command' : `The ${answer.count} commands`} that failed in the session of ${step.replace(/\.md$/, '')}.`;
      if (partialSession) actionNote += ` The session of this step was cut: ${partialSession}`;
    }
    if (!await refreshCounts(origin)) return;
    await tick();
    if (!current()) return;
    frame.querySelector<HTMLElement>('[data-area=list] [role=row][data-id]')?.focus();
  }

  async function raw(row: LogRow, kind: 'text' | 'line') {
    try {
      rawError = '';
      const result = await db.raw({ ref: row.ref, view: kind, offset: 0, length: 262_144 });
      if (selected !== row) return;
      rawTitle = kind === 'text' ? 'Full text' : 'Raw line';
      rawText = result.text;
      rawRow = row;
      rawView = kind;
      rawNext = result.next;
    } catch (caught) { if (selected === row) rawError = caught instanceof Error ? caught.message : String(caught); }
  }

  function outputStatus(row: LogRow | null, outputs: Record<string, OutputState>, fallbackKey: string, fallbackState: string, displayZone: string): { state: string; message: string } {
    const key = row?.run && row.step ? `${row.run}/${row.step}` : '';
    const output = key ? outputs[key] : undefined;
    const state = output?.state || (key && key === fallbackKey ? fallbackState : '');
    if (state === 'cut') {
      if (!output) return { state, message: 'Only part of this step\'s session was stored.' };
      const when = isTime(output.at) ? `, cut on ${shortTime(output.at, displayZone)}` : '';
      return { state, message: `Stored up to ${output.limit_mb ?? 0} MB of an attempt${when}.` };
    }
    if (state === 'removed') {
      if (!output) return { state, message: 'The session of this step is gone: Removed.' };
      const retention = output.keep_days ? ` after ${plural(output.keep_days, 'day')}` : '';
      return { state, message: `The session of this step is gone: Removed${retention} (${shortTime(output.at, displayZone)}).` };
    }
    if (state === 'none') return { state, message: 'This step has no saved session output.' };
    return { state, message: '' };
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

  function downloadKey(event: KeyboardEvent) {
    const menu = frame.querySelector<HTMLElement>('details[open] [aria-label="Download"]');
    if (!menu) return;
    const items = [...menu.querySelectorAll<HTMLElement>('[role=menuitem]')];
    const current = items.indexOf(document.activeElement as HTMLElement);
    const target = ({ ArrowDown: current < 0 ? Math.min(1, items.length - 1) : (current + 1) % items.length, ArrowUp: (current - 1 + items.length) % items.length, Home: 0, End: items.length - 1 } as Record<string, number>)[event.key];
    if (target !== undefined) { event.preventDefault(); items[target]?.focus(); return; }
    if (event.key === ' ' && document.activeElement?.tagName === 'A') { event.preventDefault(); (document.activeElement as HTMLElement).click(); return; }
    if (event.key !== 'Escape' && event.key !== 'Tab') return;
    if (event.key === 'Escape') event.preventDefault();
    const disclosure = menu.closest('details');
    if (disclosure) disclosure.open = false;
    downloadOpen = false;
    if (event.key === 'Escape') frame.querySelector<HTMLElement>('[data-log=download]')?.focus();
  }

  function downloadToggled(event: Event & { currentTarget: HTMLDetailsElement }) {
    const disclosure = event.currentTarget;
    const menu = disclosure.querySelector<HTMLElement>('[role=menu]');
    if (disclosure.open && !menu?.contains(document.activeElement)) {
      menu?.querySelector<HTMLElement>('[role=menuitem]')?.focus();
    }
  }

  onMount(() => {
    const off = [
      page.on('load', () => {
        replacingRows = true;
        loading = true;
        const { sql, from, to, ...persistent } = filter;
        const { sql: _sql, from: _from, to: _to, ...kept } = answered;
        filter = persistent;
        answered = kept;
        sync();
      }),
      page.on('progress', () => sync()), page.on('reading', () => { sync(); loading = db.state.loading; }),
      page.on('rows', () => {
        loading = false;
        sync();
        if (!replacingRows && scopeLoaded && logRoute.id === 'logs' && db.state.range) replaceLogsAddress(logsHash(db.state.range), true);
        replacingRows = false;
        void refreshCounts();
      }),
      page.on('filter', (event) => {
        const next = (event as { filter: LogFilter }).filter;
        const older = asked && askedIn !== ranges;
        if (!older) answered = next;
        if (asked && next !== asked) return;
        asked = null;
        if (older) return;
        draw(next);
      })
    ];
    page.register('list', { show(input) { const id = Number((input as { id?: number })?.id); if (Number.isFinite(id)) void Promise.all([db.row(id), db.place(id)]).then(([row, place]) => { if (row) void selectRow(row, place < 0); }); } });
    page.mount('sql', sqlSlot, frame);
    page.mount('ask', askSlot, frame);
    page.enter();
    const mountedRoute = logRoute;
    void readInfo().then(() => { if (!disposed && mountedRoute === logRoute) void initial(); });
    document.addEventListener('visibilitychange', tabShown);
    return () => {
      document.removeEventListener('visibilitychange', tabShown);
      if (!leftAt.has(engine)) leftAt.set(engine, Date.now());
      off.forEach((stop) => stop());
      page.leave();
      if (followTimer !== undefined) window.clearTimeout(followTimer);
      if (infoTimer) window.clearTimeout(infoTimer);
      infoRequest++;
      disposed = true;
      following = false;
    };
  });
</script>

<svelte:window on:hashchange={hashChanged} on:keydown={downloadKey} on:resize={() => compact = window.innerWidth < 620} />
<section bind:this={frame} data-route={route} data-log-page data-scope-loaded={scopeLoaded} aria-label={title} aria-busy={loading || waitingForFirstRange} class={`min-w-0 desk:flex desk:min-h-[calc(100dvh-100px-var(--banner,0px))] desk:flex-col ${askOpen ? 'tab:max-desk:flex tab:max-desk:flex-col desk:pr-[456px]' : ''}`}>
  <!-- On a wide screen Ask is docked at the right and the page leaves it its width; between a phone and that it stands between the bar and the list. It covers no row. -->
  <!-- On a wide screen the page fills the window below the top bar (52px) and inside the padding of main (48px); list and details take what the bars leave. -->
  <div class="min-w-0 tab:max-desk:-order-2">
  <h1 class="sr-only">{title}</h1>
  <div class="mb-3 flex flex-wrap items-center gap-2">
    <div class="seg relative border-line-strong tab:z-[60]" role="tablist" aria-label="Views of Activity"><button type="button" role="tab" id="logs-tab-list" data-log-tab="list" class="seg-item max-tab:h-9 tab:h-7" aria-selected={view === 'list'} tabindex={view === 'list' ? 0 : -1} on:click={showList} on:keydown={(event) => tabKey(event, 'list')}><Icon name="list" />List</button><button type="button" role="tab" id="logs-tab-sql" data-log-tab="sql" class="seg-item max-tab:h-9 tab:h-7" aria-selected={view === 'sql'} tabindex={view === 'sql' ? 0 : -1} on:click={() => view = 'sql'} on:keydown={(event) => tabKey(event, 'sql')}><Icon name="sql" />SQL</button></div>
    <div class="ml-auto flex items-center gap-1 desk:order-last desk:shrink-0"><button type="button" data-log="more" class="btn-quiet max-tab:h-11" aria-expanded={filtersOpen} aria-controls="logs-more-zone logs-more-sources logs-more-filters logs-more-download" on:click={() => filtersOpen = !filtersOpen}>Filters <span data-count class="w-[1ch] font-mono text-xs text-accent">{tucked || ''}</span></button><button type="button" data-log="open-ask" class="btn-quiet max-tab:size-11 max-tab:justify-center max-tab:px-0" aria-label="Ask about these rows" aria-expanded={askOpen} on:click={() => { askOpen = !askOpen; if (askOpen) { selected = null; page.ask(''); } }}><Icon name="ask" /><span class="sr-only tab:not-sr-only">Ask</span></button><button type="button" data-log="follow" class="btn-quiet max-tab:size-11 max-tab:justify-center max-tab:px-0" aria-pressed={following} disabled={!canFollow(controlRange)} on:click={follow}><Icon name="follow" /><span class="sr-only tab:not-sr-only">Follow</span></button><details id="logs-more-download" hidden={!filtersOpen} class="relative" bind:open={downloadOpen} on:toggle={downloadToggled}><summary data-log="download" class="btn-icon max-tab:size-11 cursor-pointer list-none [&::-webkit-details-marker]:hidden" aria-label="Download this range"><Icon name="download" /></summary><div class="float absolute right-0 z-30 mt-1 w-64 p-1.5" role="menu" aria-label="Download" tabindex="-1" on:keydown={(event) => { event.stopPropagation(); downloadKey(event); }}><button type="button" role="menuitem" class="btn-quiet w-full" on:click={() => saveRows('csv')}>These rows as CSV</button><button type="button" role="menuitem" class="btn-quiet w-full" on:click={() => saveRows('jsonl')}>These rows as JSON lines</button><a role="menuitem" class="btn-quiet w-full" download href={apiURL(`logs/download?format=jsonl&${rangeQuery(range)}`)} on:click={() => downloadOpen = false}>The whole range as JSON lines</a><a role="menuitem" class="btn-quiet w-full" download href={apiURL(`logs/download?format=text&${rangeQuery(range)}`)} on:click={() => downloadOpen = false}>The whole range as plain text</a>{#each Object.keys(counts.runs) as run}<a role="menuitem" class="btn-quiet w-full" download href={apiURL(`logs/download?run=${encodeURIComponent(run)}`)} on:click={() => downloadOpen = false}>Run {run} as ZIP</a>{/each}</div></details></div>
    <TimeBar more={filtersOpen} value={displayedRange} {lastRun} onchange={changeRange} />
  </div>

  {#if info && !db.supported}<section class="panel mb-3 p-5"><h2 class="heading">This browser cannot show Activity</h2><p class="mt-1 text-muted">It has no WebAssembly or no web workers. NightAgent can still make files for you.</p><div class="mt-3 flex flex-wrap gap-2" data-log-downloads><a class="btn" download href={apiURL(`logs/download?format=jsonl&from=${encodeURIComponent(new Date(Date.now() - DAY).toISOString())}&app=1&ui=1`)}>The last 24 hours as JSON lines</a><a class="btn" download href={apiURL(`logs/download?format=text&from=${encodeURIComponent(new Date(Date.now() - DAY).toISOString())}&app=1&ui=1`)}>The last 24 hours as plain text</a>{#if lastRunID}<a class="btn" download href={apiURL(`logs/download?run=${encodeURIComponent(lastRunID)}`)}>Run {lastRunID} as ZIP</a>{/if}</div></section>{/if}
  <div data-area="banner" class="mb-3 space-y-2 [overflow-wrap:anywhere]" aria-live="polite">
    {#if infoError}<Notice action="Try again" onclick={readInfo}><span>{infoError}</span></Notice>{/if}
    {#if error}<Notice action="Try again" onclick={() => initial(false)}><span>{error}</span></Notice>{/if}{#if note}<div class="flex flex-wrap items-center gap-2 rounded-ctl border border-warn/30 bg-warn/10 px-3 py-2 text-warn" role="status"><span>{note}</span>{#if pending}<button type="button" class="btn ml-auto" on:click={() => load(pending!.range, pending!.filter, true)}>Load</button>{:else if dbState.reason === 'stopped' || dbState.reason === 'cut'}<button type="button" class="btn ml-auto" on:click={() => continueRange('continue')}>Continue</button>{:else if dbState.reason === 'limit' && dbState.moreFrom}<button type="button" class="btn ml-auto" on:click={() => continueRange('from')}>Load from {shortTime(dbState.moreFrom, zone)}</button><button type="button" class="btn-quiet" on:click={focusShorterRange}>Choose a shorter range</button>{/if}</div>{/if}</div>
  </div>
  <div data-area="list" role="tabpanel" aria-labelledby="logs-tab-list" hidden={Boolean(info && !db.supported) || view !== 'list'} class="min-w-0 space-y-3 desk:flex desk:flex-1 desk:flex-col">
    {#if actionNote}<p data-log="said" class="text-xs text-muted" role="status" aria-live="polite">{actionNote}</p>{/if}
    <Filters more={filtersOpen} bind:levelOpen {counts} counted={counts !== EMPTY_COUNTS} value={shownFilter} {zone} onchange={applyFilter} onshowSql={showSQL} />
    <div class={`desk:grid desk:min-h-[440px] desk:grow desk:basis-0 desk:grid-rows-[minmax(0,1fr)] desk:gap-4 ${selected ? 'desk:grid-cols-[minmax(0,1fr)_408px]' : 'desk:grid-cols-1'}`}>
      <LogList {db} {zone} showSource={Object.keys(counts.sources).length > 0} showStep={counts.filled?.step ?? true} showSession={counts.filled?.session ?? true} count={dbState.shown} total={dbState.rows} rangeLoaded={dbState.range ? dbState.complete : null} revision={listRevision} {loading} awaitingFirst={waitingForFirstRange} onstop={() => db.stopLoad()} error="" {selected} {emptyTitle} {emptyDescription} {emptyAction} onemptyaction={emptyAct} onselect={(row) => void selectRow(row)} />
      <Details {zone} {rawError} row={selected} {info} filter={shownFilter} outputNote={selectedOutputNote} stepStart={selectedStepStart} rangeFrom={Number(range.from)} hidden={hiddenSelected} open={Boolean(selected)} sourceGone={!!selected?.source && sourceIDs !== null && !sourceIDs.includes(String(selected.source))} onclose={closeDetails} onnarrow={narrow} onask={(text) => { selected = null; askOpen = true; page.ask(text); }} onfailed={failedCommands} onraw={raw} onloadstep={loadWholeStep} onclear={clearHidden} />
    </div>
  </div>

  <div bind:this={sqlSlot} data-testid="logs-sql-slot" data-slot="sql">
    <SqlTab {db} page={panels} {compact} loadedRows={dbState.rows} persist={sharesEngine} active={view === 'sql'} {loadMonaco} onactivate={() => view = 'sql'} onshowlist={() => view = 'list'} onopenrow={() => view = 'list'} />
  </div>
  <div bind:this={askSlot} data-testid="logs-ask-slot" data-slot="ask" data-area="ask" class="tab:max-desk:-order-1">
    <AskPanel {db} page={panels} {chat} open={askOpen} onclose={closeAsk} onopenrow={() => view = 'list'} onshowlist={() => view = 'list'} onopensql={() => view = 'sql'} />
  </div>
  {#if rawTitle}<Dialog role="dialog" class="logs-raw" title={rawTitle} closeLabel="Close raw text" width="max-w-4xl" onclose={() => rawTitle = ''}><pre class="mt-3 max-h-[70dvh] min-h-0 overflow-auto whitespace-pre-wrap rounded-ctl border border-line bg-ink-950 p-3 font-mono text-xs text-muted">{rawText}</pre>{#if rawNext}<p class="mt-3"><button type="button" class="btn" on:click={moreRaw}>More</button></p>{/if}</Dialog>{/if}
  <p class="sr-only" id="logs-summary">{summary}</p>
</section>
