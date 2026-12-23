'use strict';

// The SQL tab of the Logs page (tests.md, section 5, row sql; specification F5 and
// section 8, The editor). The range comes from a Playwright route: the night of
// testdata/logs/range.jsonl, or rows that the test makes when it needs more than
// 10,000. See scripts/e2e-logs.cjs.

const assert = require('node:assert/strict');
const {createReadStream} = require('node:fs');
const {readFile} = require('node:fs/promises');
const path = require('node:path');

const MONACO = /\/vendor\/monaco-0\.58\.0\//;
const MONACO_FILES = ['vs/loader.js', 'vs/editor.js', 'vs/editor-CG9c2pE-.js', 'vs/toggleHighContrast-CmI6H2gJ.js', 'vs/editor/editor.main.css'];
const PHONE = 390;
const RESULT_ROWS = 10000; // shown of one result
const BIG = 25000; // rows of the load that has more than that
const EXPORT_CHARACTERS = 200 * 1024 * 1024; // of one download
const QUERY_MS = 15000; // the time limit of the operator's queries
const TIMEOUT_MS = 40000;
const REFUSED = 'Only SELECT, WITH and EXPLAIN work here.';
const ONE_STATEMENT = 'Only one statement works here.';
// Every way round the guard of A15, and what the page says to it.
const GUARD = [
  ['delete from logs', REFUSED],
  ['with x as (select 1) delete from logs', REFUSED],
  ['select 1; delete from logs', ONE_STATEMENT],
  ['pragma query_only = off', REFUSED],
  ['/* x */ pragma query_only = off', REFUSED],
  ['-- x\npragma query_only = off', REFUSED],
  ['explain pragma query_only = off', REFUSED],
  ['explain /* x */ pragma query_only = off', REFUSED]
];
// A regular expression that backtracks for ever on 40 x.
const SLOW = "select count(*) from logs where replace(hex(zeroblob(20)), '0', 'x') regexp '(x+x+)+y'";
// 220 rows of 1,000,000 characters: more than a download may hold.
const HUGE = "with recursive r(n) as (select 1 union all select n + 1 from r limit 220) select n as id, replace(hex(zeroblob(500000)), '0', 'x') as pad from r";
const sleep = ms => new Promise(resolve => setTimeout(resolve, ms));

// ---- The rows ------------------------------------------------------------------

// The night of the fixture and the numbers the examples must find in it.
async function nightData(root) {
  const body = await readFile(path.join(root, 'testdata', 'logs', 'range.jsonl'), 'utf8');
  const records = body.split('\n').filter(Boolean).map(line => JSON.parse(line)).filter(item => item.ref);
  const tokens = records.filter(item => item.event === 'report.ready')
    .reduce((sum, item) => sum + (item.data.prompt_tokens || 0) + (item.data.completion_tokens || 0), 0);
  const waited = new Map();
  for (const item of records.filter(record => record.event === 'step.waiting')) {
    const key = item.run + '/' + item.step;
    waited.set(key, (waited.get(key) || 0) + Date.parse(item.data.retry_at) - item.ts);
  }
  const longest = Math.max(...waited.values());
  return {body, rows: records.length, problems: records.filter(item => ['error', 'warn'].includes(item.level)).length,
    errors: records.filter(item => item.level === 'error').length, tokens, waitedMinutes: Math.round(longest / 6000) / 10};
}

// count rows in time order, with the ids 1 to count.
function bigData(count) {
  const start = Date.parse('2026-12-18T15:00:00Z');
  const events = ['step.started', 'step.done', 'model.called', 'request.handled'];
  const lines = [JSON.stringify({state: {runs: [], steps: []}})];
  for (let i = 1; i <= count; i++) {
    lines.push(JSON.stringify({ref: 'a:20261218T150000.000Z:' + i * 300, ts: start + i * 137, level: i % 97 ? 'info' : 'error', event: events[i % 4],
      run: '2026-12-18_1700', step: '01a-tests.md', message: 'Record ' + i + ' of the test, a plain sentence', src: 'runner.go:1', data: {n: i}, bytes: 300}));
  }
  lines.push(JSON.stringify({end: true, rows: count, damaged: 0, last: ['a:20261218T150000.000Z:' + count * 300]}));
  return {body: lines.join('\n') + '\n', rows: count, lastEvent: events[count % 4], lastMessage: 'Record ' + count + ' of the test, a plain sentence'};
}

