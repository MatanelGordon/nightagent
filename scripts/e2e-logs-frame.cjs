'use strict';

// The frame of the Activity page and its database (tests.md, section 5, row frame),
// against the real service. The range comes from a Playwright route with rows
// that the test makes, so this part does not wait for the reader. See
// scripts/e2e-logs.cjs.

const assert = require('node:assert/strict');
const {writeFile} = require('node:fs/promises');
const path = require('node:path');
const {limit} = require('./e2e-time.cjs');
const {moreAction} = require('./e2e-step-actions.cjs');

const STEP = '1a-check.md';
const BIG = 200000; // rows of one full load
const ENDLESS = 'with recursive r(n) as (select 1 union all select n + 1 from r) select count(*) from r';
const QUERY_MS = 15000; // the time limit of the operator's queries
const MEMORY_BYTES = 300e6;
const TIMEOUT_MS = limit(60000);
const sleep = ms => new Promise(resolve => setTimeout(resolve, ms));

// ---- Rows made by the test ----------------------------------------------------

// count rows of about 350 characters from start on, in time order. Every fourth
// row is of the step's session; the others are NightAgent's own records.
function rows(run, count, {start, offset = 0}) {
  const lines = [];
  for (let i = offset; i < offset + count; i++) {
    const ts = start + i * 137;
    const session = i % 4 === 3;
    lines.push(JSON.stringify(session ?
      {ref: 's:' + run + '/' + STEP + ':' + i * 400 + ':0', ts, level: i % 50 ? 'info' : 'warn', event: i % 50 ? 'session.tool_called' : 'session.tool_failed',
        run, step: STEP, message: 'Bash: npm test --filter package-' + (i % 991) + ' with a sentence that goes on for a while after it, number ' + i,
        data: {attempt: 1, tool: 'Bash', call: 'toolu_' + i, input: 'npm test --filter package-' + (i % 991)}, bytes: 900} :
      {ref: 'a:20261218T170000.000Z:' + i * 400, ts, level: i % 97 ? 'info' : 'error', event: ['step.started', 'step.done', 'model.called'][i % 3],
        run, step: STEP, message: 'A record of NightAgent with a plain sentence that a person understands, and its number ' + i + ' at the end',
        src: 'runner.go:355', data: {duration_s: i % 5000, attempts: 1 + i % 4, purpose: 'report'}, bytes: 420}));
  }
  return lines;
}

function stateLine(run, {started, finished}) {
  return JSON.stringify({state: {
    runs: [{run, started, finished, steps: 1, done: 1, failed: 0, other: 0}],
    steps: [{run, step: STEP, chain: 'a', status: 'done', attempts: 1, waits: 0, started, finished, harness: 'claude', session: 'kept'}]
  }});
}

const endLine = (lines, extra = {}) => {
  const last = {};
  for (const line of lines) {
    const ref = JSON.parse(line).ref;
    last[ref.startsWith('a:') ? 'app' : 'session'] = ref;
  }
  return JSON.stringify({end: true, rows: lines.length, damaged: 0, last: Object.values(last), ...extra});
};

const body = (run, times, lines, end = endLine(lines)) => [stateLine(run, times), ...lines, ...(end ? [end] : [])].join('\n') + '\n';

// ---- The service ---------------------------------------------------------------

async function api(t, address, options = {}) {
  const response = await fetch(t.url + 'api/' + address, {...options, headers: {'Content-Type': 'application/json', ...options.headers}});
  const answer = await response.json();
  if (!response.ok) throw new Error(address + ': ' + response.status + ' ' + JSON.stringify(answer));
  return answer;
}

// One finished run with one step, for the addresses and the buttons.
async function finishedRun(t) {
  await writeFile(path.join(t.share, 'inbox', STEP), 'Check the frame of the Activity page.');
  const run = await api(t, 'runs', {method: 'POST', body: '{}'});
  const deadline = Date.now() + TIMEOUT_MS;
  while (Date.now() < deadline) {
    const found = (await api(t, 'status')).runs.find(item => item.id === run.id);
    if (found && !found.finished.startsWith('0001-') && found.steps[0].status === 'done') return found;
    await sleep(200);
  }
  throw new Error('The run did not finish:\n' + t.output());
}

