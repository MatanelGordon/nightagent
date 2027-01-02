'use strict';

// The database of the Activity page (logs-db.js, logs-worker.js; specification F3,
// F5 and section 8) where loads, Stop, refills and the limits meet: Load from,
// a waiting Follow against a new range, a new range against a slow Show in list,
// Stop while a new worker is filled, a worker whose WebAssembly cannot load, Show
// as SQL of a query with a trailing comment, max_bytes in the server's unit, an
// added session in the Sources control, and SQL text that WebAssembly gives back.
// The range comes from Playwright routes (scripts/logs-list-flows-common.cjs).
// NIGHTAGENT_E2E_DB_ONLY=race,refill runs only those flows. See scripts/e2e-logs.cjs.

const assert = require('node:assert/strict');
const {ZONE, MINUTE, HOUR, sleep, wall, short, record, sessionRow, stateLine, endLine, body, logsPage, countReads, state, loads, settled, lastRange} = require('./logs-list-flows-common.cjs');
const {limit} = require('./e2e-time.cjs');

const STOP_MS = limit(1000); // Stop and a new range end what runs within a second on a machine that does nothing else
const QUERY_MS = limit(60000);

const RUN = '2026-12-18_1700';
const STEP = '02a-refactor.md';
const MB = 1048576;
const MAX_BYTES = 100 * MB;
const only = new Set((process.env.NIGHTAGENT_E2E_DB_ONLY || '').split(',').filter(Boolean));
const rowsOf = (count, start, over = i => ({})) => Array.from({length: count}, (_, i) => JSON.stringify(record(RUN, i, start + i * 1000, over(i))));
const tsOf = line => JSON.parse(line).ts;
const iso = ms => new Date(ms).toISOString();
const minuteText = new Intl.DateTimeFormat('sv-SE', {timeZone: ZONE, year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', hourCycle: 'h23'});
const banner = page => page.locator('[data-area=banner]');

// The page with rows from a route, and the first load ended.
async function opened(t, serve) {
  const page = await logsPage(t, 1440);
  await page.addInitScript(countReads);
  page.serve('range', serve);
  await page.goto(t.url + '#activity');
  await settled(page);
  return page;
}

// The first two lines of the chat's overview for what is loaded now (section 9.5).
const overviewHead = page => page.evaluate(() => logsPage.part('ask').test.overviewText(logsDB.state, logsDB.state.range.zone,
  {levels: [], kinds: [], sessions: [], steps: [], runs: [], failed: []}).split('\n').slice(0, 2));

// A query that takes about ms on the rows now, and k times as long on k times the rows.
async function slowQuery(page, ms) {
  const perMillion = await page.evaluate(async timeout => {
    const started = performance.now();
    await logsDB.query('with recursive r(n) as (select 1 union all select n + 1 from r where n < 1000000) select count(*) from r', {owner: 'page', timeout});
    return performance.now() - started;
  }, QUERY_MS);
  const rows = (await state(page)).rows;
  const k = Math.max(1, Math.round(ms / perMillion * 1e6 / rows));
  return 'select id from logs where (with recursive r(n) as (select 1 union all select n + 1 from r where n < (select count(*) from logs) * ' + k + ') select count(*) from r) > 0';
}

// page-4: Load from replaces the rows, and the range then starts where they start:
// its From, the yellow line, complete and the chat's overview say what is loaded.
async function loadFrom(t) {
  const lines = rowsOf(60, Date.now() - 50 * MINUTE);
  const page = await opened(t, url => {
    const after = url.searchParams.getAll('after');
    const at = after.length ? lines.findIndex(line => JSON.parse(line).ref === after[0]) + 1 : 0;
    const cut = at < 20 ? 20 : at < 40 ? 40 : 60;
    const part = lines.slice(at, cut);
    return body(stateLine(RUN, {started: tsOf(lines[0]), finished: tsOf(lines[59])}), part, endLine(part, cut < 60 ? {more_from: iso(tsOf(lines[cut]))} : {}));
  });
  const [second, third] = [tsOf(lines[20]), tsOf(lines[40])];
  const start = Number((await state(page)).range.from);
  const firstLine = 'Loaded ' + short(start) + ' to ' + short(second) + '. The rest of the range is not loaded.';
  await banner(page).getByText(firstLine, {exact: true}).waitFor();
  let before = await loads(page);
  await banner(page).getByRole('button', {name: 'Load from ' + short(second)}).click();
  await settled(page, before);
  assert.equal(lastRange(page).get('from'), iso(second), 'Load from did not ask from where the rows go on');
  let now = await state(page);
  assert.deepEqual([Number(now.range.from), now.complete, now.rows], [second, false, 20], 'after Load from the range does not start at its rows');
  assert.equal(await page.getByLabel('Start', {exact: true}).inputValue(), wall(second));
  const secondLine = 'Loaded up to ' + short(third) + '.';
  await banner(page).getByText(secondLine, {exact: true}).waitFor();
  const head = await overviewHead(page);
  assert.ok(head[0].startsWith('RANGE ' + minuteText.format(second) + ' to ') && head[1] === 'COMPLETE no, loaded only up to ' + minuteText.format(third), head.join('\n'));
  before = await loads(page);
  await banner(page).getByRole('button', {name: 'Load from ' + short(third)}).click();
  await settled(page, before);
  now = await state(page);
  assert.deepEqual([Number(now.range.from), now.complete, now.rows], [third, true, 20]);
  assert.equal(await page.getByLabel('Start', {exact: true}).inputValue(), wall(third));
  assert.equal(await banner(page).getByText(/The rest of the range is not loaded/).count(), 0);
  assert.equal((await overviewHead(page))[1], 'COMPLETE yes');
  await page.close();
}

// page-5: a Follow that waits for a load, then a new range: the old Follow does not
// read beside the new load, Stop stops the new load, and never two reads at once.
async function race(t) {
  const start = Date.now() - 50 * MINUTE;
  const page = await opened(t, async url => {
    const to = Date.parse(url.searchParams.get('to'));
    if (Number.isFinite(to) && to < Date.now() - HOUR && !url.searchParams.has('max_rows')) await sleep(3000); // a load, not Follow
    return body(stateLine(RUN, {started: start, finished: start + HOUR}), rowsOf(50, start));
  });
  const out = await page.evaluate(async hour => {
    const wait = ms => new Promise(resolve => setTimeout(resolve, ms));
    window.rangeReads.most = window.rangeReads.open;
    const base = {from: Date.now() - 4 * hour, app: true, steps: [], allSteps: false};
    const second = logsPage.load({...base, to: Date.now() - 2 * hour});
    await wait(300);
    const follow = logsDB.add({app: true}); // waits for the reading of the second load
    await wait(100);
    const third = logsPage.load({...base, to: Date.now() - 2 * hour + 1000});
    await wait(1000);
    const pressed = performance.now();
    await logsDB.stopLoad();
    const stopMs = performance.now() - pressed;
    const [a, b, c] = await Promise.all([second, follow, third]);
    return {second: a.reason, follow: b.reason, third: c.reason, rows: c.rows, stopMs, most: window.rangeReads.most};
  }, HOUR);
  assert.deepEqual([out.second, out.follow, out.third, out.rows], ['replaced', 'replaced', 'stopped', 0], JSON.stringify(out));
  assert.ok(out.stopMs < STOP_MS, 'Stop took ' + out.stopMs + ' ms');
  assert.equal(out.most, 1, 'two ranges were read at once');
  // Stop still reaches the read that comes next.
  const again = await page.evaluate(async hour => {
    const wait = ms => new Promise(resolve => setTimeout(resolve, ms));
    const next = logsPage.load({from: Date.now() - 4 * hour, to: Date.now() - 2 * hour, app: true, steps: [], allSteps: false});
    await wait(500);
    await logsDB.stopLoad();
    return (await next).reason;
  }, HOUR);
  assert.equal(again, 'stopped');
  await page.close();
}

// page-6: a new range does not take the old Show in list query along, even one that
// would run longer than 15 seconds on the new rows.
async function newRange(t) {
  const start = Date.now() - 50 * MINUTE;
  let count = 5;
  const page = await opened(t, () => body(stateLine(RUN, {started: start, finished: start + HOUR}), rowsOf(count, start)));
  const sql = await slowQuery(page, 250); // 25 s on 500 rows
  assert.equal((await page.evaluate(text => logsPage.setFilter({sql: text}), sql)).count, 5);
  count = 500;
  const result = await page.evaluate(() => logsPage.load({from: Date.now() - 3600000, to: Date.now(), app: true, steps: [], allSteps: false}));
  assert.deepEqual([result.reason, result.rows, result.complete], [null, 500, true], JSON.stringify(result));
  const started = Date.now();
  assert.equal(await page.evaluate(() => logsDB.query('select 1').then(answer => answer.rows[0][0])), 1);
  assert.ok(Date.now() - started < limit(3000), 'a query waited ' + (Date.now() - started) + ' ms');
  assert.equal((await state(page)).shown, 500);
  await page.close();
}

// page-17: Stop while a new worker is filled again, and a new range then, both end at once.
async function refill(t) {
  const start = Date.now() - 50 * MINUTE;
  const page = await opened(t, () => body(stateLine(RUN, {started: start, finished: start + HOUR}), rowsOf(5, start)));
  const sql = await slowQuery(page, 2 * STOP_MS); // a Stop that waited for it would be too late
  await page.evaluate(async ([text, timeout]) => {
    await logsDB.view({sql: text}); // the list does not count by it, so nothing else runs it
    await logsDB.query('select 1', {owner: 'page', timeout});
  }, [sql, QUERY_MS]);
  const out = await page.evaluate(async () => {
    const wait = ms => new Promise(resolve => setTimeout(resolve, ms));
    const endless = logsDB.query('with recursive r(n) as (select 1 union all select n + 1 from r) select count(*) from r', {owner: 'chat'}).catch(error => error.kind);
    await wait(300);
    await logsDB.stopQuery('chat'); // the worker ends; the next call fills a new one, with the slow view
    const chat = await endless;
    const asked = performance.now();
    const sql = logsDB.query('select 42', {owner: 'sql'}).then(answer => 'ran ' + answer.rows[0][0], error => error.kind);
    await wait(500);
    const pressed = performance.now();
    await logsDB.stopQuery('sql');
    const stopped = await sql;
    return {chat, stopped, afterStopMs: performance.now() - pressed, totalMs: performance.now() - asked};
  });
  assert.deepEqual([out.chat, out.stopped], ['stopped', 'stopped'], JSON.stringify(out));
  assert.ok(out.afterStopMs < STOP_MS, 'Stop during a refill took ' + Math.round(out.afterStopMs) + ' ms');
  const replaced = await page.evaluate(async () => {
    const wait = ms => new Promise(resolve => setTimeout(resolve, ms));
    const counts = logsDB.counts({}).then(() => 'ran', error => error.kind);
    await wait(500);
    const pressed = performance.now();
    const load = logsPage.load({from: Date.now() - 3600000, to: Date.now(), app: true, steps: [], allSteps: false});
    const kind = await counts;
    const waited = performance.now() - pressed;
    return {kind, waited, load: (await load).reason};
  });
  assert.equal(replaced.kind, 'replaced', JSON.stringify(replaced));
  assert.ok(replaced.waited < STOP_MS, 'a new range waited ' + Math.round(replaced.waited) + ' ms for a refill');
  assert.equal(replaced.load, null);
  await page.close();
}

// page-18: a new worker whose WebAssembly cannot load fails the call with a
// message, and so does a new range; once the file is there, calls work again.
async function wasm(t) {
  const start = Date.now() - 50 * MINUTE;
  const page = await opened(t, () => body(stateLine(RUN, {started: start, finished: start + HOUR}), rowsOf(5, start)));
  let blocked = true;
  await page.route(url => /\/sql-wasm(?:-[^/]+)?\.wasm$/.test(url.pathname), route => blocked ? route.abort() : route.continue());
  t.allow(/sql-wasm(?:-[^/]+)?\.wasm|ERR_FAILED|SQLite could not be loaded/);
  const out = await page.evaluate(async answerMs => {
    const wait = ms => new Promise(resolve => setTimeout(resolve, ms));
    const within = (promise, ms) => Promise.race([promise, wait(ms).then(() => ({kind: 'still waiting'}))]);
    const endless = logsDB.query('with recursive r(n) as (select 1 union all select n + 1 from r) select count(*) from r', {owner: 'chat'}).catch(() => null);
    await wait(300);
    await logsDB.stopQuery('chat');
    await endless;
    const query = await within(logsDB.query('select 1', {owner: 'sql'}).then(() => ({kind: 'ran'}), error => ({kind: error.kind, message: error.message})), answerMs);
    const load = await within(logsPage.load({from: Date.now() - 3600000, to: Date.now(), app: true, steps: [], allSteps: false}).then(result => ({kind: result.reason, message: result.message})), answerMs);
    return {query, load};
  }, limit(10000));
  assert.equal(out.query.kind, 'sql', JSON.stringify(out));
  assert.match(out.query.message, /SQLite could not be loaded/);
  assert.equal(out.load.kind, 'error', JSON.stringify(out));
  assert.match(out.load.message, /SQLite could not be loaded/);
  blocked = false;
  const before = await loads(page);
  await page.evaluate(() => logsPage.load({from: Date.now() - 3600000, to: Date.now(), app: true, steps: [], allSteps: false}));
  await settled(page, before);
  assert.equal((await state(page)).rows, 5);
  assert.equal(await page.evaluate(() => logsDB.query('select count(*) from logs').then(answer => answer.rows[0][0])), 5);
  await page.close();
}

// page-19: Show as SQL of a Show in list query that ends with ; and a comment gives
// the same rows, and a -- inside a string stays part of it.
async function trailing(t) {
  const start = Date.now() - 50 * MINUTE;
  const page = await opened(t, () => body(stateLine(RUN, {started: start, finished: start + HOUR}),
    rowsOf(6, start, i => i === 4 ? {message: 'a -- b; c'} : {})));
  for (const [sql, count] of [['select id from logs where id > 2; -- the newest', 4], ['select id from logs where id > 3 ;\n/* last */ ;', 3],
    ["select id from logs where message <> 'a -- b; c' -- not that one", 5], ['select id from logs /* unclosed', 6]]) {
    const out = await page.evaluate(async text => {
      const shown = (await logsPage.setFilter({levels: ['info'], sql: text})).count;
      const sql = logsDB.sqlOf({levels: ['info'], sql: text});
      const answer = await logsDB.query(sql).then(result => result.rows.length, error => error.message);
      return {shown, answer, sql};
    }, sql);
    assert.deepEqual([out.shown, out.answer], [count, count], sql + '\n' + JSON.stringify(out));
  }
  await page.close();
}

// page-14: max_bytes counts the bytes of the rows, as the server does, not what came over the wire.
async function bytes(t) {
  const start = Date.now() - 50 * MINUTE;
  const page = await opened(t, url => {
    const step = url.searchParams.getAll('step');
    const lines = step.length ? [JSON.stringify(sessionRow(RUN, STEP, 1, start + 9000, {bytes: 2 * MB}))] : rowsOf(5, start, () => ({bytes: MB}));
    return body(stateLine(RUN, {started: start, finished: start + HOUR}, [{step: STEP, status: 'failed', session: 'kept'}]), lines);
  });
  assert.equal((await state(page)).bytes, 5 * MB);
  await page.evaluate(([run, step]) => logsPage.addStep(run, step), [RUN, STEP]);
  assert.equal(Number(lastRange(page).get('max_bytes')), MAX_BYTES - 5 * MB);
  assert.equal((await state(page)).bytes, 7 * MB);
  await page.close();
}

// page-16: D13's Agent source covers every session and remains selected when
// System and UI are turned off; addStep does not create another source control.
async function sources(t) {
  const start = Date.now() - 50 * MINUTE;
  const page = await opened(t, url => {
    const lines = [...(url.searchParams.get('app') ? rowsOf(5, start) : []), ...(url.searchParams.get('steps') === 'all' || url.searchParams.getAll('step').length ? [JSON.stringify(sessionRow(RUN, STEP, 1, start + 9000))] : [])];
    return body(stateLine(RUN, {started: start, finished: start + HOUR}, [{step: STEP, status: 'failed', session: 'kept'}]), lines);
  });
  const system = page.locator('[data-source=system]');
  const ui = page.locator('[data-source=ui]');
  const agent = page.locator('[data-source=agent]');
  assert.deepEqual([await system.getAttribute('aria-pressed'), await ui.getAttribute('aria-pressed'), await agent.getAttribute('aria-pressed')], ['true', 'true', 'true']);
  await page.evaluate(([run, step]) => logsPage.addStep(run, step), [RUN, STEP]);
  let before = await loads(page);
  await system.click();
  await settled(page, before);
  assert.deepEqual([lastRange(page).get('app'), lastRange(page).get('ui'), lastRange(page).get('steps')], [null, '1', 'all']);
  before = await loads(page);
  await ui.click();
  await settled(page, before);
  assert.deepEqual([lastRange(page).get('app'), lastRange(page).get('ui'), lastRange(page).get('steps')], [null, null, 'all']);
  assert.equal(await agent.getAttribute('aria-disabled'), 'true');
  await page.close();
}

// page-27: the text of a query does not stay in WebAssembly's memory after the query.
async function memory(t) {
  const start = Date.now() - 50 * MINUTE;
  const page = await opened(t, () => body(stateLine(RUN, {started: start, finished: start + HOUR}), rowsOf(5, start)));
  const grown = await page.evaluate(async () => {
    const tail = ' -- ' + 'x'.repeat(1048576);
    await logsDB.check('select 1' + tail);
    const before = await logsDB.memory();
    for (let i = 0; i < 20; i++) {
      await logsDB.check('select ' + i + tail);
      await logsDB.query('select ' + i + tail, {owner: 'page'});
    }
    return (await logsDB.memory()) - before;
  });
  assert.ok(grown < 8 * 1048576, 'WebAssembly kept ' + Math.round(grown / 1048576) + ' MB of query text');
  await page.close();
}

// D13: the session of each row is a column of the table, with an index, and
// records of NightAgent have none.
async function sessions(t) {
  const start = Date.now() - 50 * MINUTE;
  const lines = [...rowsOf(5, start), ...[1, 2, 3, 4].map(i => JSON.stringify(sessionRow(RUN, STEP, i, start + 9000 + i * 1000, {session: i < 4 ? 'sess-a' : 'sess-b'})))];
  const page = await opened(t, () => body(stateLine(RUN, {started: start, finished: start + HOUR}), lines));
  const out = await page.evaluate(async () => ({
    groups: (await logsDB.query('select session, count(*) from logs group by session order by session')).rows,
    index: (await logsDB.query("select name from sqlite_master where type = 'index' and name = 'logs_session'")).rows,
    columns: (await logsDB.query("select name from pragma_table_info('logs') where name = 'session'")).rows,
    // the lookup that Ask makes to follow one session
    asked: (await logsDB.query("select count(*) from logs where session = 'sess-a' and step is not null", {owner: 'chat'})).rows
  }));
  assert.deepEqual(out.groups, [[null, 5], ['sess-a', 3], ['sess-b', 1]]);
  assert.deepEqual(out.index, [['logs_session']]);
  assert.deepEqual(out.columns, [['session']]);
  assert.deepEqual(out.asked, [[3]]);
  await page.close();
}

const FLOWS = {loadFrom, race, newRange, refill, wasm, trailing, bytes, sources, memory, sessions};

module.exports = {
  settings: {schedule: {timezone: ZONE}},
  async run(t) {
    const flows = Object.entries(FLOWS)
      .filter(([name]) => !only.size || only.has(name))
      .map(([name, flow]) => ({name, run: () => flow(t)}));
    await t.runFlows(flows);
  }
};