// ---- The page ------------------------------------------------------------------

// A page on #logs whose range is body, with what it asked for. blockMonaco makes
// every file of Monaco fail.
async function sqlPage(t, width, body, {blockMonaco = false} = {}) {
  const page = await t.page({width});
  page.requested = [];
  page.warnings = [];
  page.on('request', request => page.requested.push(request.url()));
  page.on('console', message => { if (message.type() === 'warning') page.warnings.push(message.text()); });
  await page.route(url => url.pathname.endsWith('/api/logs/range'), async route => {
    try {
      await route.fulfill({status: 200, contentType: 'application/x-ndjson; charset=utf-8', body});
    } catch { /* the page went on without it */ }
  });
  if (blockMonaco) await page.route(url => MONACO.test(url.pathname), route => route.abort());
  await page.goto(t.url + '#logs');
  await loaded(page);
  return page;
}

const loaded = page => page.waitForFunction(() => logsDB.state.load > 0 && !logsDB.state.loading && logsPage.info?.events?.length > 0, undefined, {timeout: TIMEOUT_MS});
const part = page => page.locator('[data-area=sql]');
const monacoRequests = page => page.requested.filter(url => MONACO.test(new URL(url).pathname));
const selectedTab = page => page.locator('[data-log-tab][aria-selected=true]').getAttribute('data-log-tab');

// Brings the SQL tab to the front and waits for its editor: Monaco on a desktop,
// the plain field on a phone.
async function openSql(page, width, wanted = width === PHONE ? 'plain' : 'monaco') {
  await page.locator('[data-log-tab=sql]').click();
  await page.waitForFunction(kind => document.querySelector('.logs-sql')?.dataset.editor === kind, wanted, {timeout: TIMEOUT_MS});
}

// Puts text into the editor and selects from..to of it (both default to its end).
const setQuery = (page, text, from = text.length, to = from) => page.evaluate(([text, from, to]) => new Promise((resolve, reject) => {
  if (document.querySelector('.logs-sql').dataset.editor !== 'monaco') {
    const plain = document.querySelector('.logs-sql-plain');
    plain.value = text;
    plain.focus();
    plain.setSelectionRange(from, to);
    resolve();
    return;
  }
  require(['vs/editor'], monaco => {
    const editor = monaco.editor.getEditors()[0];
    editor.setValue(text);
    const model = editor.getModel();
    const start = model.getPositionAt(from);
    const end = model.getPositionAt(to);
    editor.setSelection(new monaco.Selection(start.lineNumber, start.column, end.lineNumber, end.column));
    editor.focus();
    resolve();
  }, reject);
}), [text, from, to]);

const getQuery = page => page.evaluate(() => new Promise((resolve, reject) => {
  if (document.querySelector('.logs-sql').dataset.editor !== 'monaco') resolve(document.querySelector('.logs-sql-plain').value);
  else require(['vs/editor'], monaco => resolve(monaco.editor.getEditors()[0].getValue()), reject);
}));

// The test empties the status and the message, so that a run that did not happen shows.
const clearOutput = page => page.evaluate(() => {
  document.querySelector('.logs-sql-status').textContent = '';
  document.querySelector('.logs-sql-message').textContent = '';
});

const finished = page => page.waitForFunction(() => {
  const root = document.querySelector('.logs-sql');
  return root.getAttribute('aria-busy') !== 'true' && (root.querySelector('.logs-sql-status').textContent || root.querySelector('.logs-sql-message').textContent);
}, undefined, {timeout: TIMEOUT_MS});