// A page whose requests for a range are answered by serve(url) → body, and counted.
async function logsPage(t, width, options = {}) {
  const page = await t.page({width, ...options});
  const seen = {ranges: [], all: [], failed: []};
  page.on('request', request => seen.all.push(request.url()));
  page.on('requestfailed', request => seen.failed.push(request.url() + ': ' + (request.failure()?.errorText || 'failed')));
  let serve = null;
  page.setServe = handler => { serve = handler; };
  await page.route(url => url.pathname.endsWith('/api/logs/range'), async route => {
    const url = new URL(route.request().url());
    seen.ranges.push(url);
    if (!serve) return route.continue();
    const answer = await serve(url);
    try {
      await route.fulfill({status: 200, contentType: 'application/x-ndjson; charset=utf-8', body: answer});
    } catch { /* the page went on without it */ }
  });
  page.seen = seen;
  return page;
}

const state = page => page.evaluate(() => JSON.parse(JSON.stringify(logsDB.state)));
const one = (page, sql, owner = 'sql') => page.evaluate(([text, by]) => logsDB.query(text, {owner: by}).then(answer => answer.rows[0][0]), [sql, owner]);
// Waits until a load after the given one has ended and its scope filter is ready.
const settled = (page, after = 0) => page.waitForFunction(before => window.logsDB && logsDB.state.load > before && !logsDB.state.loading && document.querySelector('[data-log-page][data-scope-loaded="true"]'), after, {timeout: TIMEOUT_MS});
const loads = page => page.evaluate(() => logsDB.state.load);
const sample = page => one(page, 'select group_concat(id || ref) from (select id, ref from logs where id % 5000 = 0 order by id)');

// ---- The flows -------------------------------------------------------------------

