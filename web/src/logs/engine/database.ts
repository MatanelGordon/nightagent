import { requestResponse } from '../../lib/api';
import {
  chosen, coversRange, isoOf, joined, partialAfter, rangeFrom, rangeQuery, rawPart, readBlocks, sourceOf, sqlOf, timeOf, viewOf
} from './parts';
import type {
  CountsResult, ExportResult, Fetcher, LoadProgress, LoadResult, LogFilter, LogRange, LogsDB, LogsState, LogSources,
  QueryOptions, QueryResult, RawResult, TimeValue, WorkerAction, WorkerInput, WorkerLike, WorkerRequest
} from './types';

const MAX_ROWS = 200_000;
const MAX_BYTES = 100 * 1024 * 1024;
const RESULT_ROWS = 10_000;
const TIMEOUTS: Record<string, number> = { sql: 15_000, chat: 5_000, check: 2_000, export: 60_000, list: 15_000, load: 60_000 };
const STOPPED = { stopped: 'The query was stopped.', replaced: 'A new range replaced the rows.' };
const WHY: Record<string, string> = { limit: 'the page holds the most rows it can.', cut: 'the connection broke off.', stopped: 'it was stopped.', empty: 'no range is loaded.' };

type ProblemKind = 'sql' | 'time' | 'stopped' | 'refused' | 'memory' | 'replaced';
type Problem = Error & { kind: ProblemKind };
type WorkerCall = { resolve(value: unknown): void; reject(error: Problem): void };
type Job = {
  action: WorkerAction; input: WorkerInput; owner: string; timeout: number; record: boolean; timed: boolean;
  resolve(value: unknown): void; reject(error: Problem): void; abort?: ((kind: ProblemKind, message: string) => void) | null;
};
type JournalMessage = { action: WorkerAction; input: WorkerInput };
type Network = { controller: AbortController; done: Promise<void> };
type InsertAnswer = { rows: number; bytes: number; damaged: number; end: EndItem | null; last: Record<string, string>; events: Record<string, number>; latest: number | null };
type EndItem = { end: boolean; more_from?: string; note?: string; damaged?: number; last?: string[] };
type StreamResult = Required<Pick<LoadResult, 'rows' | 'damaged' | 'complete' | 'moreFrom' | 'note' | 'reason' | 'message' | 'events' | 'ended'>>;

export type LogsDatabaseOptions = {
  workerFactory?: () => WorkerLike;
  fetcher?: Fetcher;
  baseURI?: string;
  supported?: boolean;
  now?: () => number;
};

const problem = (kind: ProblemKind, message: string): Problem => Object.assign(new Error(message), { kind });
const isProblem = (error: unknown): error is Problem => error instanceof Error && 'kind' in error;

export class LogsDatabase implements LogsDB {
  readonly supported: boolean;
  readonly state: LogsState = { load: 0, range: null, rows: 0, bytes: 0, sources: [], partial: [], complete: true, moreFrom: null,
    reason: null, message: '', damaged: 0, note: '', shown: 0, loading: false };

  private readonly workerFactory: () => WorkerLike;
  private readonly fetcher: Fetcher;
  private readonly baseURI?: string;
  private readonly now: () => number;
  private registry: unknown[] | null = null;
  private journal: JournalMessage[] = [];
  private indexed = false;
  private filter: LogFilter = {};
  private last: Record<string, string> = {};
  private worker: WorkerLike | null = null;
  private calls = new Map<number, WorkerCall>();
  private nextCall = 1;
  private broken = true;
  private queue: Job[] = [];
  private current: Job | null = null;
  private pumping = false;
  private network: Network | null = null;
  private opening: Promise<unknown> | null = null;
  private newest: number | null = null;