// What the tab shows: message, status, the line about more rows, columns, the
// cells of the first rows, and how many rows the table has.
const shown = (page, first = 50) => page.evaluate(first => {
  const root = document.querySelector('.logs-sql');
  const visible = element => element && !element.hidden && !element.closest('[hidden]');
  const message = root.querySelector('.logs-sql-message');
  const more = root.querySelector('.logs-sql-more');
  const table = root.querySelector('.logs-sql-result:not([hidden]) table');
  const rows = table ? [...table.tBodies[0].rows] : [];
  return {
    message: visible(message) ? message.textContent : '',
    status: root.querySelector('.logs-sql-status').textContent,
    more: visible(more) ? more.textContent : '',
    columns: table ? [...table.tHead.rows[0].cells].map(cell => cell.textContent) : [],
    rows: rows.slice(0, first).map(row => [...row.cells].map(cell => cell.textContent)),
    count: rows.length,
    linked: rows.filter(row => row.dataset.id).length,
    list: visible(root.querySelector('[data-log=sql-list]'))
  };
}, first);

// Runs a query with Run, or with Ctrl+Enter, and gives back what is shown.
async function runQuery(page, sql, {keys = false, from, to} = {}) {
  await setQuery(page, sql, from, to);
  await clearOutput(page);
  if (keys) await page.keyboard.press('Control+Enter');
  else await part(page).locator('[data-log=sql-run]').click();
  await finished(page);
  return shown(page);
}

// Opens a menu of the tab and gives back the labels of its items.
async function menu(page, name) {
  const button = part(page).locator('[data-log=sql-' + name + ']');
  if (await button.getAttribute('aria-expanded') !== 'true') await button.click();
  const items = part(page).locator('#logs-sql-' + name + ' button');
  await items.first().waitFor();
  return items.allInnerTexts();
}

// Chooses item n of a menu and waits for what it runs.
async function choose(page, name, n) {
  await menu(page, name);
  await clearOutput(page);
  await part(page).locator('#logs-sql-' + name + ' button').nth(n).click();
  await finished(page);
  return shown(page);
}

// Records what the list is asked to show, and still shows it.
const recordList = page => page.evaluate(() => {
  const real = logsPage.part('list') || {};
  window.listShown = [];
  logsPage.register('list', {stop: () => real.stop?.(), leave: () => real.leave?.(), show: input => {
    window.listShown.push(input);
    return real.show?.(input);
  }});
});
const listShown = page => page.evaluate(() => window.listShown);

// Saves the download that work starts and gives back its file.
async function downloaded(page, work) {
  const [download] = await Promise.all([page.waitForEvent('download', {timeout: TIMEOUT_MS}), work()]);
  return download.path();
}

// Counts the lines of a file and gives back its last one, without reading it whole.
function lastLine(file) {
  return new Promise((resolve, reject) => {
    let lines = 0;
    let tail = '';
    createReadStream(file, {encoding: 'utf8', highWaterMark: 1 << 20}).on('data', chunk => {
      for (let i = chunk.indexOf('\n'); i >= 0; i = chunk.indexOf('\n', i + 1)) lines++;
      tail = (tail + chunk).slice(-3e6);
    }).on('error', reject).on('end', () => {
      const parts = tail.replace(/\r?\n$/, '').split(/\r?\n/);
      resolve({lines, last: parts[parts.length - 1]});
    });
  });
}

// The labels that the open completion of Monaco offers.
async function suggestions(page) {
  const rows = part(page).locator('.suggest-widget.visible .monaco-list-row');
  await rows.first().waitFor();
  return rows.evaluateAll(items => items.map(item => (item.querySelector('.label-name') || item).textContent.trim()));
}

const markers = page => page.evaluate(() => new Promise((resolve, reject) => require(['vs/editor'], monaco => resolve(monaco.editor.getModelMarkers({owner: 'sqlite'})
  .map(({message, startLineNumber, startColumn, endLineNumber, endColumn}) => ({message, startLineNumber, startColumn, endLineNumber, endColumn}))), reject)));

async function markedAs(page, wanted) {
  const deadline = Date.now() + 5000;
  let found;
  while (Date.now() < deadline) {
    found = await markers(page);
    if (JSON.stringify(found) === JSON.stringify(wanted)) return;
    await sleep(100);
  }
  assert.deepEqual(found, wanted, 'the marks of the editor');
}

// ---- The flows -------------------------------------------------------------------

