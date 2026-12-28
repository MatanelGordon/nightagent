import type { WorkerAction, WorkerInput } from './types';
import { CELL_CHARACTERS, EXPORT_CHARACTERS, INDEXES, REFUSED, ROW_COLUMNS, RUN_COLUMNS, SCHEMA, SOURCE_AREAS, STEP_COLUMNS } from './worker-schema';

export interface SQLStatement {
  bind(values?: unknown[]): void;
  step(): boolean;
  get(): unknown[];
  getAsObject(): Record<string, unknown>;
  getColumnNames(): string[];
  run(values?: unknown[]): void;
  free(): void;
}

interface StatementIterator {
  next(): { done: boolean };
  getRemainingSQL(): string;
  return(): void;
}

export interface SQLDatabase {
  run(sql: string, params?: unknown[]): void;
  exec(sql: string, params?: unknown[]): Array<{ columns: string[]; values: unknown[][] }>;
  prepare(sql: string): SQLStatement;
  iterateStatements(sql: string): StatementIterator;
  getRowsModified(): number;
  create_function(name: string, fn: (...values: unknown[]) => unknown): void;
  close(): void;
}

export interface SQLModule { Database: new () => SQLDatabase }

export class Refusal extends Error {}

type LogItem = Record<string, unknown> & {
  state?: { runs?: Record<string, unknown>[]; steps?: Record<string, unknown>[] };
  end?: boolean;
  ref?: string;
  ts?: number;
  event?: string;
};

type InsertAnswer = {
  rows: number; bytes: number; damaged: number; twice: number; end: LogItem | null;
  last: Record<string, string>; events: Record<string, number>; latest: number | null;
};

const shorten = (value: unknown) => typeof value === 'string' && value.length > CELL_CHARACTERS ? value.slice(0, CELL_CHARACTERS) + '…' : value;
const sourceOf = (ref: string) => ref.startsWith('a:') ? 'app' : ref.slice(2).split(':').slice(0, -2).join(':');

function sourceID(area: string, data: unknown): string | null {
  const source = SOURCE_AREAS.includes(area) && data && typeof data === 'object' ? (data as Record<string, unknown>).source : null;
  return typeof source === 'string' && source ? source : null;
}

function originOf(event: string, origin: unknown): string | null {
  if (event.startsWith('ui.')) return 'ui';
  return typeof origin === 'string' && origin ? origin : null;
}

