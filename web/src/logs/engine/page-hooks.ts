import type {
  LoadProgress, LoadResult, LogFilter, LogRange, LogsDB, LogsInfo, LogsPageHooks, LogsPart, PageEvent
} from './types';

type Mount = { element?: HTMLElement; frame?: HTMLElement };

export function createLogsPageHooks(db: LogsDB, options: { zone?: () => string } = {}): LogsPageHooks {
  const parts = new Map<string, LogsPart>();
  const mounts = new Map<string, Mount>();
  const listeners = new Map<PageEvent, Set<(value: unknown) => void>>();
  let info: LogsInfo | null = null;
  let shown = true;

  const zone = () => options.zone?.() || info?.timezone || Intl.DateTimeFormat().resolvedOptions().timeZone;

  function emit(name: PageEvent, value: unknown): void {
    for (const listener of [...(listeners.get(name) || [])]) {
      try { listener(value); } catch (error) { console.error(error); }
    }
  }

  function on(name: PageEvent, listener: (value: unknown) => void): () => void {
    if (!listeners.has(name)) listeners.set(name, new Set());
    listeners.get(name)?.add(listener);
    return () => { listeners.get(name)?.delete(listener); };
  }

  function open(name: string): void {
    const part = parts.get(name);
    const mount = mounts.get(name);
    if (shown && part && mount) part.open?.(mount.element, mount.frame);
  }

  function register(name: string, part: LogsPart): void {
    parts.set(name, part || {});
    open(name);
  }

  function mount(name: string, element?: HTMLElement, frame?: HTMLElement): void {
    mounts.set(name, { element, frame });
    open(name);
  }

  async function stopParts(): Promise<void> {
    await Promise.all([...parts.values()].map(part => Promise.resolve(part.stop?.()).catch(error => console.error(error))));
  }

  async function load(range: LogRange): Promise<LoadResult> {
    await stopParts();
    emit('load', range);
    const result = await db.load({ ...range, zone: range.zone || zone() }, progress => emit('progress', progress));
    if (result.reason !== 'replaced') emit('rows', result);
    return result;
  }

  const reading = (value: LoadProgress) => emit(value.started ? 'reading' : 'progress', value);

  async function more(kind: 'continue' | 'from' | 'follow'): Promise<LoadResult> {
    const range = db.state.range;
    if (!range) return { rows: 0, damaged: 0, reason: 'empty' };
    const quietProgress = (value: LoadProgress) => { if (!value.started) emit('progress', value); };
    let result: LoadResult;
    if (kind === 'from') {
      const from = Date.parse(String(db.state.moreFrom));
      if (!Number.isFinite(from)) return { rows: 0, damaged: 0, reason: 'empty' };
      await stopParts();
      emit('load', { ...range, from, preset: 'custom' });
      result = await db.loadFrom(quietProgress);
    } else {
      result = await db.add({ app: range.app, ui: range.ui, steps: range.steps, allSteps: range.allSteps, ...(kind === 'follow' ? { to: null } : {}) },
        kind === 'follow' ? quietProgress : reading);
    }
    if (result.reason !== 'replaced') emit('rows', result);
    return result;
  }

  async function addStep(run: string, step: string): Promise<LoadResult> {
    const result = await db.add({ steps: [`${run}/${step}`] }, reading);
    if (result.reason !== 'replaced') emit('rows', result);
    const literal = (text: string) => `'${text.replace(/'/g, "''")}'`;
    const session = await db.query(`select session from steps where run = ${literal(run)} and step = ${literal(step)}`, { owner: 'page', limit: 1 })
      .then(answer => answer.rows[0]?.[0] as string | null ?? null, () => null);
    return { ...result, events: result.events || {}, session };
  }

  async function setFilter(filter: LogFilter): Promise<{ count: number }> {
    const answer = await db.view(filter);
    emit('filter', { filter, count: answer.count });
    return answer;
  }

  const front = (name: string, input: unknown) => parts.get(name)?.show?.(input);

  const page: LogsPageHooks = {
    register, mount, load, more, addStep, setFilter, on,
    showRow: id => front('list', { id }),
    openSql: (sql, run = {}) => front('sql', { sql, ...run }),
    ask: text => front('ask', { text }),
    part: name => parts.get(name) || null,
    setInfo(value) { info = value; emit('info', value); },
    get info() { return info; },
    enter() {
      if (shown) return;
      shown = true;
      for (const name of mounts.keys()) open(name);
    },
    leave() {
      shown = false;
      for (const part of parts.values()) part.leave?.();
    }
  };
  return Object.freeze(page);
}

export function installLogsPage(page: LogsPageHooks, browser: Window = window): LogsPageHooks {
  browser.logsPage = page;
  return page;
}