// Monaco loads only when the SQL tab opens for the first time, and never on a
// phone. The editor holds an example query, and the nine examples run.
async function examples(t, width, night) {
  const page = await sqlPage(t, width, night.body);
  assert.deepEqual(monacoRequests(page), [], 'Monaco was loaded before the SQL tab opened');
  assert.equal(await part(page).isVisible(), false);
  await openSql(page, width);
  const asked = monacoRequests(page).map(url => new URL(url).pathname);
  if (width === PHONE) {
    assert.deepEqual(asked, [], 'a phone loaded Monaco');
    assert.equal(await part(page).locator('.logs-sql-plain').isVisible(), true);
    assert.equal(await part(page).locator('.monaco-editor').count(), 0);
  } else {
    for (const file of MONACO_FILES) assert.ok(asked.some(address => address.endsWith('/vendor/monaco-0.58.0/' + file)), file + ' was not loaded');
    assert.ok(asked.every(address => address.startsWith(new URL(t.url).pathname + 'vendor/')), 'an address of Monaco is not relative to the page');
    assert.equal(await part(page).locator('.logs-sql-plain').isVisible(), false);
  }
  const first = await getQuery(page);
  assert.match(first, /from logs/, 'the editor has no example query');
  let result = await runQuery(page, first, {keys: true});
  assert.deepEqual([result.message, result.count], ['', night.problems]);
  assert.match(result.status, /^\d[\d,]* rows? · \d+ ms$/);
  // Back to the list and again: Monaco is not asked for again.
  const before = monacoRequests(page).length;
  await page.locator('[data-log-tab=list]').click();
  await openSql(page, width);
  assert.equal(monacoRequests(page).length, before);
  const titles = await menu(page, 'examples');
  assert.equal(titles.length, 9, 'there are not nine examples');
  const answers = [];
  for (let n = 0; n < titles.length; n++) {
    result = await choose(page, 'examples', n);
    assert.equal(result.message, '', 'example ' + (n + 1) + ' (' + titles[n] + ') failed');
    assert.match(result.status, /^\d[\d,]* rows? · \d+ ms$/, 'example ' + (n + 1));
    assert.equal(await part(page).locator('#logs-sql-examples').isVisible(), false, 'the menu stays open');
    answers.push(result);
  }
  const column = (answer, name) => answer.rows.map(row => row[answer.columns.indexOf(name)]);
  const waits = answers.find(answer => answer.columns.includes('minutes') && answer.columns.includes('waits'));
  assert.ok(waits, 'no example adds up the time lost waiting');
  assert.equal(Number(column(waits, 'minutes')[0]), night.waitedMinutes);
  const tokens = answers.find(answer => answer.columns.includes('tokens'));
  assert.ok(tokens, 'no example adds up the tokens of the reports');
  assert.equal(column(tokens, 'tokens').reduce((sum, value) => sum + Number(value), 0), night.tokens);
  assert.ok(answers.some(answer => answer.columns.includes('id') && answer.list), 'no example offers Show in list');
  const sessions = answers.find(answer => answer.columns.includes('session') && answer.columns.includes('errors'));
  assert.ok(sessions && sessions.rows.length > 0, 'no example groups the rows by agent session');
  assert.ok(column(sessions, 'session').every(value => value), 'the example of sessions shows a row without one');
  // D13: every row has its session; NightAgent's own records have none.
  const grouped = await runQuery(page, "select coalesce(session, '-') as session, count(*) as n from logs group by session order by session", {keys: true});
  assert.equal(grouped.message, '');
  const byId = new Map(grouped.rows.map(row => [row[0], Number(row[1])]));
  assert.ok(byId.get('-') > 0, 'the records of NightAgent have no session');
  assert.ok(byId.size > 1, 'no row has a session');
  const wrong = await runQuery(page, "select count(*) as n from logs where session is not null and ref not like 's:%'", {keys: true});
  assert.equal(Number(wrong.rows[0][0]), 0, 'a record of NightAgent has a session');
  await choose(page, 'examples', titles.length - 1); // the tab shows the last example again, as the checks below expect
  await t.sideways(page);
  await t.shot(page, 'logs-sql-' + width);
  // Another page and back in the same tab: the same query and result, and Monaco is not loaded again.
  const query = await getQuery(page);
  const requests = monacoRequests(page).length;
  await page.locator('.sidebar a[href="#runs"]').click();
  await page.waitForFunction(() => location.hash === '#runs');
  await page.locator('.sidebar a[data-page=logs]').click();
  await part(page).waitFor();
  assert.equal(await getQuery(page), query);
  assert.deepEqual((await shown(page)).rows, answers[answers.length - 1].rows);
  assert.equal(monacoRequests(page).length, requests);
  await page.close();
}