// 1. The addresses of the page, the Logs buttons of the run and the step, and Back.
async function addresses(t, width, run) {
  const page = await logsPage(t, width);
  const times = {started: Date.parse(run.started), finished: Date.parse(run.finished)};
  page.setServe(() => body(run.id, times, rows(run.id, 40, {start: times.started})));
  await page.goto(t.url + '#run/' + run.id);
  await page.getByRole('heading', {name: run.id}).waitFor();
  await page.getByRole('tab', {name: /^Events/}).click();
  await page.locator('main').getByRole('link', {name: 'Open in Activity', exact: true}).click();
  await page.waitForFunction(id => location.hash === '#activity/run/' + id, run.id);
  await page.getByRole('heading', {name: 'Activity', exact: true}).waitFor();
  await settled(page);
  assert.ok(page.seen.ranges.length, 'the run address made no range request; requests: ' + page.seen.all.join(', ') + '; failed: ' + page.seen.failed.join(', ') + '; banner: ' + await page.locator('[data-area=banner]').innerText());
  let asked = page.seen.ranges.at(-1).searchParams;
  assert.deepEqual([asked.get('app'), asked.get('steps')], ['1', null]);
  assert.equal(Date.parse(asked.get('from')), times.started - 60000, 'the range of a run begins a minute before it');
  assert.equal(Date.parse(asked.get('to')), times.finished + 60000, 'the range of a run ends a minute after it');
  await page.waitForFunction(() => /^40 rows · loaded 21 KB$/.test(document.querySelector('#logs-summary').textContent));
  assert.equal(await page.getByRole('link', {name: 'Activity', exact: true}).getAttribute('aria-current'), 'page');
  assert.equal(await page.locator('header').first().getByText('Activity', {exact: true}).innerText(), 'Activity');
  await page.waitForFunction(() => logsDB.state.shown === 40, undefined, {timeout: limit(5000)}); // filtered to the run
  await t.sideways(page);
  await page.goBack();
  await page.getByRole('heading', {name: run.id}).waitFor();
  // The step: its session too, and the rows stay for Back and Forward.
  await page.goto(t.url + '#step/' + run.id + '/' + STEP);
  await page.getByRole('heading', {name: STEP, exact: true}).waitFor();
  await page.evaluate(() => window.scrollTo(0, 0));
  const before = await loads(page);
  await (await moreAction(page, 'Open in Activity')).click();
  await page.waitForFunction(address => location.hash === address, '#activity/step/' + run.id + '/' + STEP);
  await settled(page, before);
  asked = page.seen.ranges.at(-1).searchParams;
  assert.deepEqual([asked.get('app'), asked.getAll('step')], ['1', [run.id + '/' + STEP]]);
  assert.equal(Date.parse(asked.get('from')), Date.parse(run.steps[0].started) - 60000, 'the range of a step begins a minute before it');
  const requests = page.seen.ranges.length;
  await page.goBack();
  await page.getByRole('heading', {name: STEP, exact: true}).waitFor();
  await page.goForward();
  await page.getByRole('heading', {name: 'Activity', exact: true}).waitFor();
  await page.waitForFunction(() => document.querySelector('[data-log-page][data-route="logs-step"]')?.dataset.scopeLoaded === 'true');
  await page.getByRole('link', {name: 'Activity', exact: true}).click();
  await page.waitForFunction(() => document.querySelector('[data-log-page][data-route="logs"]')?.dataset.scopeLoaded === 'true');
  assert.equal(await page.evaluate(() => location.hash), '#activity', 'the step range published an incomplete address');
  await page.getByRole('link', {name: 'Runs', exact: true}).click();
  await page.getByRole('heading', {name: 'Runs', exact: true}).first().waitFor();
  await page.goBack();
  await page.waitForFunction(() => document.querySelector('[data-log-page][data-route="logs"]')?.dataset.scopeLoaded === 'true');
  assert.equal(await page.evaluate(() => location.hash), '#activity', 'Back did not restore the plain Logs address');
  assert.equal(page.seen.ranges.length, requests, 'coming back loaded the range again');
  assert.equal((await state(page)).rows, 40);
  // A bare #activity in a new tab loads the last 24 hours from both D13 sources.
  const fresh = await logsPage(t, width);
  fresh.setServe(() => body(run.id, times, []));
  await fresh.goto(t.url + '#activity');
  await settled(fresh);
  assert.ok(fresh.seen.ranges.length, 'the bare address made no range request; requests: ' + fresh.seen.all.join(', ') + '; failed: ' + fresh.seen.failed.join(', ') + '; banner: ' + await fresh.locator('[data-area=banner]').innerText());
  const day = fresh.seen.ranges.at(-1).searchParams;
  const dayEnd = day.get('to') ? Date.parse(day.get('to')) : Date.now();
  assert.ok(Math.abs(dayEnd - Date.parse(day.get('from')) - 24 * 3600 * 1000) < limit(5000), 'the default range is not the last 24 hours');
  assert.deepEqual([day.get('app'), day.getAll('step'), day.get('steps')], ['1', [], 'all']);
  await fresh.getByText(/^0 rows · loaded/).waitFor();
  await t.sideways(fresh);
  await t.shot(fresh, 'logs-frame-' + width);
  await fresh.close();
  await page.close();
}

