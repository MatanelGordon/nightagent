'use strict';

// SQLite of the Logs page, in a worker (specification, section 8). The page sends
// it the blocks of a range in order and keeps them, so that a worker that had to
// be ended is replaced by one that gets the same blocks and gives the same ids.
// Only this file may compile WebAssembly. Addresses are relative to this file,
// which lies beside the page, so they work under any base path.
//
// A message is {call, action, input}; the answer is {call, value} or
// {call, error, kind}. kind is 'refused' (the guard), 'sql' (SQLite) or 'memory'.
// When SQLite cannot be loaded, every call of this worker fails with that reason,
// and the page tries a new worker for the next call.

importScripts('vendor/sqljs-1.17.0/sql-wasm.js');

const SCHEMA = `
create table logs (
  id integer primary key, ts integer not null, time text not null, level text not null, event text not null,
  area text not null, run text, step text, session text, schedule text, message text not null, src text,
  repeats integer not null default 0, data text not null default '{}', exact integer not null default 1,
  bytes integer, ref text not null unique, origin text);
create table runs (run text primary key, schedule text, started integer, finished integer,
  paused integer, steps integer, done integer, failed integer, other integer);
create table steps (run text, step text, chain text, status text, attempts integer, waits integer,
  started integer, finished integer, harness text, branch text, report text, note text, session text,
  primary key (run, step));
create table events (name text primary key, level text, area text, meaning text, hint text, fields text);`;
const INDEXES = `
create index if not exists logs_ts on logs(ts, id);
create index if not exists logs_event on logs(event, ts);
create index if not exists logs_level on logs(level, ts);
create index if not exists logs_step on logs(run, step, ts);
create index if not exists logs_session on logs(session, ts);`;
const RUN_COLUMNS = ['run', 'schedule', 'started', 'finished', 'paused', 'steps', 'done', 'failed', 'other'];
const STEP_COLUMNS = ['run', 'step', 'chain', 'status', 'attempts', 'waits', 'started', 'finished', 'harness', 'branch', 'report', 'note', 'session'];
const ROW_COLUMNS = ['ts', 'time', 'level', 'event', 'area', 'run', 'step', 'session', 'schedule', 'message', 'src', 'repeats', 'data', 'exact', 'bytes', 'ref', 'origin'];
const CELL_CHARACTERS = 2000; // of one cell of a result, section 13
const EXPORT_CHARACTERS = 200 * 1024 * 1024; // of a download
const REFUSED = 'Only SELECT, WITH and EXPLAIN work here.';
const MEMORY = /out of memory|memory access out of bounds|cannot enlarge memory|allocation failed|array buffer allocation/i;

let sqlite = null;
let db = null;
let wasmMemory = null; // WebAssembly's memory, which sql.js does not show
let clock = null; // the time of a second as text in NightAgent's timezone
const ready = new Promise((resolve, reject) => {
  const failed = error => reject(new Error('SQLite could not be loaded: ' + (error?.message || error)));
  initSqlJs({
    useOldExtensionFunctions: false, // SQLite's own functions instead of an outdated set
    instantiateWasm(imports, done) {
      WebAssembly.instantiateStreaming(fetch('vendor/sqljs-1.17.0/sql-wasm.wasm'), imports).then(({instance, module}) => {
        wasmMemory = Object.values(instance.exports).find(value => value instanceof WebAssembly.Memory);
        done(instance, module);
      }).catch(failed);
      return {};
    }
  }).then(resolve, failed);
});
ready.catch(() => {}); // each call says it

class Refusal extends Error {}

// For statements of this file only, which need temporary tables. SQL of a person
// or the model never runs in here.
function writing(work) {
  db.run('pragma query_only = off');
  try { return work(); } finally { db.run('pragma query_only = on'); }
}

// The only way to run SQL of a person or the model. The text is checked before
// SQLite sees it, because 'explain pragma query_only = off' takes effect while
// it is prepared. Then only the first statement is prepared. The iterator keeps
// a copy of the text in WebAssembly's memory until it is finished, so it is
// finished here, and the statement that is given back is prepared on its own.
function guarded(sql) {
  let text = String(sql ?? '').trim();
  for (let cut; (cut = text.replace(/^(--[^\n]*(\n|$)|\/\*[\s\S]*?(\*\/|$))\s*/, '')) !== text;) text = cut;
  if (!/^(explain\s+(query\s+plan\s+)?)?(select|with)\b/i.test(text)) throw new Refusal(REFUSED);
  const statements = db.iterateStatements(text);
  let rest;
  try {
    if (statements.next().done) throw new Refusal(REFUSED);
    rest = statements.getRemainingSQL().replace(/--[^\n]*(\n|$)|\/\*[\s\S]*?(\*\/|$)/g, '').replace(/[\s;]+/g, '');
  } finally {
    statements.return();
  }
  if (rest) throw new Refusal('Only one statement works here.');
  return db.prepare(text);
}

