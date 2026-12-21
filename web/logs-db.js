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
// Addresses are relative to the page, so they work under any base path. What
// holds no state, such as the SQL of a filter, is in logs-db-parts.js.

(() => {
  const MAX_ROWS = 200000; // one load with everything added to it, section 13
  const MAX_BYTES = 100 * 1024 * 1024;
  const RESULT_ROWS = 10000;
  const TIMEOUTS = {sql: 15000, chat: 5000, check: 2000, export: 60000, list: 15000, load: 60000};
  const STOPPED = {stopped: 'The query was stopped.', replaced: 'A new range replaced the rows.'};
  // Why a read added less than it asked for, in the words that follow "could not be added: ".
  const WHY = {limit: 'the page holds the most rows it can.', cut: 'the connection broke off.', stopped: 'it was stopped.', empty: 'no range is loaded.'};
  const {timeOf, isoOf, sourceOf, chosen, coversRange, rangeQuery, rangeFrom, readBlocks, joined, partialAfter, rawPart, viewOf, sqlOf} = logsDBParts;

  const supported = typeof WebAssembly === 'object' && typeof Worker === 'function' && typeof ReadableStream === 'function';

  // What is loaded. load grows with every new range, so a question can tell
  // whether its rows are still the ones it started with. reason and message say
  // why the load is not complete (cut, stopped, limit, error, memory), for the
  // yellow line. partial names the sessions that were added only in part.
  const state = {load: 0, range: null, rows: 0, bytes: 0, sources: [], partial: [], complete: true, moreFrom: null,
    reason: null, message: '', damaged: 0, note: '', shown: 0, loading: false};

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
  let opening = null; // a new load, from its new number until its read has ended
  let newest = null; // the time of the newest row of the load

  const problem = (kind, message) => Object.assign(new Error(message), {kind});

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
    onProgress?.({rows: state.rows, bytes: state.bytes, started: true}); // the read is on, and Stop reaches it
    const result = {rows: 0, damaged: 0, complete: false, moreFrom: null, note: '', reason: null, message: '', events: {}, ended: false};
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
      if (answer.latest !== null) {
        latest = answer.latest;
        newest = Math.max(newest ?? answer.latest, answer.latest);
      }
      if (answer.end) end = answer.end;
      onProgress?.({rows: state.rows, bytes: state.bytes});
    }));
    try {
      const response = await fetch('api/logs/range?' + query, {signal: controller.signal, cache: 'no-store'});
      if (!response.ok) {
        const answer = await response.json().catch(() => ({}));
        throw Object.assign(new Error(answer.error || 'The server answered ' + response.status + '.'), {status: response.status});
      }
      await readBlocks(response.body.getReader(), insert, {going: () => load === state.load, replaced: () => problem('replaced', STOPPED.replaced), signal: controller.signal});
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
      Object.assign(result, {complete: !end.more_from, moreFrom: end.more_from || null, note: end.note || '', ended: true});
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
    newest = null;
    Object.assign(state, {rows: 0, bytes: 0, shown: 0, partial: []});
    broken = true;
  }

  // Finishes a read: indexes once per load, the view of the list again, and the
  // state. A read of every source says what is loaded (whole); one of some sources
  // that brought rows adds its gap to it (part); one that brought nothing leaves it.
  async function settle(result, load, mode = 'whole') {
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
    const loaded = {whole: () => ({complete: result.complete, moreFrom: result.moreFrom, reason: result.reason, message: result.message}),
      part: () => joined(state, result), none: () => ({})}[mode]();
    Object.assign(state, loaded, {note: result.note || state.note, loading: false});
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
    newest = null;
    Object.assign(state, {range: {...range, ...sources, zone: range.zone || state.range?.zone || Intl.DateTimeFormat().resolvedOptions().timeZone},
      rows: 0, bytes: 0, sources: keep ? state.sources : [], partial: [], complete: false, moreFrom: null, reason: null, message: '', damaged: 0, note: '', shown: 0, loading: true});
    const list = await events();
    if (load === state.load) enqueue('open', {zone: state.range.zone, events: list}, {record: true}).catch(() => {});
    return load;
  }

  // A new load holds the reading from its new number on (it may still ask for the
  // registry), so a Continue, Follow or session that comes in that time waits for
  // it instead of reading beside it. The number grows before this returns.
  function holding(work) {
    const done = work.catch(() => {}).then(() => { if (opening === done) opening = null; });
    opening = done;
    return work;
  }

  const load = (range, onProgress) => holding(loadRange(range, onProgress));

  async function loadRange(range, onProgress) {
    if (!supported) return {rows: 0, damaged: 0, complete: false, moreFrom: null, note: '', reason: 'unsupported', message: 'This browser cannot show the log.'};
    const sources = chosen(range);
    const loadNumber = await begin(range, sources, false);
    if (loadNumber !== state.load) return {rows: 0, reason: 'replaced'};
    noteSources(sources);
    const result = await stream(rangeQuery(state.range, sources, [], null), loadNumber, onProgress);
    return settle(result, loadNumber);
  }

  // Load from 02:14: replaces all rows and goes on behind the last ones. The range
  // then starts at 02:14, so its start, complete and the yellow line say which
  // part is loaded. Without a time to go on from it does nothing.
  function loadFrom(onProgress) {
    if (!state.range || !Number.isFinite(timeOf(state.moreFrom))) return Promise.resolve({rows: 0, reason: 'empty'});
    return holding(loadOn(onProgress));
  }

  async function loadOn(onProgress) {
    const sources = chosen(state.range);
    const after = Object.values(last);
    const loadNumber = await begin(rangeFrom(state.range, state.moreFrom), sources, true);
    if (loadNumber !== state.load) return {rows: 0, reason: 'replaced'};
    const result = await stream(rangeQuery(state.range, sources, after, null), loadNumber, onProgress);
    return settle(result, loadNumber);
  }

  // Continue, Follow and a session: more rows in the same load, behind the last
  // row of each source. With to, the end of the range changes (null: open, Follow).
  // One reading at a time; one that waited for a range that was replaced ends.
  // A source counts as loaded, and is a source of the range, only when rows or
  // the end came back; added says so, and a session whose read did not end is
  // in state.partial until one does. message says why a read did not end.
  async function add(sources, onProgress) {
    const answer = (result, added) => ({rows: 0, damaged: 0, complete: false, moreFrom: null, note: '', events: {}, ...result,
      added, message: result.message || WHY[result.reason] || ''});
    if (!state.range) return answer({reason: 'empty'}, false);
    const loadNumber = state.load;
    while (network || opening) {
      await (network ? network.done : opening);
      if (loadNumber !== state.load) return answer({reason: 'replaced'}, false);
    }
    const wanted = chosen(sources);
    const whole = coversRange(wanted, state.range);
    if ('to' in sources) state.range.to = sources.to;
    const left = {rows: MAX_ROWS - state.rows, bytes: MAX_BYTES - state.bytes};
    if (left.rows <= 0 || left.bytes <= 0) {
      // Full: Load from goes on behind the newest row, if nothing earlier is missing.
      const full = {complete: false, moreFrom: state.moreFrom || (newest === null ? null : isoOf(newest)), reason: 'limit', message: ''};
      if (whole) Object.assign(state, full);
      return answer({...full, rows: 0}, false);
    }
    const after = Object.entries(last).filter(([source]) => source === 'app' ? wanted.app : wanted.allSteps || wanted.steps.includes(source)).map(([, ref]) => ref);
    const result = await stream(rangeQuery(state.range, wanted, after, left), loadNumber, onProgress);
    const added = loadNumber === state.load && (result.rows > 0 || result.ended);
    if (added) {
      state.range.app ||= wanted.app;
      state.range.allSteps ||= wanted.allSteps;
      state.range.steps = [...new Set([...(state.range.steps || []), ...wanted.steps])];
      noteSources(wanted);
    }
    const mode = whole || result.reason === 'memory' ? 'whole' : added ? 'part' : 'none';
    const settled = await settle(result, loadNumber, mode);
    if (settled.reason !== 'replaced') state.partial = partialAfter(state.partial, wanted.steps, mode, settled.reason, state.complete);
    return answer({...settled, rows: result.rows, events: result.events}, added);
  }

  // ---- The view of the list and SQL -----------------------------------------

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
    raw: rawPart, // ({ref, view, offset, length}, signal) → {text, next, total}
    export: download,
    // How much memory SQLite holds: WebAssembly's and the pages of the database.
    memory: none(Object.assign(() => enqueue('memory', {}), {empty: 0}))
  });
})();
