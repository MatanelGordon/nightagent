export type TimeValue = string | number | Date | null | undefined;

export type LogSources = {
  app?: boolean;
  ui?: boolean;
  steps?: string[];
  allSteps?: boolean;
};

export type LogRange = LogSources & {
  from: TimeValue;
  to?: TimeValue;
  zone?: string;
  preset?: string;
};

export type LogFilter = {
  levels?: string[];
  events?: string[];
  run?: string;
  step?: string;
  session?: string;
  schedule?: string;
  source?: string;
  from?: TimeValue;
  to?: TimeValue;
  text?: string;
  sql?: string;
};

export type LogsState = {
  load: number;
  range: LogRange | null;
  rows: number;
  bytes: number;
  sources: string[];
  partial: string[];
  complete: boolean;
  moreFrom: string | null;
  reason: string | null;
  message: string;
  damaged: number;
  note: string;
  shown: number;
  loading: boolean;
};

export type LoadProgress = { rows: number; bytes: number; started?: boolean };
export type LoadResult = {
  rows: number;
  damaged: number;
  complete?: boolean;
  moreFrom?: string | null;
  note?: string;
  reason: string | null;
  message?: string;
  events?: Record<string, number>;
  ended?: boolean;
  added?: boolean;
  session?: string | null;
};

export type LogRow = Record<string, unknown> & {
  id: number;
  ts: number;
  time: string;
  level: string;
  event: string;
  message: string;
  ref: string;
  data: unknown;
  origin?: string | null;
  session?: string | null;
  source?: string | null;
};

export type QueryResult = { columns: string[]; rows: unknown[][]; more: boolean; ms: number };
export type CountsResult = {
  levels: Record<string, number>;
  events: Record<string, number>;
  runs: Record<string, number>;
  steps: Record<string, number>;
  sources: Record<string, number>;
  // Whether any counted row names a step or schedule, and a session: a column without one is left out.
  filled?: { step: boolean; session: boolean };
  total: number;
};
export type ExportResult = { blob: Blob; rows: number; complete: boolean };
export type RawResult = { text: string; next: number; total: number };
export type QueryOptions = { limit?: number; timeout?: number; owner?: string };

export interface LogsDB {
  readonly supported: boolean;
  readonly state: LogsState;
  load(range: LogRange, onProgress?: (progress: LoadProgress) => void): Promise<LoadResult>;
  loadFrom(onProgress?: (progress: LoadProgress) => void): Promise<LoadResult>;
  add(sources: LogSources & { to?: TimeValue }, onProgress?: (progress: LoadProgress) => void): Promise<LoadResult>;
  stopLoad(): Promise<void>;
  query(sql: string, options?: QueryOptions): Promise<QueryResult>;
  check(sql: string): Promise<{ message: string } | null>;
  stopQuery(owner: string): Promise<void>;
  view(filter?: LogFilter): Promise<{ count: number }>;
  page(from: number, count: number): Promise<LogRow[]>;
  place(id: number): Promise<number>;
  row(id: number): Promise<LogRow | null>;
  counts(filter?: LogFilter): Promise<CountsResult>;
  sqlOf(filter?: LogFilter): string;
  raw(input: { ref: string; view: string; offset: number; length: number }, signal?: AbortSignal): Promise<RawResult>;
  export(sql: string, kind: 'csv' | 'jsonl' | string): Promise<ExportResult>;
  memory(): Promise<number>;
}

export type WorkerAction = 'open' | 'insert' | 'index' | 'query' | 'check' | 'view' | 'page' | 'place' | 'row' | 'counts' | 'export' | 'memory';
export type WorkerInput = Record<string, unknown>;
export type WorkerRequest = { call: number; action: WorkerAction; input: WorkerInput };
export type WorkerResponse = { call: number; value?: unknown; error?: string; kind?: string };

export interface WorkerLike {
  onmessage: ((event: MessageEvent<WorkerResponse>) => void) | null;
  onerror: ((event: ErrorEvent) => void) | null;
  postMessage(message: WorkerRequest): void;
  terminate(): void;
}

export type Fetcher = (input: RequestInfo | URL, init?: RequestInit) => Promise<Response>;

export type LogsPart = {
  open?(element?: HTMLElement, frame?: HTMLElement): void;
  leave?(): void;
  show?(input: unknown): void;
  stop?(): void | Promise<void>;
};

export type LogsInfo = {
  timezone?: string;
  events?: LogEventInfo[];
  chat?: Partial<ChatLimits>;
  [key: string]: unknown;
};

export type LogEventInfo = {
  name: string;
  level: string;
  area: string;
  meaning: string;
  hint?: string;
  hints?: Record<string, string>;
  fields?: Array<{ name: string; meaning: string }>;
};

export type PageEvent = 'load' | 'progress' | 'reading' | 'rows' | 'filter' | 'info';
export interface LogsPageHooks {
  register(name: string, part: LogsPart): void;
  mount(name: string, element?: HTMLElement, frame?: HTMLElement): void;
  load(range: LogRange): Promise<LoadResult>;
  more(kind: 'continue' | 'from' | 'follow'): Promise<LoadResult>;
  addStep(run: string, step: string): Promise<LoadResult>;
  setFilter(filter: LogFilter): Promise<{ count: number }>;
  on(name: PageEvent, listener: (value: unknown) => void): () => void;
  showRow(id: number): void;
  openSql(sql: string, options?: { run?: boolean }): void;
  ask(text: string): void;
  part(name: string): LogsPart | null;
  setInfo(value: LogsInfo | null): void;
  readonly info: LogsInfo | null;
  enter(): void;
  leave(): void;
}

export type ChatLimits = { ready: boolean; limit: number; reply: number; rounds: number; calls: number; chars_per_token: number };
export type ChatStep = { set(text: string): void; add(node: unknown): void };
export type ChatView = {
  shown: Set<number>;
  step(summary: string, sql?: string): ChatStep;
  text(part: string): void;
  streaming(on: boolean): void;
  say(text: string, options?: { settings?: boolean }): void;
};

declare global {
  interface Window {
    logsDB: LogsDB;
    logsPage: LogsPageHooks;
  }
}
