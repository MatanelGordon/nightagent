'use strict';

// The database of the Logs page (specification, section 8): logsDB, the one way
// to the rows. It reads a range from the server, cuts the bytes into blocks of
// about 1 MB at a line end, keeps each block as a blob and hands it to SQLite in
// logs-worker.js. One call runs at a time and the others wait. SQLite cannot be
// interrupted, so the clock is here: a call that runs too long, or is stopped,
// ends the worker, and a new one gets the same blocks again, in the same order
// and so with the same ids, and the view of the list. The calls that waited run
// then. Every call but sqlOf returns a promise; a call that fails rejects with
// an Error that has a kind: sql, time, stopped, refused, memory or replaced.
// Addresses are relative to the page, so they work under any base path.

(() => {
  const BLOCK_BYTES = 1024 * 1024;
  const MAX_ROWS = 200000; // one load with everything added to it, section 13
  const MAX_BYTES = 100 * 1024 * 1024;
  const RESULT_ROWS = 10000;
  const TIMEOUTS = {sql: 15000, chat: 5000, check: 2000, export: 60000, list: 15000, load: 60000};
  const STOPPED = {stopped: 'The query was stopped.', replaced: 'A new range replaced the rows.'};

  const supported = typeof WebAssembly === 'object' && typeof Worker === 'function' && typeof ReadableStream === 'function';

  // What is loaded. load grows with every new range, so a question can tell
  // whether its rows are still the ones it started with.
  const state = {load: 0, range: null, rows: 0, bytes: 0, sources: [], complete: true, moreFrom: null,
    damaged: 0, note: '', shown: 0, loading: false};

  let registry = null; // GET api/logs/events, once
  let journal = []; // the messages that made the database, in order: open, insert…, index
  let indexed = false;
  let filter = {}; // the view of the list, as it last worked
  let last = {}; // the last ref of each source, to go on behind it
  let worker = null;
  let calls = new Map();
  let nextCall = 1;
  let broken = true; // the worker has to be started and filled first
  const queue = [];
  let current = null;
  let pumping = false;
  let network = null; // {controller, done} of the range that is being read

  const problem = (kind, message) => Object.assign(new Error(message), {kind});
  const timeOf = value => value === null || value === undefined || value === '' ? NaN : value instanceof Date ? value.getTime() : typeof value === 'number' ? value : Date.parse(value);
  const isoOf = value => typeof value === 'string' && Number.isNaN(Date.parse(value)) ? value : new Date(timeOf(value)).toISOString();
  const sourceOf = ref => ref.startsWith('a:') ? 'app' : ref.slice(2).split(':').slice(0, -2).join(':');

  // ---- The worker -----------------------------------------------------------

  function startWorker() {
    worker?.terminate();
    for (const call of calls.values()) call.reject(problem('replaced', STOPPED.replaced));
    calls = new Map();
    worker = new Worker('logs-worker.js');
    worker.onmessage = ({data}) => {
      const call = calls.get(data.call);
      if (!call) return;
      calls.delete(data.call);
      if (data.error === undefined) call.resolve(data.value);
      else call.reject(problem(/readonly/i.test(data.error) ? 'refused' : data.kind, data.error));
    };
    worker.onerror = event => {
      event.preventDefault();
      for (const call of calls.values()) call.reject(problem('sql', 'The database of this page stopped: ' + (event.message || 'unknown error')));
      calls.clear();
      broken = true;
    };
  }

  function post(action, input) {
    return new Promise((resolve, reject) => {
      const call = nextCall++;
      calls.set(call, {resolve, reject});
      worker.postMessage({call, action, input});
    });
  }

  // A new worker, filled from the blocks, with the view of the list again. It is
  // done for the job that waits for it, so Stop and a new range end it as they end
  // that job. It is not the job's query, so it has a clock of its own.
  const refill = job => clocked(job, fill, TIMEOUTS.load, 'The database of this page could not be filled again within ' + TIMEOUTS.load / 1000 + ' seconds.');

  async function fill() {
    startWorker();
    const mine = worker;
    for (const message of journal) await post(message.action, message.input);
    if (journal.length) state.shown = (await post('view', viewOf(filter))).count;
    if (worker === mine) broken = false;
  }

  function enqueue(action, input, {owner = 'list', timeout = TIMEOUTS[owner], record = false, timed = false} = {}) {
    return new Promise((resolve, reject) => {
      queue.push({action, input, owner, timeout, record, timed, resolve, reject});
      pump();
    });
  }

  async function pump() {
    if (pumping) return;
    pumping = true;
    while (queue.length) {
      const job = queue.shift();
      current = job;
      try {
        if (broken) await refill(job);
        const started = performance.now();
        const value = await run(job);
        if (job.record) journal.push({action: job.action, input: job.input});
        job.resolve(job.timed ? {...value, ms: Math.round(performance.now() - started)} : value);
      } catch (error) {
        job.reject(error.kind ? error : problem('sql', String(error.message || error)));
      }
      current = null;
    }
    pumping = false;
  }

  // Runs one call with its clock, which starts now that it runs.
  const run = job => clocked(job, () => post(job.action, job.input), job.timeout, 'It ran longer than ' + job.timeout / 1000 + ' seconds and was stopped.');

  // Work for a job, ended by its clock, Stop or a new range. SQLite cannot be
  // interrupted, so then the worker ends, and the next call fills a new one.
  async function clocked(job, work, ms, late) {
    let timer;
    const ended = new Promise((_, reject) => {
      job.abort = (kind, message) => reject(problem(kind, message));
      timer = setTimeout(() => job.abort('time', late), ms);
    });
    try {
      return await Promise.race([work(), ended]);
    } catch (error) {
      if (['time', 'stopped', 'replaced', 'memory'].includes(error.kind)) {
        worker.terminate();
        broken = true;
      }
      throw error;
    } finally {
      clearTimeout(timer);
      job.abort = null;
    }
  }

  // Ends every call: those that wait, and the one that runs.
  function replaceAll() {
    for (const job of queue.splice(0)) job.reject(problem('replaced', STOPPED.replaced));
    current?.abort?.('replaced', STOPPED.replaced);
    journal = [];
    indexed = false;
    broken = true;
  }

  // ---- Reading a range -------------------------------------------------------

  async function events() {
    if (registry) return registry;
    try {
      const response = await fetch('api/logs/events', {cache: 'no-store'});
      if (response.ok) registry = (await response.json()).events;
    } catch { /* the table events stays empty until the next load */ }
    return registry || [];
  }

  function chosen(sources) {
    return {app: !!sources.app, steps: [...new Set(sources.steps || [])], allSteps: !!sources.allSteps};
  }

  function rangeQuery(sources, after, limits) {
    const query = new URLSearchParams();
    query.set('from', isoOf(state.range.from));
    if (state.range.to !== null && state.range.to !== undefined && state.range.to !== '') query.set('to', isoOf(state.range.to));
    if (sources.app) query.set('app', '1');
    if (sources.allSteps) query.set('steps', 'all');
    for (const step of sources.steps) query.append('step', step);
    for (const ref of after) query.append('after', ref);
    if (limits) {
      query.set('max_rows', String(limits.rows));
      query.set('max_bytes', String(limits.bytes));
    }
    return query.toString();
  }

  function noteSources(sources) {
    const names = new Set(state.sources);
    if (sources.app) names.add('app');
    for (const step of sources.steps) names.add(step);
    for (const source of Object.keys(last)) names.add(source);
    state.sources = [...names];
  }

  async function stopNetwork(reason) {
    if (!network) return;
    network.controller.abort(reason);
    await network.done;
  }

  // Reads one range request into the database. The rows stay when it is cut off.
  async function stream(query, load, onProgress) {
    const controller = new AbortController();
    let finished;
    network = {controller, done: new Promise(resolve => { finished = resolve; })};
    state.loading = true;
    const result = {rows: 0, damaged: 0, complete: false, moreFrom: null, note: '', reason: null, message: '', events: {}};
    const inserts = [];
    let end = null;
    let latest = null;
    const full = error => {
      if (error.kind === 'memory' && load === state.load) outOfMemory(controller);
      throw error;
    };
    const insert = blob => inserts.push(enqueue('insert', {blob}, {timeout: TIMEOUTS.load, record: true}).catch(full).then(answer => {
      if (load !== state.load) return;
      result.rows += answer.rows;
      state.bytes += answer.bytes;
      result.damaged += answer.damaged;
      state.rows += answer.rows;
      state.damaged += answer.damaged;
      Object.assign(last, answer.last);
      for (const [name, n] of Object.entries(answer.events)) result.events[name] = (result.events[name] || 0) + n;
      if (answer.latest !== null) latest = answer.latest;
      if (answer.end) end = answer.end;
      onProgress?.({rows: state.rows, bytes: state.bytes});
    }));
    try {
      const response = await fetch('api/logs/range?' + query, {signal: controller.signal, cache: 'no-store'});
      if (!response.ok) {
        const answer = await response.json().catch(() => ({}));
        throw Object.assign(new Error(answer.error || 'The server answered ' + response.status + '.'), {status: response.status});
      }
      await readBlocks(response.body.getReader(), load, insert, controller.signal);
    } catch (error) {
      result.reason = controller.signal.aborted ? String(controller.signal.reason || 'stopped') : error.status ? 'error' : 'cut';
      result.message = error.status ? error.message : '';
    }
    const settled = await Promise.allSettled(inserts);
    const failed = settled.find(item => item.status === 'rejected')?.reason;
    if (failed && load === state.load) {
      result.reason = ['memory', 'replaced'].includes(failed.kind) ? failed.kind : 'error';
      result.message = failed.kind === 'memory' ? 'Too many rows for this browser. Choose a shorter range.' : failed.message;
    }
    if (end && !result.reason) {
      Object.assign(result, {complete: !end.more_from, moreFrom: end.more_from || null, note: end.note || ''});
      result.damaged += end.damaged || 0;
      state.damaged += end.damaged || 0;
      for (const ref of end.last || []) last[sourceOf(ref)] = ref;
      if (end.more_from) result.reason = 'limit';
    } else {
      result.reason ||= 'cut';
      result.moreFrom = latest === null ? state.moreFrom : new Date(latest).toISOString();
    }
    finished();
    if (network?.controller === controller) network = null; // a newer read may be on already
    return result;
  }

  // Cuts what arrives into blocks of about 1 MB at a line end. What is held when
  // the reading ends, breaks off or is stopped goes in too, up to its last whole
  // line: a line without its end was cut off and is left out.
  async function readBlocks(reader, load, insert, signal) {
    let held = [];
    let size = 0;
    try {
      for (;;) {
        const {done, value} = await reader.read();
        if (done) break;
        if (load !== state.load) throw problem('replaced', STOPPED.replaced);
        held.push(value);
        size += value.length;
        const cut = value.lastIndexOf(10);
        if (size < BLOCK_BYTES || cut < 0) continue;
        insert(new Blob([...held.slice(0, -1), value.subarray(0, cut + 1)]));
        held = [value.subarray(cut + 1)];
        size = held[0].length;
      }
    } finally {
      const at = held.findLastIndex(chunk => chunk.includes(10));
      if (at >= 0 && load === state.load && signal.reason !== 'memory') insert(new Blob([...held.slice(0, at), held[at].subarray(0, held[at].lastIndexOf(10) + 1)]));
    }
  }

  // SQLite ran out of memory: the reading stops, the blocks that wait are dropped,
  // and the worker starts again empty, so that the range can be made shorter.
  function outOfMemory(controller) {
    controller.abort('memory');
    for (const job of queue.filter(item => item.action === 'insert')) {
      queue.splice(queue.indexOf(job), 1);
      job.reject(problem('memory', 'Too many rows for this browser.'));
    }
    journal = journal.filter(message => message.action === 'open');
    indexed = false;
    last = {};
    Object.assign(state, {rows: 0, bytes: 0, shown: 0});
    broken = true;
  }

  // Finishes a read: indexes once per load, the view of the list again, and the state.
  async function settle(result, load) {
    if (load !== state.load) return {...result, reason: 'replaced'};
    try {
      if (!indexed && journal.length) {
        await enqueue('index', {}, {timeout: TIMEOUTS.load, record: true});
        indexed = true;
      }
      state.shown = (await enqueue('view', viewOf(filter))).count;
    } catch (error) {
      if (load !== state.load) return {...result, reason: 'replaced'};
      result.reason ||= error.kind === 'memory' ? 'memory' : 'error';
      result.message ||= error.message;
    }
    noteSources({app: false, steps: []});
    Object.assign(state, {complete: result.complete, moreFrom: result.moreFrom, note: result.note || state.note, loading: false});
    return {...result, rows: state.rows, damaged: state.damaged};
  }

  // A new database for a new load. The old rows go, and every call that waits
  // ends. keep holds the last rows of each source, to go on behind them. The
  // number grows first, so a read or a Follow that waits sees at once that its
  // rows are replaced; then every read stops before the new one starts. A query
  // or a moment of Show in list belongs to the old rows and is not the new view.
  async function begin(range, sources, keep) {
    const load = ++state.load;
    filter = {...filter, sql: '', from: '', to: ''};
    while (network) await stopNetwork('replaced');
    if (load !== state.load) return load;
    replaceAll();
    last = keep ? last : {};
    Object.assign(state, {range: {...range, ...sources, zone: range.zone || state.range?.zone || Intl.DateTimeFormat().resolvedOptions().timeZone},
      rows: 0, bytes: 0, sources: keep ? state.sources : [], complete: false, moreFrom: null, damaged: 0, note: '', shown: 0, loading: true});
    const list = await events();
    if (load === state.load) enqueue('open', {zone: state.range.zone, events: list}, {record: true}).catch(() => {});
    return load;
  }

  async function load(range, onProgress) {
    if (!supported) return {rows: 0, damaged: 0, complete: false, moreFrom: null, note: '', reason: 'unsupported', message: 'This browser cannot show the log.'};
    const sources = chosen(range);
    const loadNumber = await begin(range, sources, false);
    if (loadNumber !== state.load) return {rows: 0, reason: 'replaced'};
    noteSources(sources);
    const result = await stream(rangeQuery(sources, [], null), loadNumber, onProgress);
    return settle(result, loadNumber);
  }

  // Load from 02:14: replaces all rows and goes on behind the last ones. The range
  // then starts at 02:14, so its start, complete and the yellow line say which
  // part is loaded.
  async function loadFrom(onProgress) {
    if (!state.range) return {rows: 0, reason: 'empty'};
    const sources = chosen(state.range);
    const after = Object.values(last);
    const loadNumber = await begin(rangeFrom(state.range, state.moreFrom), sources, true);
    if (loadNumber !== state.load) return {rows: 0, reason: 'replaced'};
    const result = await stream(rangeQuery(sources, after, null), loadNumber, onProgress);
    return settle(result, loadNumber);
  }

  // The range of Load from: from where the rows go on, a range of its own.
  function rangeFrom(range, moreFrom) {
    const from = timeOf(moreFrom);
    return Number.isFinite(from) ? {...range, from, preset: 'custom'} : range;
  }

  // Continue, Follow and a session: more rows in the same load, behind the last
  // row of each source. With to, the end of the range changes (null: open, Follow).
  // One reading at a time; one that waited for a range that was replaced ends.
  async function add(sources, onProgress) {
    if (!state.range) return {rows: 0, reason: 'empty', events: {}};
    const loadNumber = state.load;
    while (network) {
      await network.done;
      if (loadNumber !== state.load) return {rows: 0, damaged: 0, complete: false, moreFrom: null, note: '', reason: 'replaced', message: '', events: {}};
    }
    const wanted = chosen(sources);
    if ('to' in sources) state.range.to = sources.to;
    const left = {rows: MAX_ROWS - state.rows, bytes: MAX_BYTES - state.bytes};
    if (left.rows <= 0 || left.bytes <= 0) {
      Object.assign(state, {complete: false, moreFrom: state.moreFrom});
      return {rows: 0, damaged: 0, complete: false, moreFrom: state.moreFrom, note: '', reason: 'limit', message: '', events: {}};
    }
    const after = Object.entries(last).filter(([source]) => source === 'app' ? wanted.app : wanted.allSteps || wanted.steps.includes(source)).map(([, ref]) => ref);
    state.range.app ||= wanted.app;
    state.range.allSteps ||= wanted.allSteps;
    state.range.steps = [...new Set([...(state.range.steps || []), ...wanted.steps])];
    noteSources(wanted);
    const result = await stream(rangeQuery(wanted, after, left), loadNumber, onProgress);
    const settled = await settle(result, loadNumber);
    return {...settled, rows: result.rows, events: result.events};
  }

  // ---- The view of the list and SQL -----------------------------------------

  function literal(value) {
    return "'" + String(value).replace(/'/g, "''").replace(/\0/g, "' || char(0) || '") + "'";
  }

  // The conditions of a filter as SQL. The same text is the view of the list and
  // what Show as SQL shows, so both give the same rows.
  function conditions(wanted = {}) {
    const parts = [];
    const list = values => values.map(literal).join(', ');
    if (wanted.levels?.length) parts.push('level in (' + list(wanted.levels) + ')');
    if (wanted.events?.length) parts.push('event in (' + list(wanted.events) + ')');
    for (const key of ['run', 'step', 'schedule']) if (wanted[key]) parts.push(key + ' = ' + literal(wanted[key]));
    const from = timeOf(wanted.from);
    const to = timeOf(wanted.to);
    if (Number.isFinite(from)) parts.push('ts >= ' + Math.floor(from));
    if (Number.isFinite(to)) parts.push('ts < ' + Math.ceil(to));
    if (wanted.text) parts.push("instr(lower(message || char(10) || event || char(10) || coalesce(step, '') || char(10) || data), lower(" + literal(wanted.text) + ')) > 0');
    return parts;
  }

  const viewOf = wanted => ({where: conditions(wanted).join(' and ') || '1', sql: wanted.sql ? String(wanted.sql) : ''});

  // The statement without what may follow it: semicolons, spaces and comments,
  // which the worker's guard allows. Strings, quoted names and comments are read
  // as SQLite reads them, so a -- or ; inside them stays.
  function statementOf(sql) {
    const text = String(sql);
    let end = 0;
    for (let i = 0; i < text.length;) {
      const two = text.slice(i, i + 2);
      if (two === '--') i = text.includes('\n', i) ? text.indexOf('\n', i) + 1 : text.length;
      else if (two === '/*') i = text.includes('*/', i + 2) ? text.indexOf('*/', i + 2) + 2 : text.length;
      else if (/\s|;/.test(text[i])) i++;
      else {
        const close = {"'": "'", '"': '"', '`': '`', '[': ']'}[text[i]];
        i = close ? (text.indexOf(close, i + 1) + 1 || text.length) : i + 1;
        end = i;
      }
    }
    return text.slice(0, end).trim();
  }

  function sqlOf(wanted = {}) {
    const parts = conditions(wanted);
    if (wanted.sql) parts.push('id in (select id from (\n' + statementOf(wanted.sql) + '\n))');
    return 'select * from logs' + (parts.length ? '\nwhere ' + parts.join('\n  and ') : '') + '\norder by ts, id';
  }

  const loaded = () => journal.length > 0 || queue.some(job => job.record);

  // The list shows this filter from now on. One that fails, such as a query
  // that runs too long, leaves the one before.
  async function view(wanted = {}) {
    if (!loaded()) {
      filter = {...wanted};
      return {count: 0};
    }
    state.shown = (await enqueue('view', viewOf(wanted))).count;
    filter = {...wanted};
    return {count: state.shown};
  }

  const none = value => async (...input) => loaded() ? value(...input) : value.empty;
  const pageOf = Object.assign((from, count) => enqueue('page', {from, count}), {empty: []});
  const placeOf = Object.assign(id => enqueue('place', {id}), {empty: -1});
  const rowOf = Object.assign(id => enqueue('row', {id}), {empty: null});
  const countsOf = Object.assign(wanted => enqueue('counts', viewOf(wanted || {})), {empty: {levels: {}, events: {}, runs: {}, steps: {}, total: 0}});

  function query(sql, {limit = RESULT_ROWS, timeout, owner = 'sql'} = {}) {
    if (!loaded()) return Promise.reject(problem('sql', 'No rows are loaded.'));
    return enqueue('query', {sql, limit}, {owner, timeout: timeout ?? TIMEOUTS[owner] ?? TIMEOUTS.sql, timed: true});
  }

  async function check(sql) {
    if (!loaded()) return null;
    try {
      return await enqueue('check', {sql}, {owner: 'check'});
    } catch (error) {
      if (error.kind === 'replaced') return null;
      return {message: error.message};
    }
  }

  function stopQuery(owner) {
    for (const job of queue.filter(item => item.owner === owner)) {
      queue.splice(queue.indexOf(job), 1);
      job.reject(problem('stopped', STOPPED.stopped));
    }
    if (current?.owner === owner) current.abort?.('stopped', STOPPED.stopped);
    return Promise.resolve();
  }

  function download(sql, kind) {
    if (!loaded()) return Promise.reject(problem('sql', 'No rows are loaded.'));
    return enqueue('export', {sql, kind: kind === 'csv' ? 'csv' : 'jsonl'}, {owner: 'sql', timeout: TIMEOUTS.export});
  }

  window.logsDB = Object.freeze({
    supported,
    get state() { return state; },
    load, loadFrom, add,
    stopLoad: () => stopNetwork('stopped'),
    query, check, stopQuery,
    view,
    page: none(pageOf),
    place: none(placeOf),
    row: none(rowOf),
    counts: none(countsOf),
    sqlOf,
    export: download,
    // How much memory SQLite holds: WebAssembly's and the pages of the database.
    memory: none(Object.assign(() => enqueue('memory', {}), {empty: 0}))
  });
})();