export function createWorkerEngine(sqlite: SQLModule, options: { wasmMemory?: WebAssembly.Memory | null } = {}) {
  let db: SQLDatabase | null = null;
  let clock: Intl.DateTimeFormat | null = null;
  let second: number | null = null;
  let secondText = '';

  const database = () => {
    if (!db) throw new Error('The database is not open.');
    return db;
  };

  function writing<T>(work: () => T): T {
    const current = database();
    current.run('pragma query_only = off');
    try { return work(); } finally { current.run('pragma query_only = on'); }
  }

  function guarded(sql: unknown): SQLStatement {
    const current = database();
    let text = String(sql ?? '').trim();
    for (let cut; (cut = text.replace(/^(--[^\n]*(\n|$)|\/\*[\s\S]*?(\*\/|$))\s*/, '')) !== text;) text = cut;
    if (!/^(explain\s+(query\s+plan\s+)?)?(select|with)\b/i.test(text)) throw new Refusal(REFUSED);
    const statements = current.iterateStatements(text);
    let rest = '';
    try {
      if (statements.next().done) throw new Refusal(REFUSED);
      rest = statements.getRemainingSQL().replace(/--[^\n]*(\n|$)|\/\*[\s\S]*?(\*\/|$)/g, '').replace(/[\s;]+/g, '');
    } finally { statements.return(); }
    if (rest) throw new Refusal('Only one statement works here.');
    return current.prepare(text);
  }

  function localTime(ts: number): string {
    const value = Math.floor(ts / 1000);
    if (value !== second) {
      second = value;
      secondText = clock?.format(value * 1000).replace('T', ' ') || '';
    }
    return secondText + '.' + String(((ts % 1000) + 1000) % 1000).padStart(3, '0');
  }

  function replaceTable(name: string, columns: readonly string[], items?: Record<string, unknown>[]): void {
    const current = database();
    current.run(`delete from ${name}`);
    const insert = current.prepare(`insert or replace into ${name} (${columns.join(', ')}) values (${columns.map(() => '?').join(', ')})`);
    try {
      for (const item of items || []) insert.run(columns.map(column => typeof item[column] === 'boolean' ? Number(item[column]) : item[column] ?? null));
    } finally { insert.free(); }
  }

  function clauseOf(filter: WorkerInput): string {
    const where = String(filter.where || '1');
    if (!filter.sql) return where;
    const statement = guarded(filter.sql);
    const ids: unknown[] = [];
    try {
      const column = statement.getColumnNames().indexOf('id');
      if (column < 0) throw new Refusal('The query needs a column id to show its rows in the list.');
      while (statement.step()) ids.push(statement.get()[column]);
    } finally { statement.free(); }
    writing(() => {
      const current = database();
      current.run('drop table if exists temp.wanted; create temp table wanted (id integer primary key)');
      const insert = current.prepare('insert or ignore into temp.wanted values (?)');
      try { for (const id of ids) if (Number.isInteger(id)) insert.run([id]); } finally { insert.free(); }
    });
    return `(${where}) and id in (select id from temp.wanted)`;
  }

  function rowOf(item: Record<string, unknown> | null): Record<string, unknown> | null {
    if (item && typeof item.data === 'string') {
      try { item.data = JSON.parse(item.data); } catch { /* display malformed data as received */ }
    }
    return item;
  }

  function addLine(line: string, insert: SQLStatement, answer: InsertAnswer): void {
    let item: LogItem;
    try { item = JSON.parse(line) as LogItem; } catch { answer.damaged++; return; }
    if (item.state) {
      replaceTable('runs', RUN_COLUMNS, item.state.runs);
      replaceTable('steps', STEP_COLUMNS, item.state.steps);
      return;
    }
    if (item.end) { answer.end = item; return; }
    if (typeof item.ref !== 'string' || !Number.isFinite(item.ts) || typeof item.event !== 'string') { answer.damaged++; return; }
    const value = item as Record<string, unknown> & { ref: string; ts: number; event: string };
    const area = value.event.split('.')[0];
    insert.run([value.ts, localTime(value.ts), value.level || 'info', value.event, area, value.run ?? null,
      value.step ?? null, value.session ?? null, value.schedule ?? null, value.message ?? '', value.src ?? null, value.repeats ?? 0,
      JSON.stringify(value.data ?? {}), value.exact === false ? 0 : 1, value.bytes ?? null, value.ref, originOf(value.event, value.origin), sourceID(area, value.data)]);
    if (!database().getRowsModified()) { answer.twice++; return; }
    answer.rows++;
    answer.bytes += Number.isFinite(value.bytes) ? Number(value.bytes) : 0;
    answer.last[sourceOf(value.ref)] = value.ref;
    answer.events[value.event] = (answer.events[value.event] || 0) + 1;
    answer.latest = value.ts;
  }

  function csvCell(value: unknown): string {
    if (value === null || value === undefined) return '';
    let text = String(value);
    if (/^[=+\-@\t\r]/.test(text)) text = "'" + text;
    return /[",\r\n]/.test(text) ? `"${text.replace(/"/g, '""')}"` : text;
  }

  const actions: Record<WorkerAction, (input: WorkerInput) => unknown | Promise<unknown>> = {
    open(input) {
      db?.close();
      db = new sqlite.Database();
      second = null;
      clock = new Intl.DateTimeFormat('sv-SE', { timeZone: String(input.zone || '') || undefined, year: 'numeric', month: '2-digit', day: '2-digit',
        hour: '2-digit', minute: '2-digit', second: '2-digit', hourCycle: 'h23' });
      db.create_function('regexp', (pattern, value) => value !== null && new RegExp(String(pattern), 'i').test(String(value)) ? 1 : 0);
      db.run(SCHEMA);
      const insert = db.prepare('insert or replace into events values (?, ?, ?, ?, ?, ?)');
      try {
        for (const event of (input.events as Record<string, unknown>[] | undefined) || []) {
          const hints = event.hints as Record<string, string> | undefined;
          const hint = event.hint || Object.entries(hints || {}).map(([when, text]) => `${when}: ${text}`).join('\n');
          insert.run([event.name, event.level, event.area, event.meaning, hint || null, JSON.stringify(event.fields || [])]);
        }
      } finally { insert.free(); }
      db.run('pragma query_only = on');
      return true;
    },

    async insert(input) {
      const answer: InsertAnswer = { rows: 0, bytes: 0, damaged: 0, twice: 0, end: null, last: {}, events: {}, latest: null };
      const lines = (await (input.blob as Blob).text()).split('\n');
      writing(() => {
        const current = database();
        current.run('begin');
        const insert = current.prepare(`insert or ignore into logs (${ROW_COLUMNS.join(', ')}) values (${ROW_COLUMNS.map(() => '?').join(', ')})`);
        try { for (const line of lines) if (line) addLine(line, insert, answer); }
        finally { insert.free(); current.run('commit'); }
      });
      return answer;
    },

    index() { writing(() => database().run(INDEXES)); return true; },
    query(input) {
      const statement = guarded(input.sql);
      const rows: unknown[][] = [];
      const limit = Number(input.limit);
      try {
        while (rows.length < limit && statement.step()) rows.push(statement.get().map(shorten));
        return { columns: statement.getColumnNames(), rows, more: rows.length === limit && statement.step() };
      } finally { statement.free(); }
    },
    check(input) { guarded(input.sql).free(); return null; },
    view(input) {
      const clause = clauseOf(input);
      return writing(() => {
        const current = database();
        current.run('drop table if exists temp.shown; create temp table shown (n integer primary key, id integer not null)');
        current.run(`insert into temp.shown (id) select id from logs where ${clause} order by ts, id`);
        return { count: current.exec('select count(*) from temp.shown')[0].values[0][0] };
      });
    },
    page(input) {
      const statement = database().prepare('select logs.* from temp.shown join logs using (id) where n > ? order by n limit ?');
      const rows: unknown[] = [];
      try {
        statement.bind([Math.max(0, Math.floor(Number(input.from))), Math.max(0, Math.floor(Number(input.count)))]);
        while (statement.step()) rows.push(rowOf(statement.getAsObject()));
      } finally { statement.free(); }
      return rows;
    },
    place(input) {
      const found = database().exec('select n from temp.shown where id = ?', [Number(input.id)]);
      return found.length ? Number(found[0].values[0][0]) - 1 : -1;
    },
    row(input) {
      const statement = database().prepare('select * from logs where id = ?');
      try { statement.bind([Number(input.id)]); return statement.step() ? rowOf(statement.getAsObject()) : null; }
      finally { statement.free(); }
    },
    counts(input) {
      const current = database();
      const clause = clauseOf(input);
      const [step, session] = current.exec(`select max(step is not null or schedule is not null), max(session is not null) from logs where ${clause}`)[0].values[0];
      const tally = (sql: string) => Object.fromEntries((current.exec(sql)[0]?.values || []).map(([key, n]) => [String(key), Number(n)]));
      return {
        levels: tally(`select level, count(*) from logs where ${clause} group by level`),
        events: tally(`select event, count(*) from logs where ${clause} group by event`),
        runs: tally(`select run, count(*) from logs where run is not null and (${clause}) group by run`),
        steps: tally(`select run || '/' || step, count(*) from logs where step is not null and (${clause}) group by run, step`),
        sources: tally(`select source, count(*) from logs where source is not null and (${clause}) group by source`),
        filled: { step: Boolean(step), session: Boolean(session) },
        total: Number(current.exec(`select count(*) from logs where ${clause}`)[0].values[0][0])
      };
    },
    export(input) {
      const statement = guarded(input.sql);
      const kind = input.kind === 'csv' ? 'csv' : 'jsonl';
      const parts: string[] = [];
      let rows = 0;
      let size = 0;
      let complete = true;
      try {
        const columns = statement.getColumnNames();
        if (kind === 'csv') parts.push(columns.map(csvCell).join(',') + '\r\n');
        while (statement.step()) {
          const values = statement.get();
          const line = kind === 'csv' ? values.map(csvCell).join(',') + '\r\n'
            : JSON.stringify(Object.fromEntries(columns.map((name, i) => [name, values[i]]))) + '\n';
          if (size + line.length > EXPORT_CHARACTERS) { complete = false; break; }
          parts.push(line); size += line.length; rows++;
        }
      } finally { statement.free(); }
      return { blob: new Blob(parts, { type: kind === 'csv' ? 'text/csv' : 'application/x-ndjson' }), rows, complete };
    },
    memory() {
      const [pages, size] = database().exec('select page_count, page_size from pragma_page_count(), pragma_page_size()')[0].values[0].map(Number);
      return (options.wasmMemory?.buffer.byteLength || 0) + pages * size;
    }
  };

  return { act: async (action: WorkerAction, input: WorkerInput = {}) => actions[action](input), guarded };
}