// Run, Ctrl+Enter and only the selected text; wrong SQL keeps the result; every
// way round the guard; a regexp that is wrong, and one that is slow.
async function running(t, width, night) {
  const page = await sqlPage(t, width, night.body);
  await openSql(page, width);
  let result = await runQuery(page, 'select count(*) as n from logs', {keys: true});
  assert.deepEqual([result.message, result.columns, result.rows], ['', ['n'], [[String(night.rows)]]]);
  const text = "select 'all of it' as picked from logs\nselect 'only this' as picked";
  result = await runQuery(page, text, {keys: true, from: text.indexOf("select 'only"), to: text.length});
  assert.deepEqual([result.message, result.rows], ['', [['only this']]], 'Ctrl+Enter did not run only the selected text');
  const good = await runQuery(page, "select id, event from logs where level = 'error' order by id");
  assert.equal(good.count, night.errors);
  result = await runQuery(page, 'select levl from logs');
  assert.equal(result.message, 'no such column: levl');
  assert.deepEqual([result.columns, result.rows], [good.columns, good.rows], 'the earlier result went');
  for (const [sql, said] of GUARD) {
    result = await runQuery(page, sql);
    assert.equal(result.message, said, sql);
  }
  result = await runQuery(page, 'select (select count(*) from logs) as n, (select query_only from pragma_query_only) as guard');
  assert.deepEqual(result.rows, [[String(night.rows), '1']], 'a way round the guard changed something');
  result = await runQuery(page, "select count(*) from logs where message regexp '('");
  assert.match(result.message, /Invalid regular expression/);
  assert.deepEqual(result.rows, [[String(night.rows), '1']], 'the earlier result went');
  // A slow regexp is stopped by the clock, and the rows come back.
  const started = Date.now();
  result = await runQuery(page, SLOW);
  const took = Date.now() - started;
  assert.match(result.message, /ran longer than 15 seconds/);
  assert.ok(took >= QUERY_MS && took < QUERY_MS + 5000, 'stopped after ' + took + ' ms');
  result = await runQuery(page, 'select count(*) from logs');
  assert.deepEqual([result.message, result.rows], ['', [[String(night.rows)]]]);
  // Stop does the same earlier.
  await setQuery(page, SLOW);
  await clearOutput(page);
  await part(page).locator('[data-log=sql-run]').click();
  const stop = part(page).locator('[data-log=sql-stop]');
  await page.waitForFunction(() => !document.querySelector('[data-log=sql-stop]').disabled);
  await sleep(300);
  const stopping = Date.now();
  await stop.click();
  await finished(page);
  assert.ok(Date.now() - stopping < 3000, 'Stop took ' + (Date.now() - stopping) + ' ms');
  assert.match((await shown(page)).message, /stopped/);
  assert.equal(await stop.isDisabled(), true);
  result = await runQuery(page, 'select count(*) from logs');
  assert.deepEqual(result.rows, [[String(night.rows)]]);
  // Show as SQL and the chat hand a query over, and may run it.
  await page.locator('[data-log-tab=list]').click();
  await clearOutput(page);
  await page.evaluate(() => logsPage.openSql("select 'handed over' as shown", {run: true}));
  await finished(page);
  assert.equal(await selectedTab(page), 'sql');
  assert.equal(await getQuery(page), "select 'handed over' as shown");
  assert.deepEqual((await shown(page)).rows, [['handed over']]);
  // A new range stops the query that runs and empties the result; the query stays.
  await setQuery(page, SLOW);
  await part(page).locator('[data-log=sql-run]').click();
  await sleep(300);
  const loading = Date.now();
  await page.evaluate(() => logsPage.load({...logsDB.state.range}));
  await page.waitForFunction(() => document.querySelector('.logs-sql').getAttribute('aria-busy') !== 'true');
  assert.ok(Date.now() - loading < 5000, 'the new range waited ' + (Date.now() - loading) + ' ms for the query');
  result = await shown(page);
  assert.deepEqual([result.message, result.status, result.columns], ['', '', []]);
  assert.equal(await getQuery(page), SLOW);
  await t.sideways(page);
  await page.close();
}