  constructor(options: LogsDatabaseOptions = {}) {
    this.fetcher = options.fetcher || fetch;
    this.baseURI = options.baseURI;
    this.now = options.now || (() => performance.now());
    this.supported = options.supported ?? (typeof WebAssembly === 'object' && typeof Worker === 'function' && typeof ReadableStream === 'function');
    this.workerFactory = options.workerFactory || (() => new Worker(new URL('../workers/logs-worker.ts', import.meta.url), { type: 'module' }) as unknown as WorkerLike);
  }

  private startWorker(): void {
    this.worker?.terminate();
    for (const call of this.calls.values()) call.reject(problem('replaced', STOPPED.replaced));
    this.calls = new Map();
    const worker = this.workerFactory();
    this.worker = worker;
    worker.onmessage = ({ data }) => {
      const call = this.calls.get(data.call);
      if (!call) return;
      this.calls.delete(data.call);
      if (data.error === undefined) call.resolve(data.value);
      else call.reject(problem(/readonly/i.test(data.error) ? 'refused' : (data.kind || 'sql') as ProblemKind, data.error));
    };
    worker.onerror = event => {
      event.preventDefault?.();
      for (const call of this.calls.values()) call.reject(problem('sql', `The database of this page stopped: ${event.message || 'unknown error'}`));
      this.calls.clear();
      this.broken = true;
    };
  }

  private post<T>(action: WorkerAction, input: WorkerInput): Promise<T> {
    return new Promise((resolve, reject) => {
      const call = this.nextCall++;
      this.calls.set(call, { resolve: value => resolve(value as T), reject });
      this.worker?.postMessage({ call, action, input });
    });
  }

  private refill(job: Job): Promise<void> {
    return this.clocked(job, () => this.fill(), TIMEOUTS.load, `The database of this page could not be filled again within ${TIMEOUTS.load / 1000} seconds.`);
  }

  private async fill(): Promise<void> {
    this.startWorker();
    const mine = this.worker;
    for (const message of this.journal) await this.post(message.action, message.input);
    if (this.journal.length) this.state.shown = (await this.post<{ count: number }>('view', viewOf(this.filter))).count;
    if (this.worker === mine) this.broken = false;
  }

  private enqueue<T>(action: WorkerAction, input: WorkerInput, settings: { owner?: string; timeout?: number; record?: boolean; timed?: boolean } = {}): Promise<T> {
    const owner = settings.owner || 'list';
    return new Promise((resolve, reject) => {
      this.queue.push({ action, input, owner, timeout: settings.timeout ?? TIMEOUTS[owner] ?? TIMEOUTS.sql,
        record: Boolean(settings.record), timed: Boolean(settings.timed), resolve: value => resolve(value as T), reject });
      void this.pump();
    });
  }

  private async pump(): Promise<void> {
    if (this.pumping) return;
    this.pumping = true;
    while (this.queue.length) {
      const job = this.queue.shift() as Job;
      this.current = job;
      try {
        if (this.broken) await this.refill(job);
        const started = this.now();
        const value = await this.run(job) as Record<string, unknown>;
        if (job.record) this.journal.push({ action: job.action, input: job.input });
        job.resolve(job.timed ? { ...value, ms: Math.round(this.now() - started) } : value);
      } catch (error) {
        job.reject(isProblem(error) ? error : problem('sql', String((error as Error)?.message || error)));
      }
      this.current = null;
    }
    this.pumping = false;
  }

  private run(job: Job): Promise<unknown> {
    return this.clocked(job, () => this.post(job.action, job.input), job.timeout, `It ran longer than ${job.timeout / 1000} seconds and was stopped.`);
  }

  private async clocked<T>(job: Job, work: () => Promise<T>, ms: number, late: string): Promise<T> {
    let timer: ReturnType<typeof setTimeout>;
    const ended = new Promise<never>((_, reject) => {
      job.abort = (kind, message) => reject(problem(kind, message));
      timer = setTimeout(() => job.abort?.('time', late), ms);
    });
    try { return await Promise.race([work(), ended]); }
    catch (error) {
      if (isProblem(error) && ['time', 'stopped', 'replaced', 'memory'].includes(error.kind)) {
        this.worker?.terminate();
        this.broken = true;
      }
      throw error;
    } finally {
      clearTimeout(timer!);
      job.abort = null;
    }
  }