const shorten = value => typeof value === 'string' && value.length > CELL_CHARACTERS ? value.slice(0, CELL_CHARACTERS) + '…' : value;
const sourceOf = ref => ref.startsWith('a:') ? 'app' : ref.slice(2).split(':').slice(0, -2).join(':');
const originOf = item => item.event.startsWith('ui.') ? 'ui' : typeof item.origin === 'string' && item.origin ? item.origin : null;

// The time of a row as text, '2026-12-18 21:04:05.123'. Formatting a date is
// slow, so it is done once per second.
let second = null;
let secondText = '';
function localTime(ts) {
  const s = Math.floor(ts / 1000);
  if (s !== second) {
    second = s;
    secondText = clock.format(s * 1000).replace('T', ' ');
  }
  return secondText + '.' + String(((ts % 1000) + 1000) % 1000).padStart(3, '0');
}

// Replaces runs or steps with the state of now. The caller has switched the guard off.
function replaceTable(name, columns, items) {
  db.run('delete from ' + name);
  const insert = db.prepare('insert or replace into ' + name + ' (' + columns.join(', ') + ') values (' + columns.map(() => '?').join(', ') + ')');
  try {
    for (const item of items || []) insert.run(columns.map(column => typeof item[column] === 'boolean' ? Number(item[column]) : item[column] ?? null));
  } finally { insert.free(); }
}

// The clause of a view or of counts: the filter of the page, and the ids of a
// query that went through the guard, which a statement of this file stores.
function clauseOf({where, sql}) {
  if (!sql) return where || '1';
  const statement = guarded(sql);
  const ids = [];
  try {
    const column = statement.getColumnNames().indexOf('id');
    if (column < 0) throw new Refusal('The query needs a column id to show its rows in the list.');
    while (statement.step()) ids.push(statement.get()[column]);
  } finally { statement.free(); }
  writing(() => {
    db.run('drop table if exists temp.wanted; create temp table wanted (id integer primary key)');
    const insert = db.prepare('insert or ignore into temp.wanted values (?)');
    try { for (const id of ids) if (Number.isInteger(id)) insert.run([id]); } finally { insert.free(); }
  });
  return '(' + (where || '1') + ') and id in (select id from temp.wanted)';
}

// A row as the page gets it: an object, with data read.
function rowOf(item) {
  if (item && typeof item.data === 'string') {
    try { item.data = JSON.parse(item.data); } catch { /* shown as it is */ }
  }
  return item;
}

function addLine(line, insert, answer) {
  let item;
  try { item = JSON.parse(line); } catch { answer.damaged++; return; }
  if (item?.state) {
    replaceTable('runs', RUN_COLUMNS, item.state.runs);
    replaceTable('steps', STEP_COLUMNS, item.state.steps);
    return;
  }
  if (item?.end) { answer.end = item; return; }
  if (typeof item?.ref !== 'string' || !Number.isFinite(item.ts) || typeof item.event !== 'string') { answer.damaged++; return; }
  insert.run([item.ts, localTime(item.ts), item.level || 'info', item.event, item.event.split('.')[0], item.run ?? null, item.step ?? null, item.session ?? null, item.schedule ?? null,
    item.message ?? '', item.src ?? null, item.repeats ?? 0, JSON.stringify(item.data ?? {}), item.exact === false ? 0 : 1, item.bytes ?? null, item.ref, originOf(item)]);
  if (!db.getRowsModified()) { answer.twice++; return; }
  answer.rows++;
  answer.bytes += Number.isFinite(item.bytes) ? item.bytes : 0; // the server's unit of max_bytes: the original line, for each of its parts
  answer.last[sourceOf(item.ref)] = item.ref;
  answer.events[item.event] = (answer.events[item.event] || 0) + 1;
  answer.latest = item.ts;
}