// An id column opens the row; Show in list with more than 10,000 rows; three
// downloads and their last line.
async function results(t, width, big) {
  const page = await sqlPage(t, width, big.body);
  await openSql(page, width);
  await recordList(page);
  let result = await runQuery(page, 'select id, level, event, message from logs where id % 2 = 0 order by id');
  assert.equal(result.count, RESULT_ROWS);
  assert.equal(result.linked, RESULT_ROWS);
  assert.match(result.status, /^The first 10,000 rows · \d+ ms$/);
  assert.match(result.more, /more than 10,000 rows/);
  assert.equal(result.list, true);
  await part(page).locator('tbody tr').nth(2).click();
  assert.deepEqual(await listShown(page), [{id: 6}]);
  assert.equal(await selectedTab(page), 'list');
  assert.equal(await part(page).isVisible(), false);
  // On a phone the details of the opened row cover the screen (spec section 5).
  if (width === PHONE) await page.getByRole('button', {name: '← Back'}).click();
  // Show in list takes every row of the query, not only the 10,000 shown.
  await page.locator('[data-log-tab=sql]').click();
  const filtered = page.evaluate(() => new Promise(resolve => { const off = logsPage.on('filter', value => { off(); resolve({count: value.count, sql: value.filter.sql}); }); }));
  await part(page).locator('[data-log=sql-list]').click();
  assert.deepEqual(await filtered, {count: big.rows / 2, sql: 'select id, level, event, message from logs where id % 2 = 0 order by id'});
  await page.waitForFunction(count => logsDB.state.shown === count && document.querySelector('[data-log-tab=list]').getAttribute('aria-selected') === 'true', big.rows / 2);
  await page.evaluate(() => logsPage.setFilter({}));
  // CSV and JSON lines of a result with more rows than are shown.
  await page.locator('[data-log-tab=sql]').click();
  result = await runQuery(page, 'select id, event, message from logs order by id');
  assert.equal(result.count, RESULT_ROWS);
  const csv = await lastLine(await downloaded(page, async () => { await menu(page, 'download'); await part(page).locator('[data-log=sql-csv]').click(); }));
  assert.equal(csv.lines, big.rows + 1);
  assert.equal(csv.last, big.rows + ',' + big.lastEvent + ',"' + big.lastMessage + '"');
  await page.waitForFunction(() => /^Downloaded 25,000 rows as CSV\.$/.test(document.querySelector('.logs-sql-status').textContent));
  const jsonl = await lastLine(await downloaded(page, async () => { await menu(page, 'download'); await part(page).locator('[data-log=sql-jsonl]').click(); }));
  assert.equal(jsonl.lines, big.rows);
  assert.deepEqual(JSON.parse(jsonl.last), {id: big.rows, event: big.lastEvent, message: big.lastMessage});
  await page.waitForFunction(() => /^Downloaded 25,000 rows as JSON lines\.$/.test(document.querySelector('.logs-sql-status').textContent));
  // A download that stops at 200 MB ends with a whole row, and the page says how many it has.
  result = await runQuery(page, HUGE);
  assert.deepEqual([result.message, result.count, result.linked], ['', 220, 220]);
  assert.equal(result.rows[0][1].length, 2001, 'a cell is not cut to 2,000 characters');
  let size = 0;
  let fits = 0;
  for (let n = 1; n <= 220; n++) {
    size += JSON.stringify({id: n, pad: 'x'.repeat(1e6)}).length + 1;
    if (size > EXPORT_CHARACTERS) break;
    fits = n;
  }
  const cut = await lastLine(await downloaded(page, async () => { await menu(page, 'download'); await part(page).locator('[data-log=sql-jsonl]').click(); }));
  assert.equal(cut.lines, fits);
  assert.equal(JSON.parse(cut.last).id, fits);
  await page.waitForFunction(rows => document.querySelector('.logs-sql-status').textContent === 'The download stopped at 200 MB. It has ' + rows + ' rows.', fits);
  await t.sideways(page);
  await page.close();
}