  private replaceAll(): void {
    for (const job of this.queue.splice(0)) job.reject(problem('replaced', STOPPED.replaced));
    this.current?.abort?.('replaced', STOPPED.replaced);
    this.journal = [];
    this.indexed = false;
    this.broken = true;
  }

  private async events(): Promise<unknown[]> {
    if (this.registry) return this.registry;
    try {
      const response = await requestResponse('logs/events', { fetcher: this.fetcher, baseURI: this.baseURI, cache: 'no-store' });
      if (response.ok) this.registry = ((await response.json()) as { events: unknown[] }).events;
    } catch { /* the events table stays empty until another load */ }
    return this.registry || [];
  }

  private noteSources(sources: Required<LogSources>): void {
    const names = new Set(this.state.sources);
    if (sources.app) names.add('app');
    if (sources.ui) names.add('ui');
    for (const step of sources.steps) names.add(step);
    for (const source of Object.keys(this.last)) {
      if (source !== 'app') names.add(source);
      else {
        if (this.state.range?.app) names.add('app');
        if (this.state.range?.ui) names.add('ui');
      }
    }
    this.state.sources = [...names];
  }

  private async stopNetwork(reason: string): Promise<void> {
    if (!this.network) return;
    this.network.controller.abort(reason);
    await this.network.done;
  }

  private async stream(query: string, load: number, onProgress?: (progress: LoadProgress) => void): Promise<StreamResult> {
    const controller = new AbortController();
    let finished!: () => void;
    this.network = { controller, done: new Promise(resolve => { finished = resolve; }) };
    this.state.loading = true;
    onProgress?.({ rows: this.state.rows, bytes: this.state.bytes, started: true });
    const result: StreamResult = { rows: 0, damaged: 0, complete: false, moreFrom: null, note: '', reason: null, message: '', events: {}, ended: false };
    const inserts: Promise<void>[] = [];
    let end: EndItem | null = null;
    let latest: number | null = null;
    const full = (error: Problem) => { if (error.kind === 'memory' && load === this.state.load) this.outOfMemory(controller); throw error; };
    const insert = (blob: Blob) => inserts.push(this.enqueue<InsertAnswer>('insert', { blob }, { timeout: TIMEOUTS.load, record: true }).catch(full).then(answer => {
      if (load !== this.state.load) return;
      result.rows += answer.rows;
      this.state.bytes += answer.bytes;
      result.damaged += answer.damaged;
      this.state.rows += answer.rows;
      this.state.damaged += answer.damaged;
      Object.assign(this.last, answer.last);
      for (const [name, count] of Object.entries(answer.events)) result.events[name] = (result.events[name] || 0) + count;
      if (answer.latest !== null) { latest = answer.latest; this.newest = Math.max(this.newest ?? answer.latest, answer.latest); }
      if (answer.end) end = answer.end;
      onProgress?.({ rows: this.state.rows, bytes: this.state.bytes });
    }));
    try {
      const response = await requestResponse(`logs/range?${query}`, {
        fetcher: this.fetcher, baseURI: this.baseURI, signal: controller.signal, cache: 'no-store'
      });
      if (!response.ok) {
        const answer = await response.json().catch(() => ({})) as { error?: string };
        throw Object.assign(new Error(answer.error || `The server answered ${response.status}.`), { status: response.status });
      }
      if (!response.body) throw new Error('The server returned no log stream.');
      await readBlocks(response.body.getReader(), insert, { going: () => load === this.state.load,
        replaced: () => problem('replaced', STOPPED.replaced), signal: controller.signal });
    } catch (error) {
      const status = Number((error as { status?: number }).status || 0);
      result.reason = controller.signal.aborted ? String(controller.signal.reason || 'stopped') : status ? 'error' : 'cut';
      result.message = status ? String((error as Error).message) : '';
    }
    const settled = await Promise.allSettled(inserts);
    const failed = settled.find(item => item.status === 'rejected') as PromiseRejectedResult | undefined;
    if (failed && load === this.state.load) {
      const reason = failed.reason as Problem;
      result.reason = ['memory', 'replaced'].includes(reason.kind) ? reason.kind : 'error';
      result.message = reason.kind === 'memory' ? 'Too many rows for this browser. Choose a shorter range.' : reason.message;
    }
    const finishedEnd = end as EndItem | null;
    if (finishedEnd && !result.reason) {
      Object.assign(result, { complete: !finishedEnd.more_from, moreFrom: finishedEnd.more_from || null, note: finishedEnd.note || '', ended: true });
      result.damaged += finishedEnd.damaged || 0;
      this.state.damaged += finishedEnd.damaged || 0;
      for (const ref of finishedEnd.last || []) this.last[sourceOf(ref)] = ref;
      if (finishedEnd.more_from) result.reason = 'limit';
    } else {
      result.reason ||= 'cut';
      result.moreFrom = latest === null ? this.state.moreFrom : new Date(latest).toISOString();
    }
    finished();
    if (this.network?.controller === controller) this.network = null;
    return result;
  }