// 2. 200,000 rows: numbers, order, runs and steps, the time in the browser's
// display zone, and the memory of SQLite (6).
async function many(t, width, run, big) {
  const page = await logsPage(t, width);
  page.setServe(() => big.text);
  await page.goto(t.url + '#activity');
  await settled(page);
  const loaded = await state(page);
  assert.equal(loaded.rows, BIG);
  assert.equal(loaded.complete, true);
  assert.equal(loaded.bytes, big.text.trim().split('\n').reduce((sum, line) => sum + (JSON.parse(line).bytes || 0), 0), 'the bytes of the rows are not counted as the server counts them');
  assert.deepEqual(await page.evaluate(() => logsDB.query('select count(*), min(id), max(id), count(distinct ref) from logs').then(answer => answer.rows[0])), [BIG, 1, BIG, BIG]);
  assert.equal(await one(page, 'select count(*) from logs a join logs b on b.id = a.id + 1 where b.ts < a.ts'), 0, 'ids are not in time order');
  assert.equal(await sample(page), big.sample);
  assert.equal(await one(page, "select count(*) from logs where area = 'session' and step = '" + STEP + "'"), BIG / 4);
  const firstTime = await page.evaluate(first => {
    const zone = Intl.DateTimeFormat().resolvedOptions().timeZone;
    return new Intl.DateTimeFormat('sv-SE', {timeZone: zone, year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit', hourCycle: 'h23'}).format(first)
      + '.' + String(first % 1000).padStart(3, '0');
  }, big.first);
  assert.equal(await one(page, 'select time from logs where id = 1'), firstTime);
  assert.deepEqual(await page.evaluate(() => logsDB.query('select run, started, finished, steps, done from runs').then(answer => answer.rows)), [[run.id, big.times.started, big.times.finished, 1, 1]]);
  assert.deepEqual(await page.evaluate(() => logsDB.query('select run, step, status, session from steps').then(answer => answer.rows)), [[run.id, STEP, 'done', 'kept']]);
  assert.ok(await one(page, "select count(*) from events where name = 'step.failed' and hint like '%cause=attempt%'") === 1, 'the registry is not in the table events');
  const memory = await page.evaluate(() => logsDB.memory());
  assert.ok(memory > 10e6 && memory < MEMORY_BYTES, 'SQLite holds ' + Math.round(memory / 1e6) + ' MB');
  await page.getByText(/^200,000 rows · loaded \d+\.\d MB$/).waitFor();
  await t.sideways(page);
  return page;
}

// 3. A query that never ends is stopped after 15 seconds. The same rows come back
// with the same ids without a request, and a call that waited and a load that ran go on.
async function endless(t, page, run, big) {
  page.setServe(() => big.part);
  await page.evaluate(range => logsPage.load(range), {from: big.times.started - 60000, to: big.times.finished + 60000, app: true, steps: [], allSteps: false});
  const before = await sample(page);
  const requests = page.seen.ranges.length;
  page.setServe(async () => { await sleep(1500); return big.session; });
  const result = await page.evaluate(async ([sql, step]) => {
    const started = performance.now();
    const stopped = logsDB.query(sql).then(() => ({kind: 'not stopped'}), error => ({kind: error.kind, message: error.message, ms: performance.now() - started}));
    const waiting = logsDB.query('select count(*) from logs', {owner: 'chat'}).then(answer => answer.rows[0][0], error => error.kind);
    const loading = logsDB.add({steps: [step]});
    return {stopped: await stopped, waited: await waiting, added: await loading};
  }, [ENDLESS, run.id + '/' + STEP]);
  assert.equal(result.stopped.kind, 'time', JSON.stringify(result.stopped));
  assert.ok(result.stopped.ms >= QUERY_MS && result.stopped.ms < QUERY_MS + limit(3000), 'stopped after ' + Math.round(result.stopped.ms) + ' ms');
  assert.match(result.stopped.message, /15 seconds/);
  assert.equal(result.waited, big.partRows, 'the call that waited did not run on the same rows');
  assert.equal(result.added.rows, big.sessionRows);
  assert.equal(page.seen.ranges.length, requests + 1, 'filling the new worker asked the server');
  assert.equal(page.seen.ranges.at(-1).searchParams.getAll('step')[0], run.id + '/' + STEP);
  assert.ok(page.seen.ranges.at(-1).searchParams.getAll('after').some(ref => ref.startsWith('s:')), 'the session did not go on behind its last row');
  assert.equal(await sample(page), before, 'the rows or their ids changed');
  assert.equal((await state(page)).rows, big.partRows + big.sessionRows);
}

// 4. Every way round the guard of A15, in a query, in Show in list and from the model.
async function guard(page) {
  const count = await one(page, 'select count(*) from logs');
  const refused = await page.evaluate(async () => {
    const attempts = ['delete from logs', 'with x as (select 1) delete from logs returning id', 'select 1; delete from logs', 'pragma query_only = off',
      '/* x */ pragma query_only = off', '-- x\npragma query_only = off', 'explain pragma query_only = off', 'explain /* x */ pragma query_only = off',
      'update logs set level = 1', 'drop table logs', 'select * from pragma_query_only(0)'];
    const passed = [];
    for (const sql of attempts) {
      for (const [how, call] of [['sql', () => logsDB.query(sql)], ['chat', () => logsDB.query(sql, {owner: 'chat'})], ['list', () => logsDB.view({sql})]]) {
        const kind = await call().then(() => 'passed', error => error.kind);
        if (!['refused', 'sql'].includes(kind)) passed.push(how + ': ' + sql + ' → ' + kind);
      }
    }
    await logsDB.view({});
    return passed;
  });
  assert.deepEqual(refused, []);
  assert.equal(await one(page, 'select query_only from pragma_query_only'), 1, 'the guard is off');
  assert.equal(await one(page, 'select count(*) from logs'), count);
  assert.match(await page.evaluate(() => logsDB.query('delete from logs').catch(error => error.message)), /^Only SELECT, WITH and EXPLAIN work here\.$/);
  assert.deepEqual(await page.evaluate(() => logsDB.check('select levl from logs')), {message: 'no such column: levl'});
}

// 5. A new range while a load and while a query runs replaces them.
async function replaced(t, page, run, big) {
  const range = {from: big.times.started - 60000, to: big.times.finished + 60000, app: true, steps: [], allSteps: false};
  page.setServe(async url => url.searchParams.get('to') === new Date(range.to).toISOString() ? (await sleep(1500), big.part) : big.small);
  const during = await page.evaluate(async ([first, second]) => {
    const old = logsPage.load(first);
    await new Promise(resolve => setTimeout(resolve, 300));
    const load = logsDB.state.load;
    const next = await logsPage.load(second);
    return {old: await old, next, loads: logsDB.state.load - load, rows: logsDB.state.rows};
  }, [range, {...range, to: range.to - 1000}]);
  assert.equal(during.old.reason, 'replaced');
  assert.equal(during.next.complete, true);
  assert.deepEqual([during.loads, during.rows], [1, big.smallRows]);
  const query = await page.evaluate(async ([sql, second]) => {
    const started = performance.now();
    const stopped = logsDB.query(sql).then(() => 'not stopped', error => error.kind);
    await new Promise(resolve => setTimeout(resolve, 500));
    const next = await logsPage.load(second);
    return {stopped: await stopped, ms: performance.now() - started, next};
  }, [ENDLESS, {...range, to: range.to - 2000}]);
  assert.equal(query.stopped, 'replaced');
  assert.ok(query.ms < limit(5000), 'the query ran on for ' + Math.round(query.ms) + ' ms');
  assert.equal(query.next.rows, big.smallRows);
  assert.equal(await one(page, 'select count(*) from logs'), big.smallRows);
}

// 7. The connection breaks: Continue brings the rest, behind the last row of each
// source, and no row comes twice.
async function broken(t, page, run, big) {
  const all = rows(run.id, 1000, {start: big.times.started});
  const range = {from: big.times.started - 60000, to: big.times.finished + 60000, app: true, steps: [run.id + '/' + STEP], allSteps: false};
  page.setServe(url => {
    const after = url.searchParams.getAll('after');
    if (!after.length) return [stateLine(run.id, big.times), ...all.slice(0, 600), all[600].slice(0, 100)].join('\n');
    const behind = all.filter(line => {
      const ref = JSON.parse(line).ref;
      const own = after.find(item => item.slice(0, 2) === ref.slice(0, 2));
      return own && Number(ref.split(':')[2]) > Number(own.split(':')[2]);
    });
    return body(run.id, big.times, behind);
  });
  const first = await page.evaluate(range => logsPage.load(range), range);
  assert.deepEqual([first.reason, first.complete, first.rows], ['cut', false, 600]);
  assert.equal(first.moreFrom, new Date(JSON.parse(all[599]).ts).toISOString());
  const rest = await page.evaluate(() => logsPage.more('continue'));
  assert.deepEqual([rest.complete, rest.rows, (await state(page)).rows], [true, 400, 1000]);
  const asked = page.seen.ranges.at(-1).searchParams.getAll('after').sort();
  const refs = all.slice(0, 600).map(line => JSON.parse(line).ref);
  assert.deepEqual(asked, [refs.filter(ref => ref.startsWith('a:')).at(-1), refs.filter(ref => ref.startsWith('s:')).at(-1)].sort());
  assert.deepEqual(await page.evaluate(() => logsDB.query('select count(*), count(distinct ref), min(id), max(id) from logs').then(answer => answer.rows[0])), [1000, 1000, 1, 1000]);
  assert.equal(await one(page, 'select count(*) from logs a join logs b on b.id = a.id + 1 where b.ts < a.ts'), 0);
}

// The rest of the browser contract that the parts build on: the view and its
// Show as SQL, a page, a place, a row, counts, a download, Stop of one owner, a
// session added, and how the frame talks to a part.
async function contract(t, page, run) {
  const answers = await page.evaluate(async run => {
    const ids = rows => rows.map(row => row[0]);
    const filter = {levels: ['info', 'error'], events: ['step.done', 'session.tool_called', 'step.started'], text: 'NUMBER 1', run};
    const {count} = await logsDB.view(filter);
    const shown = await logsDB.page(0, count + 5);
    const asSql = await logsDB.query(logsDB.sqlOf(filter));
    const odd = {text: "it's 100%_\u0000 -- done"};
    const oddCount = (await logsDB.view(odd)).count;
    const oddSql = (await logsDB.query(logsDB.sqlOf(odd))).rows.length;
    const errors = (await logsDB.query("select count(*) from logs where level = 'error'")).rows[0][0];
    const listed = (await logsDB.view({sql: "select level, id from logs where level = 'error' order by message desc"})).count;
    const hidden = (await logsDB.query("select id from logs where event = 'model.called' limit 1")).rows[0][0];
    await logsDB.view(filter);
    const csv = await (await logsDB.export("select '=1+1' formula, id, 'a \"b\"' quoted from logs where id <= 3 order by id", 'csv')).blob.text();
    const jsonl = await logsDB.export('select id from logs where id <= 3', 'jsonl');
    const started = performance.now();
    const stopped = logsDB.query('with recursive r(n) as (select 1 union all select n + 1 from r) select count(*) from r');
    await new Promise(resolve => setTimeout(resolve, 300));
    await logsDB.stopQuery('sql');
    const stop = await stopped.then(() => 'not stopped', error => error.kind);
    const stopMs = performance.now() - started;
    return {
      count, same: JSON.stringify(shown.map(row => row.id)) === JSON.stringify(ids(asSql.rows)), sorted: shown.every((row, i) => i === 0 || shown[i - 1].ts <= row.ts),
      matches: shown.every(row => ['info', 'error'].includes(row.level) && row.event !== 'model.called' && /number 1/.test(row.message)), data: typeof shown[0]?.data,
      oddCount, oddSql, errors, listed, place: await logsDB.place(shown[1]?.id ?? -9), hiddenPlace: await logsDB.place(hidden), hiddenRow: (await logsDB.row(hidden))?.id === hidden,
      counts: await logsDB.counts({}), csv, jsonl: {rows: jsonl.rows, complete: jsonl.complete, text: await jsonl.blob.text()},
      stop, stopMs, after: (await logsDB.query('select count(*) from logs')).rows[0][0], shownAfter: logsDB.state.shown
    };
  }, run.id);
  assert.ok(answers.count > 0 && answers.count < 1000, 'the filter shows ' + answers.count + ' rows');
  assert.deepEqual([answers.same, answers.sorted, answers.matches, answers.data], [true, true, true, 'object'], 'the view and its Show as SQL differ');
  assert.deepEqual([answers.oddCount, answers.oddSql], [0, 0]);
  assert.equal(answers.listed, answers.errors);
  assert.deepEqual([answers.place, answers.hiddenPlace, answers.hiddenRow], [1, -1, true]);
  assert.equal(answers.counts.total, 1000);
  assert.equal(Object.values(answers.counts.levels).reduce((a, b) => a + b, 0), 1000);
  assert.equal(answers.counts.steps[run.id + '/' + STEP], 1000);
  assert.equal(answers.csv, 'formula,id,quoted\r\n\'=1+1,1,"a ""b"""\r\n\'=1+1,2,"a ""b"""\r\n\'=1+1,3,"a ""b"""\r\n');
  assert.deepEqual(answers.jsonl, {rows: 3, complete: true, text: '{"id":1}\n{"id":2}\n{"id":3}\n'});
  assert.equal(answers.stop, 'stopped');
  assert.ok(answers.stopMs < limit(3000), 'Stop took ' + Math.round(answers.stopMs) + ' ms');
  assert.deepEqual([answers.after, answers.shownAfter], [1000, answers.count], 'the rows or the view are not back after Stop');
  // A session added by the frame, and what a part gets from the frame.
  const big = {times: {started: Date.parse(run.started), finished: Date.parse(run.started) + 3600 * 1000}};
  page.setServe(() => body(run.id, big.times, rows(run.id, 40, {start: big.times.started + 1000000, offset: 5000}).filter(line => line.includes('"s:'))));
  const frame = await page.evaluate(async ([run, step]) => {
    const calls = [];
    const events = new Set();
    const ask = logsPage.part('ask');
    logsPage.register('ask', {
      open: (...args) => { calls.push('open ' + args[0].dataset.area); ask.open?.(...args); },
      stop: (...args) => { calls.push('stop'); return ask.stop?.(...args); },
      show: input => { calls.push('show ' + JSON.stringify(input)); ask.show?.(input); },
      leave: (...args) => { calls.push('leave'); ask.leave?.(...args); }
    });
    const off = ['load', 'progress', 'rows', 'filter'].map(name => logsPage.on(name, () => events.add(name)));
    const added = await logsPage.addStep(run, step);
    await logsPage.load({...logsDB.state.range});
    await logsPage.setFilter({levels: ['error']});
    logsPage.ask('Why did it fail?');
    off.forEach(remove => remove());
    return {added, calls, events: [...events].sort(), tab: document.querySelector('[data-log-tab][aria-selected=true]').dataset.logTab};
  }, [run.id, STEP]);
  await page.locator('#logs-panel-ask').waitFor();
  frame.ask = await page.locator('#logs-panel-ask').isVisible();
  assert.deepEqual([frame.added.rows, frame.added.events, frame.added.session], [10, {'session.tool_called': 10}, 'kept']);
  assert.deepEqual(frame.calls, ['open ask', 'stop', 'show {"text":"Why did it fail?"}']);
  assert.deepEqual(frame.events, ['filter', 'load', 'progress', 'rows']);
  assert.deepEqual([frame.tab, frame.ask], ['list', true]);
}

// One flow by keyboard alone: from the run to its Logs, and through the tabs.
async function keyboard(t, width, run) {
  const page = await logsPage(t, width);
  page.setServe(() => body(run.id, {started: Date.parse(run.started), finished: Date.parse(run.finished)}, []));
  await page.goto(t.url + '#run/' + run.id);
  await page.getByRole('heading', {name: run.id}).waitFor();
  const focused = () => page.evaluate(() => ({text: document.activeElement.textContent, tab: document.activeElement.dataset.logTab || '', log: document.activeElement.dataset.log || ''}));
  const press = async (key, until) => {
    for (let i = 0; i < 60; i++) {
      if (await until()) return;
      await page.keyboard.press(key);
    }
    assert.fail('the keyboard did not get there at ' + width + ' pixels');
  };
  await press('Tab', async () => (await focused()).text.trim().startsWith('Steps'));
  await page.keyboard.press('ArrowRight');
  assert.ok((await focused()).text.trim().startsWith('Events'), 'the run tabs did not move to Events');
  await press('Tab', async () => (await focused()).text.trim() === 'Open in Activity' && await page.evaluate(() => !!document.activeElement.closest('main')));
  await page.keyboard.press('Enter');
  await page.waitForFunction(id => location.hash === '#activity/run/' + id, run.id);
  await settled(page);
  await press('Tab', async () => (await focused()).tab === 'list');
  const selected = () => page.locator('[data-log-tab][aria-selected=true]').innerText();
  await page.keyboard.press('ArrowRight');
  assert.equal(await selected(), 'SQL');
  assert.deepEqual([await page.locator('[data-area=sql]').isVisible(), await page.locator('[data-area=list]').isVisible()], [true, false]);
  await page.keyboard.press('ArrowRight');
  assert.equal(await selected(), 'SQL', 'the two view tabs do not stop at the end');
  await page.keyboard.press('Home');
  assert.equal(await selected(), 'List');
  // The sketch makes Ask a floating panel at every width.
  assert.equal(await page.locator('#logs-panel-ask').isVisible(), false, 'Ask covers the page before anyone asked for it');
  await press('Tab', async () => (await focused()).log === 'open-ask');
  await page.keyboard.press('Enter');
  assert.equal(await page.locator('#logs-panel-ask').isVisible(), true);
  const panel = await page.locator('#logs-panel-ask').boundingBox();
  assert.ok(panel.height <= page.viewportSize().height - 40, 'Ask is taller than the screen');
  await page.keyboard.press('Escape');
  assert.equal(await page.locator('#logs-panel-ask').isVisible(), false, 'Escape did not close Ask');
  assert.equal((await focused()).log, 'open-ask');
  await page.keyboard.press('Enter');
  await press('Tab', async () => (await focused()).log === 'close-ask');
  await page.keyboard.press('Enter');
  assert.equal(await page.locator('#logs-panel-ask').isVisible(), false);
  assert.equal((await focused()).log, 'open-ask');
  await t.sideways(page);
  await page.close();
}

// 8. Under a base path and with a login, every address is relative to the page.
async function based(t, width, run) {
  await t.restart({server: {base_path: '/night', username: 'operator', password: 'a long password'}});
  const page = await t.page({width, httpCredentials: {username: 'operator', password: 'a long password'}});
  const requests = [];
  page.on('request', request => requests.push(request.url()));
  await page.goto(t.url + '#activity/run/' + run.id);
  await page.getByRole('heading', {name: 'Activity', exact: true}).waitFor();
  await settled(page);
  await page.getByText(/^[\d,]+ rows? · loaded [\d.]+ (?:B|KB|MB|GB)$/).waitFor();
  assert.ok(await one(page, 'select count(*) from events') > 80, 'the registry did not arrive');
  await page.waitForFunction(() => logsPage.info?.timezone && logsPage.info.chat);
  for (const file of ['assets/logs-worker.js', 'assets/sql-wasm-', 'api/logs/range?', 'api/logs/events', 'api/logs']) {
    assert.ok(requests.some(url => url.startsWith(t.url + file)), file + ' was not asked for under ' + t.url);
  }
  assert.deepEqual(requests.filter(url => !url.startsWith(t.url)), [], 'an address left the base path');
  await t.sideways(page);
  await page.close();
  await t.restart({server: {base_path: '', username: '', password: ''}});
}

// 9. A browser without WebAssembly gets the text of section 5 and the downloads of the server.
async function oldBrowser(t, width, run) {
  const page = await t.page({width});
  await page.addInitScript(() => { delete window.WebAssembly; });
  await page.goto(t.url + '#activity');
  await page.getByRole('heading', {name: 'This browser cannot show Activity'}).waitFor();
  const links = page.locator('[data-log-downloads] a');
  await page.waitForFunction(() => document.querySelectorAll('[data-log-downloads] a').length === 3);
  const downloads = (await links.evaluateAll(items => items.map(item => item.getAttribute('href')))).map(href => new URL(href, t.url));
  assert.ok(downloads.every(url => url.href.startsWith(t.url + 'api/logs/download?')), 'an unsupported-browser download left the base path');
  const ranges = downloads.filter(url => url.searchParams.has('from'));
  assert.deepEqual(ranges.map(url => url.searchParams.get('format')).sort(), ['jsonl', 'text']);
  assert.equal(downloads.find(url => url.searchParams.has('run'))?.searchParams.get('run'), run.id);
  assert.equal(await page.locator('[data-area=list]').isVisible(), false);
  await t.sideways(page);
  await page.close();
}

// The rows of the big flows, made once.
function bigData(run) {
  const started = Date.parse(run.started);
  const times = {started, finished: started + 3 * 3600 * 1000};
  const big = rows(run.id, BIG, {start: started});
  const part = big.slice(0, 100000);
  const session = rows(run.id, 4000, {start: started + 3600 * 1000, offset: BIG}).filter(line => JSON.parse(line).ref.startsWith('s:'));
  const first = JSON.parse(big[0]).ts;
  return {
    times, text: body(run.id, times, big), part: body(run.id, times, part), partRows: part.length,
    session: body(run.id, times, session), sessionRows: session.length,
    small: body(run.id, times, big.slice(0, 25)), smallRows: 25,
    sample: big.map((line, i) => [i + 1, JSON.parse(line).ref]).filter(([id]) => id % 5000 === 0).map(([id, ref]) => id + ref).join(','),
    first
  };
}

module.exports = {
  settings: {schedule: {timezone: 'Asia/Jerusalem'}},
  async run(t) {
    const run = await finishedRun(t);
    const big = bigData(run);
    for (const width of [1440, 390]) {
      await addresses(t, width, run);
      const page = await many(t, width, run, big);
      await endless(t, page, run, big);
      await guard(page);
      await replaced(t, page, run, big);
      await broken(t, page, run, big);
      await contract(t, page, run);
      await page.close();
      await keyboard(t, width, run);
      await oldBrowser(t, width, run);
      await based(t, width, run);
    }
  }
};