// The last 20 queries are kept after a reload.
async function recent(t, width, night) {
  const page = await sqlPage(t, width, night.body);
  await openSql(page, width);
  for (let n = 1; n <= 21; n++) await runQuery(page, 'select ' + n + ' as recent');
  await runQuery(page, 'select levl from logs'); // a query that fails is not kept
  await page.reload();
  await loaded(page);
  await openSql(page, width);
  const kept = await menu(page, 'recent');
  assert.deepEqual(kept, Array.from({length: 20}, (_, i) => 'select ' + (21 - i) + ' as recent'));
  const result = await choose(page, 'recent', 2);
  assert.deepEqual([result.message, result.rows], ['', [['19']]]);
  assert.equal(await getQuery(page), 'select 19 as recent');
  await t.sideways(page);
  await page.close();
}

// One flow by keyboard alone: the tab, the editor, Ctrl+Enter, Tab out of the
// editor and back, and a row of the result into the list.
async function keyboard(t, width, night) {
  const page = await sqlPage(t, width, night.body);
  await recordList(page);
  const focus = () => page.evaluate(() => {
    const element = document.activeElement;
    return {tab: element.dataset.logTab || '', log: element.dataset.log || '', id: element.dataset.id || '',
      editor: !!element.closest('.monaco-editor') || element.matches('.logs-sql-plain'), sql: !!element.closest('.logs-sql')};
  });
  const press = async (key, until) => {
    for (let i = 0; i < 80; i++) {
      if (until(await focus())) return;
      await page.keyboard.press(key);
    }
    assert.fail('the keyboard did not get there at ' + width + ' pixels: ' + JSON.stringify(await focus()));
  };
  await press('Tab', at => at.tab === 'list');
  await page.keyboard.press('ArrowRight');
  assert.equal(await selectedTab(page), 'sql');
  await page.waitForFunction(kind => document.querySelector('.logs-sql')?.dataset.editor === kind, width === PHONE ? 'plain' : 'monaco', {timeout: TIMEOUT_MS});
  await press('Tab', at => at.editor);
  await page.keyboard.press('ControlOrMeta+A');
  await page.keyboard.type("select id, event from logs where level = 'error' order by id");
  await clearOutput(page);
  await page.keyboard.press('Control+Enter');
  await finished(page);
  const result = await shown(page);
  assert.deepEqual([result.message, result.count], ['', night.errors]);
  await sleep(300); // a completion that the last key started would show by now
  assert.equal(await part(page).locator('.suggest-widget.visible').count(), 0, 'Ctrl+Enter left the completion open');
  // Tab leaves the editor, Shift+Tab too.
  await page.keyboard.press('Tab');
  let at = await focus();
  assert.deepEqual([at.editor, at.sql], [false, true], 'Tab did not leave the editor: ' + JSON.stringify(at));
  await page.keyboard.press('Shift+Tab');
  assert.equal((await focus()).editor, true, 'Shift+Tab did not come back to the editor');
  await page.keyboard.press('Shift+Tab');
  at = await focus();
  assert.deepEqual([at.editor, at.sql], [false, true], 'Shift+Tab did not leave the editor');
  await press('Tab', place => place.id !== '');
  const first = Number((await focus()).id);
  await page.keyboard.press('ArrowDown');
  const second = Number((await focus()).id);
  assert.ok(second > first, 'Down did not move to the next row');
  await page.keyboard.press('Enter');
  assert.deepEqual(await listShown(page), [{id: second}]);
  assert.equal(await selectedTab(page), 'list');
  await t.sideways(page);
  await page.close();
}