  private outOfMemory(controller: AbortController): void {
    controller.abort('memory');
    for (const job of this.queue.filter(item => item.action === 'insert')) {
      this.queue.splice(this.queue.indexOf(job), 1);
      job.reject(problem('memory', 'Too many rows for this browser.'));
    }
    this.journal = this.journal.filter(message => message.action === 'open');
    this.indexed = false;
    this.last = {};
    this.newest = null;
    Object.assign(this.state, { rows: 0, bytes: 0, shown: 0, partial: [] });
    this.broken = true;
  }

  private async settle(result: StreamResult, load: number, mode: 'whole' | 'part' | 'none' = 'whole'): Promise<LoadResult> {
    if (load !== this.state.load) return { ...result, reason: 'replaced' };
    try {
      if (!this.indexed && this.journal.length) { await this.enqueue('index', {}, { timeout: TIMEOUTS.load, record: true }); this.indexed = true; }
      this.state.shown = (await this.enqueue<{ count: number }>('view', viewOf(this.filter))).count;
    } catch (error) {
      if (load !== this.state.load) return { ...result, reason: 'replaced' };
      const failure = error as Problem;
      result.reason ||= failure.kind === 'memory' ? 'memory' : 'error';
      result.message ||= failure.message;
    }
    this.noteSources({ app: false, ui: false, steps: [], allSteps: false });
    const loaded = mode === 'whole' ? { complete: result.complete, moreFrom: result.moreFrom, reason: result.reason, message: result.message }
      : mode === 'part' ? joined(this.state, result) : {};
    Object.assign(this.state, loaded, { note: result.note || this.state.note, loading: false });
    return { ...result, rows: this.state.rows, damaged: this.state.damaged };
  }

  private async begin(range: LogRange, sources: Required<LogSources>, keep: boolean): Promise<number> {
    const load = ++this.state.load;
    this.filter = { ...this.filter, sql: '', from: '', to: '' };
    while (this.network) await this.stopNetwork('replaced');
    if (load !== this.state.load) return load;
    this.replaceAll();
    this.last = keep ? this.last : {};
    this.newest = null;
    Object.assign(this.state, { range: { ...range, ...sources, zone: range.zone || this.state.range?.zone || Intl.DateTimeFormat().resolvedOptions().timeZone },
      rows: 0, bytes: 0, sources: keep ? this.state.sources : [], partial: [], complete: false, moreFrom: null, reason: null, message: '',
      damaged: 0, note: '', shown: 0, loading: true });
    const registry = await this.events();
    if (load === this.state.load) void this.enqueue('open', { zone: this.state.range?.zone, events: registry }, { record: true }).catch(() => undefined);
    return load;
  }

