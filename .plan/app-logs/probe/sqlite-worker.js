// Runs in the worker. See run.cjs. The table is the one of spec.md, section 8.
importScripts('/sql-wasm.js');

const schema = `
create table logs (
  id integer primary key, ts integer not null, time text not null, level text not null, event text not null, area text not null,
  run text, step text, schedule text, message text not null, src text, repeats integer not null default 0,
  data text not null default '{}', exact integer not null default 1, bytes integer, ref text not null unique);`;
const indexes = `
create index logs_ts on logs(ts, id);
create index logs_event on logs(event, ts);
create index logs_level on logs(level, ts);
create index logs_step on logs(run, step, ts);`;

let sqlite, db, memory;
// sql.js does not show its memory, so the file is started here and the memory kept.
const ready = initSqlJs({
  useOldExtensionFunctions: false, // SQLite's own functions instead of an outdated set.
  instantiateWasm(imports, done) {
    WebAssembly.instantiateStreaming(fetch('/sql-wasm.wasm'), imports).then(({ instance, module }) => {
      memory = Object.values(instance.exports).find(value => value instanceof WebAssembly.Memory);
      done(instance, module);
    });
    return {};
  },
}).then(module => { sqlite = module; });

// For statements of this file only. SQL of a person or the model never runs in here.
function writing(work) {
  db.run('pragma query_only = off');
  try { return work(); } finally { db.run('pragma query_only = on'); }
}

// The only way to run SQL of a person or the model.
function guarded(sql) {
  let text = sql.trim();
  for (let cut; (cut = text.replace(/^(--[^\n]*(\n|$)|\/\*[\s\S]*?(\*\/|$))\s*/, '')) !== text;) text = cut;
  // Checked before SQLite sees it: 'explain pragma query_only = off' takes effect while it is prepared.
  if (!/^(explain\s+(query\s+plan\s+)?)?(select|with)\b/i.test(text)) throw new Error('only select, with and explain');
  // sql.js prepares the first statement only and gives back the rest.
  const statements = db.iterateStatements(text), first = statements.next();
  if (first.done) throw new Error('empty');
  const rest = statements.getRemainingSQL().replace(/--[^\n]*(\n|$)|\/\*[\s\S]*?(\*\/|$)/g, '').replace(/[\s;]+/g, '');
  if (rest) { first.value.free(); throw new Error('more than one statement'); }
  return first.value;
}

const actions = {
  async fill(blobs) {
    const times = {}, clock = async (name, work) => { const t = performance.now(); const value = await work(); times[name] = Math.round(performance.now() - t); return value; };
    db = new sqlite.Database();
    db.create_function('regexp', (pattern, value) => value !== null && new RegExp(pattern, 'i').test(value) ? 1 : 0);
    db.run(schema);
    const format = new Intl.DateTimeFormat('sv-SE', { timeZone: 'Asia/Jerusalem', dateStyle: 'short', timeStyle: 'medium' });
    let id = 0, second = 0, text = '';
    await clock('200,000 rows: parse and insert', async () => {
      db.run('begin');
      const insert = db.prepare('insert into logs values (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)');
      for (const blob of blobs) {
        for (const line of (await blob.text()).split('\n')) {
          if (!line) continue;
          const r = JSON.parse(line), s = Math.floor(r.ts / 1000);
          if (s !== second) { second = s; text = format.format(s * 1000); } // Formatting a date is slow, so once per second.
          insert.run([++id, r.ts, text + '.' + String(r.ts % 1000).padStart(3, '0'), r.level, r.event, r.event.split('.')[0], r.run ?? null, r.step ?? null,
            r.schedule ?? null, r.message, r.src ?? null, r.repeats ?? 0, JSON.stringify(r.data ?? {}), r.exact === false ? 0 : 1, r.bytes ?? null, r.ref]);
        }
      }
      insert.free();
      db.run('commit');
    });
    await clock('four indexes', () => db.run(indexes));
    db.run('pragma query_only = on');
    return { rows: id, times };
  },

  query({ sql, limit }) {
    const statement = guarded(sql), rows = [];
    try {
      while (rows.length < limit && statement.step()) rows.push(statement.get());
      return { columns: statement.getColumnNames(), rows };
    } finally { statement.free(); }
  },

  // 'where' is made by the page from its filter controls.
  filter(where) {
    return writing(() => {
      db.run('drop table if exists temp.shown; create temp table shown (n integer primary key, id integer not null)');
      db.run(`insert into shown (id) select id from logs where ${where} order by ts, id`);
      return db.exec('select count(*) from shown')[0].values[0][0];
    });
  },

  // "Show in list": the ids come out of the guarded query, a statement of our own writes them.
  filterBySQL(sql) {
    const statement = guarded(sql), ids = new Set();
    try {
      const column = statement.getColumnNames().indexOf('id');
      if (column < 0) throw new Error('no column id');
      while (statement.step()) ids.add(statement.get()[column]);
    } finally { statement.free(); }
    return writing(() => {
      db.run('drop table if exists temp.wanted; create temp table wanted (id integer primary key)');
      const insert = db.prepare('insert or ignore into wanted values (?)');
      for (const id of ids) if (Number.isInteger(id)) insert.run([id]);
      insert.free();
      return actions.filter('id in (select id from wanted)');
    });
  },

  page({ from, count }) {
    return db.exec(`select logs.* from shown join logs using (id) where n > ${Number(from)} order by n limit ${Number(count)}`)[0]?.values ?? [];
  },

  // sql.js keeps the database as a file in JavaScript's memory, outside WebAssembly's.
  memory() {
    const [pages, size] = db.exec('select page_count, page_size from pragma_page_count(), pragma_page_size()')[0].values[0];
    return memory.buffer.byteLength + pages * size;
  },
};

onmessage = async ({ data: { call, action, input } }) => {
  try {
    await ready;
    postMessage({ call, value: await actions[action](input) });
  } catch (e) { postMessage({ call, error: String(e.message ?? e) }); }
};