// Monaco: completion of a table, a column, an event name inside quotes and a JSON
// field of the chosen event; the explanation of an event; a red mark with
// SQLite's message at the word it names, or else on the first line.
async function editing(t, night) {
  const page = await sqlPage(t, 1440, night.body);
  await openSql(page, 1440);
  await setQuery(page, 'select * from ');
  await page.keyboard.type('lo');
  assert.ok((await suggestions(page)).includes('logs'), 'no table offered');
  await page.keyboard.press('Escape');
  await setQuery(page, 'select ');
  await page.keyboard.type('leve');
  assert.ok((await suggestions(page)).includes('level'), 'no column offered');
  await page.keyboard.press('Escape');
  await setQuery(page, 'select * from logs where event = ');
  await page.keyboard.type("'step.fa");
  assert.equal((await suggestions(page))[0], 'step.failed', 'the event is not offered first');
  await page.keyboard.press('Enter');
  assert.equal(await getQuery(page), "select * from logs where event = 'step.failed'");
  const json = "select data ->> '' from logs where event = 'step.failed'";
  await setQuery(page, json, json.indexOf("''") + 1);
  await page.keyboard.press('Control+Space');
  const fields = await suggestions(page);
  for (const name of ['exit_code', 'cause', 'last_lines']) assert.ok(fields.includes(name), name + ' is not offered: ' + fields);
  for (const name of ['late_s', 'due_at', 'level']) assert.ok(!fields.includes(name), name + ' is offered for step.failed');
  await page.keyboard.type('exi');
  await part(page).locator('.suggest-widget.visible .monaco-list-row').filter({hasText: 'exit_code'}).first().waitFor();
  await page.keyboard.press('Enter');
  assert.equal(await getQuery(page), "select data ->> 'exit_code' from logs where event = 'step.failed'");
  // The explanation of an event, when the pointer rests on it.
  await setQuery(page, "select * from logs where event = 'step.failed'");
  await page.mouse.move(0, 0);
  await part(page).locator('.view-line span span', {hasText: 'step.failed'}).first().hover();
  await part(page).locator('.monaco-hover', {hasText: 'The step ended with an error and is not tried again'}).first().waitFor();
  // Red marks with SQLite's own message.
  await setQuery(page, 'select levl from logs');
  await part(page).locator('.squiggly-error').first().waitFor();
  await markedAs(page, [{message: 'no such column: levl', startLineNumber: 1, startColumn: 8, endLineNumber: 1, endColumn: 12}]);
  await setQuery(page, 'select levl, levl\nfrom logs');
  await markedAs(page, [{message: 'no such column: levl', startLineNumber: 1, startColumn: 1, endLineNumber: 1, endColumn: 18}]);
  await setQuery(page, 'select level from logs');
  await markedAs(page, []);
  await setQuery(page, 'delete from logs');
  await markedAs(page, [{message: REFUSED, startLineNumber: 1, startColumn: 1, endLineNumber: 1, endColumn: 17}]);
  // Monaco's helper runs from its own file under the policy, not from a blob: address.
  assert.ok(page.requested.some(url => url.endsWith('/vendor/monaco-0.58.0/vs/assets/editor.worker-Dpo8bqBT.js')), 'Monaco did not start its helper');
  assert.deepEqual(page.warnings.filter(text => /worker|Content Security Policy|blob:/i.test(text)), []);
  await t.sideways(page);
  await page.close();
}

// Without Monaco's files the plain field stays, with the same buttons.
async function withoutMonaco(t, night) {
  t.allow(/Failed to load resource: net::ERR_FAILED/);
  const page = await sqlPage(t, 1440, night.body, {blockMonaco: true});
  await openSql(page, 1440, 'plain');
  assert.ok(monacoRequests(page).length > 0, 'Monaco was not tried');
  await part(page).locator('.logs-sql-note', {hasText: 'plain text field'}).waitFor();
  assert.equal(await part(page).locator('.logs-sql-plain').isVisible(), true);
  const result = await runQuery(page, 'select count(*) from logs', {keys: true});
  assert.deepEqual(result.rows, [[String(night.rows)]]);
  for (const name of ['sql-run', 'sql-stop', 'sql-examples', 'sql-recent']) assert.equal(await part(page).locator('[data-log=' + name + ']').count(), 1);
  await t.sideways(page);
  await page.close();
}

module.exports = {
  settings: {schedule: {timezone: 'Asia/Jerusalem'}},
  async run(t) {
    const night = await nightData(t.root);
    const big = bigData(BIG);
    for (const width of [1440, PHONE]) {
      await examples(t, width, night);
      await running(t, width, night);
      await results(t, width, big);
      await recent(t, width, night);
      await keyboard(t, width, night);
    }
    await editing(t, night);
    await withoutMonaco(t, night);
  }
};