  private holding<T>(work: Promise<T>): Promise<T> {
    const done = work.catch(() => undefined).then(() => { if (this.opening === done) this.opening = null; });
    this.opening = done;
    return work;
  }

  load(range: LogRange, onProgress?: (progress: LoadProgress) => void): Promise<LoadResult> {
    return this.holding(this.loadRange(range, onProgress));
  }

  private async loadRange(range: LogRange, onProgress?: (progress: LoadProgress) => void): Promise<LoadResult> {
    if (!this.supported) return { rows: 0, damaged: 0, complete: false, moreFrom: null, note: '', reason: 'unsupported', message: 'This browser cannot show Activity.' };
    const sources = chosen(range);
    const load = await this.begin(range, sources, false);
    if (load !== this.state.load) return { rows: 0, damaged: 0, reason: 'replaced' };
    this.noteSources(sources);
    return this.settle(await this.stream(rangeQuery(this.state.range as LogRange, sources, [], null), load, onProgress), load);
  }

  loadFrom(onProgress?: (progress: LoadProgress) => void): Promise<LoadResult> {
    if (!this.state.range || !Number.isFinite(timeOf(this.state.moreFrom))) return Promise.resolve({ rows: 0, damaged: 0, reason: 'empty' });
    return this.holding(this.loadOn(onProgress));
  }

  private async loadOn(onProgress?: (progress: LoadProgress) => void): Promise<LoadResult> {
    const sources = chosen(this.state.range as LogRange);
    const after = Object.values(this.last);
    const load = await this.begin(rangeFrom(this.state.range as LogRange, this.state.moreFrom), sources, true);
    if (load !== this.state.load) return { rows: 0, damaged: 0, reason: 'replaced' };
    return this.settle(await this.stream(rangeQuery(this.state.range as LogRange, sources, after, null), load, onProgress), load);
  }

  async add(sources: LogSources & { to?: TimeValue }, onProgress?: (progress: LoadProgress) => void): Promise<LoadResult> {
    const answer = (result: Partial<LoadResult>, added: boolean): LoadResult => ({ rows: 0, damaged: 0, complete: false, moreFrom: null, note: '',
      events: {}, reason: null, ...result, added, message: result.message || WHY[result.reason || ''] || '' });
    if (!this.state.range) return answer({ reason: 'empty' }, false);
    const load = this.state.load;
    while (this.network || this.opening) {
      await (this.network ? this.network.done : this.opening);
      if (load !== this.state.load) return answer({ reason: 'replaced' }, false);
    }
    const wanted = chosen(sources);
    const whole = coversRange(wanted, this.state.range);
    if ('to' in sources) this.state.range.to = sources.to;
    const left = { rows: MAX_ROWS - this.state.rows, bytes: MAX_BYTES - this.state.bytes };
    if (left.rows <= 0 || left.bytes <= 0) {
      const full = { complete: false, moreFrom: this.state.moreFrom || (this.newest === null ? null : isoOf(this.newest)), reason: 'limit', message: '' };
      if (whole) Object.assign(this.state, full);
      return answer({ ...full, rows: 0 }, false);
    }
    const after = Object.entries(this.last).filter(([source]) => source === 'app' ? wanted.app || wanted.ui : wanted.allSteps || wanted.steps.includes(source)).map(([, ref]) => ref);
    const result = await this.stream(rangeQuery(this.state.range, wanted, after, left), load, onProgress);
    const added = load === this.state.load && (result.rows > 0 || result.ended);
    if (added) {
      this.state.range.app ||= wanted.app;
      this.state.range.ui ||= wanted.ui;
      this.state.range.allSteps ||= wanted.allSteps;
      this.state.range.steps = [...new Set([...(this.state.range.steps || []), ...wanted.steps])];
      this.noteSources(wanted);
    }
    const mode = whole || result.reason === 'memory' ? 'whole' : added ? 'part' : 'none';
    const settled = await this.settle(result, load, mode);
    if (settled.reason !== 'replaced') this.state.partial = partialAfter(this.state.partial, wanted.steps, mode, settled.reason, this.state.complete);
    return answer({ ...settled, rows: result.rows, events: result.events }, added);
  }