// A cell that a spreadsheet would run gets a leading quote.
function csvCell(value) {
  if (value === null || value === undefined) return '';
  let text = String(value);
  if (/^[=+\-@\t\r]/.test(text)) text = "'" + text;
  return /[",\r\n]/.test(text) ? '"' + text.replace(/"/g, '""') + '"' : text;
}

const actions = {
  // A new, empty database with the registry of events.
  open({zone, events}) {
    db?.close();
    db = new sqlite.Database();
    second = null;
    clock = new Intl.DateTimeFormat('sv-SE', {timeZone: zone || undefined, year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit', hourCycle: 'h23'});
    db.create_function('regexp', (pattern, value) => value !== null && new RegExp(pattern, 'i').test(value) ? 1 : 0);
    db.run(SCHEMA);
    const insert = db.prepare('insert or replace into events values (?, ?, ?, ?, ?, ?)');
    try {
      for (const event of events || []) {
        const hint = event.hint || Object.entries(event.hints || {}).map(([when, text]) => when + ': ' + text).join('\n');
        insert.run([event.name, event.level, event.area, event.meaning, hint || null, JSON.stringify(event.fields || [])]);
      }
    } finally { insert.free(); }
    db.run('pragma query_only = on');
    return true;
  },

  // One block of a range: lines of JSON. The state replaces runs and steps, the
  // end is given back, every other line is a row. A line that cannot be read is
  // damaged, and a row that is there already is not added again. bytes adds up
  // the bytes of the rows, as the server counts them for its limits.
  async insert({blob}) {
    const answer = {rows: 0, bytes: 0, damaged: 0, twice: 0, end: null, last: {}, events: {}, latest: null};
    const lines = (await blob.text()).split('\n');
    writing(() => {
      db.run('begin');
      const insert = db.prepare('insert or ignore into logs (' + ROW_COLUMNS.join(', ') + ') values (' + ROW_COLUMNS.map(() => '?').join(', ') + ')');
      try {
        for (const line of lines) if (line) addLine(line, insert, answer);
      } finally {
        insert.free();
        db.run('commit');
      }
    });
    return answer;
  },

  index() {
    writing(() => db.run(INDEXES));
    return true;
  },

  query({sql, limit}) {
    const statement = guarded(sql);
    const rows = [];
    try {
      while (rows.length < limit && statement.step()) rows.push(statement.get().map(shorten));
      return {columns: statement.getColumnNames(), rows, more: rows.length === limit && statement.step()};
    } finally { statement.free(); }
  },

  check({sql}) {
    guarded(sql).free();
    return null;
  },

  view(filter) {
    const clause = clauseOf(filter);
    return writing(() => {
      db.run('drop table if exists temp.shown; create temp table shown (n integer primary key, id integer not null)');
      db.run('insert into temp.shown (id) select id from logs where ' + clause + ' order by ts, id');
      return {count: db.exec('select count(*) from temp.shown')[0].values[0][0]};
    });
  },

  page({from, count}) {
    const statement = db.prepare('select logs.* from temp.shown join logs using (id) where n > ? order by n limit ?');
    const rows = [];
    try {
      statement.bind([Math.max(0, Math.floor(from)), Math.max(0, Math.floor(count))]);
      while (statement.step()) rows.push(rowOf(statement.getAsObject()));
    } finally { statement.free(); }
    return rows;
  },

  place({id}) {
    const found = db.exec('select n from temp.shown where id = ?', [Number(id)]);
    return found.length ? found[0].values[0][0] - 1 : -1;
  },

  row({id}) {
    const statement = db.prepare('select * from logs where id = ?');
    try {
      statement.bind([Number(id)]);
      return statement.step() ? rowOf(statement.getAsObject()) : null;
    } finally { statement.free(); }
  },

  counts(filter) {
    const clause = clauseOf(filter);
    const tally = sql => Object.fromEntries((db.exec(sql)[0]?.values ?? []).map(([key, n]) => [key, n]));
    return {
      levels: tally('select level, count(*) from logs where ' + clause + ' group by level'),
      events: tally('select event, count(*) from logs where ' + clause + ' group by event'),
      runs: tally('select run, count(*) from logs where run is not null and (' + clause + ') group by run'),
      steps: tally("select run || '/' || step, count(*) from logs where step is not null and (" + clause + ') group by run, step'),
      total: db.exec('select count(*) from logs where ' + clause)[0].values[0][0]
    };
  },

  // All rows of a query as CSV or JSON lines, up to 200 MB.
  export({sql, kind}) {
    const statement = guarded(sql);
    const parts = [];
    let rows = 0;
    let size = 0;
    let complete = true;
    try {
      const columns = statement.getColumnNames();
      if (kind === 'csv') parts.push(columns.map(csvCell).join(',') + '\r\n');
      while (statement.step()) {
        const values = statement.get();
        const line = kind === 'csv' ? values.map(csvCell).join(',') + '\r\n' : JSON.stringify(Object.fromEntries(columns.map((name, i) => [name, values[i]]))) + '\n';
        if (size + line.length > EXPORT_CHARACTERS) { complete = false; break; }
        parts.push(line);
        size += line.length;
        rows++;
      }
    } finally { statement.free(); }
    return {blob: new Blob(parts, {type: kind === 'csv' ? 'text/csv' : 'application/x-ndjson'}), rows, complete};
  },

  // sql.js keeps the database as a file in JavaScript's memory, outside WebAssembly's.
  memory() {
    const [pages, size] = db.exec('select page_count, page_size from pragma_page_count(), pragma_page_size()')[0].values[0];
    return (wasmMemory ? wasmMemory.buffer.byteLength : 0) + pages * size;
  }
};

onmessage = async ({data: {call, action, input}}) => {
  try {
    sqlite ??= await ready;
    postMessage({call, value: await actions[action](input || {})});
  } catch (error) {
    const message = String(error?.message ?? error);
    postMessage({call, error: message, kind: error instanceof Refusal ? 'refused' : MEMORY.test(message) ? 'memory' : 'sql'});
  }
};