  private loaded(): boolean { return this.journal.length > 0 || this.queue.some(job => job.record); }

  async view(wanted: LogFilter = {}): Promise<{ count: number }> {
    if (!this.loaded()) { this.filter = { ...wanted }; return { count: 0 }; }
    this.state.shown = (await this.enqueue<{ count: number }>('view', viewOf(wanted))).count;
    this.filter = { ...wanted };
    return { count: this.state.shown };
  }

  page(from: number, count: number) { return this.loaded() ? this.enqueue<Awaited<ReturnType<LogsDB['page']>>>('page', { from, count }) : Promise.resolve([]); }
  place(id: number) { return this.loaded() ? this.enqueue<number>('place', { id }) : Promise.resolve(-1); }
  row(id: number) { return this.loaded() ? this.enqueue<Awaited<ReturnType<LogsDB['row']>>>('row', { id }) : Promise.resolve(null); }
  counts(wanted: LogFilter = {}) { return this.loaded() ? this.enqueue<CountsResult>('counts', viewOf(wanted))
    : Promise.resolve({ levels: {}, events: {}, runs: {}, steps: {}, sources: {}, total: 0 }); }

  query(sql: string, options: QueryOptions = {}): Promise<QueryResult> {
    if (!this.loaded()) return Promise.reject(problem('sql', 'No rows are loaded.'));
    const owner = options.owner || 'sql';
    return this.enqueue('query', { sql, limit: options.limit ?? RESULT_ROWS }, { owner, timeout: options.timeout ?? TIMEOUTS[owner] ?? TIMEOUTS.sql, timed: true });
  }

  async check(sql: string): Promise<{ message: string } | null> {
    if (!this.loaded()) return null;
    try { return await this.enqueue('check', { sql }, { owner: 'check' }); }
    catch (error) { return (error as Problem).kind === 'replaced' ? null : { message: (error as Error).message }; }
  }

  stopQuery(owner: string): Promise<void> {
    for (const job of this.queue.filter(item => item.owner === owner)) {
      this.queue.splice(this.queue.indexOf(job), 1);
      job.reject(problem('stopped', STOPPED.stopped));
    }
    if (this.current?.owner === owner) this.current.abort?.('stopped', STOPPED.stopped);
    return Promise.resolve();
  }

  stopLoad(): Promise<void> { return this.stopNetwork('stopped'); }
  sqlOf(filter?: LogFilter): string { return sqlOf(filter); }
  raw(input: { ref: string; view: string; offset: number; length: number }, signal?: AbortSignal): Promise<RawResult> {
    return rawPart(input, signal, { fetcher: this.fetcher, baseURI: this.baseURI });
  }
  export(sql: string, kind: string): Promise<ExportResult> {
    if (!this.loaded()) return Promise.reject(problem('sql', 'No rows are loaded.'));
    return this.enqueue('export', { sql, kind: kind === 'csv' ? 'csv' : 'jsonl' }, { owner: 'sql', timeout: TIMEOUTS.export });
  }
  memory(): Promise<number> { return this.loaded() ? this.enqueue('memory', {}) : Promise.resolve(0); }

  async openForTest(zone = 'UTC'): Promise<void> {
    this.state.range = { from: 0, to: 1, app: true, steps: [], allSteps: false, zone };
    await this.enqueue('open', { zone, events: [] }, { record: true });
  }
}

export function createLogsDatabase(options?: LogsDatabaseOptions): LogsDatabase { return new LogsDatabase(options); }

export function installLogsDB(db: LogsDB, browser: Window = window): LogsDB {
  browser.logsDB = db;
  return db;
}
