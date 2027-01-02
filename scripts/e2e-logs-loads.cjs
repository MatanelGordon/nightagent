'use strict';

// Loads that are added to, stopped, full or raced, and coming back to the page
// (specification F1, F3, F4, G4): an added session keeps what the yellow line says
// of the load; a session that cannot be added, or only in part, says so and does
// not count as loaded; at the limit the line keeps a time and Load from needs one; Continue and
// an added session can be stopped; Follow waits for a load whose registry is still
// asked for; Show as SQL runs only when asked; and a new range on a run's address
// stays when the page is left and opened again with Back. The range comes from
// Playwright routes (scripts/logs-list-flows-common.cjs).
// NIGHTAGENT_E2E_LOADS_ONLY=addAfterCut,limitLine runs only those flows. See scripts/e2e-logs.cjs.

const assert = require('node:assert/strict');
const {limit} = require('./e2e-time.cjs');
const {ZONE, MINUTE, HOUR, sleep, short, record, sessionRow, stateLine, endLine, body, logsPage, streamed, countReads, countBytes, bytesRead, state, loads, settled,
  listed, reveal, detailsOf, followButton, finishedRun} = require('./logs-list-flows-common.cjs');

const RUN = '2026-12-18_1700';
const STEP = '02a-refactor.md';
const SOURCE = RUN + '/' + STEP;
const MB = 1048576;
const BUSY = 'More than four range, download or ZIP requests run at once.';
const FAILED = '02a-refactor failed after 4 attempts: tests failed';
const only = new Set((process.env.NIGHTAGENT_E2E_LOADS_ONLY || '').split(',').filter(Boolean));
const tsOf = line => JSON.parse(line).ts;
const iso = ms => new Date(ms).toISOString();
const banner = page => page.locator('[data-area=banner]');
const note = page => page.locator('[data-log=said]');
const asksStep = url => url.searchParams.getAll('step').length > 0;

// Ten records of a run and its failed step, and five rows of the step's session
// with one failed command.
function night(start) {
  const lines = [];
  for (let i = 0; i < 10; i++) lines.push(JSON.stringify(record(RUN, i, start + i * 1000, {step: STEP, message: 'Plain record number ' + i})));
  lines.push(JSON.stringify(record(RUN, 40, start + 20000, {level: 'error', event: 'step.failed', step: STEP, message: FAILED,
    data: {cause: 'attempt', exit_code: 1, attempts: 4, err: 'tests failed'}})));
  const session = [];
  for (let i = 0; i < 5; i++) {
    session.push(JSON.stringify(sessionRow(RUN, STEP, i, start + 15000 + i, i === 3 ? {level: 'warn', event: 'session.tool_failed', message: 'Bash failed (exit 1): npm test',
      data: {attempt: 1, tool: 'Bash', input: 'npm test', exit_code: 1}} : {})));
  }
  return {lines, session, head: stateLine(RUN, {started: start, finished: start + HOUR}, [{step: STEP, status: 'failed', session: 'kept'}])};
}

// The first two lines of the chat's overview for what is loaded now (section 9.5).
const overviewHead = page => page.evaluate(() => logsPage.part('ask').test.overviewText(logsDB.state, logsDB.state.range.zone,
  {levels: [], kinds: [], sessions: [], steps: [], runs: [], failed: []}).split('\n').slice(0, 2));

const addStep = page => page.evaluate(([run, step]) => logsPage.addStep(run, step).then(result => ({rows: result.rows, reason: result.reason, added: result.added})), [RUN, STEP]);

async function failedCommands(page) {
  await (await reveal(page, FAILED)).click();
  await detailsOf(page).getByRole('button', {name: 'Failed commands of this step'}).click();
}

// browser-1: a session added to a load that broke off, or stopped at the limit
// while the session still fits, leaves the load incomplete: the yellow line, its
// button, complete, moreFrom and the chat's overview say so.
async function addAfterCut(t) {
  for (const kind of ['cut', 'limit']) {
    const page = await logsPage(t, 1440);
    const d = night(Date.now() - 30 * MINUTE);
    const part = d.lines.slice(0, 6);
    page.serve('range', url => asksStep(url) ? body(d.head, d.session) :
      kind === 'cut' ? [d.head, ...part, d.lines[6].slice(0, 30)].join('\n') : body(d.head, part, endLine(part, {more_from: iso(tsOf(d.lines[6]))})));
    await page.goto(t.url + '#activity');
    await settled(page);
    const before = await state(page);
    const line = kind === 'cut' ? 'Loaded up to ' + short(tsOf(d.lines[5])) + '.' : 'Loaded ' + short(Number(before.range.from)) + ' to ' + short(tsOf(d.lines[6])) + '. The rest of the range is not loaded.';
    const next = kind === 'cut' ? 'Continue' : 'Load from ' + short(tsOf(d.lines[6]));
    await banner(page).getByText(line, {exact: true}).waitFor();
    const added = await addStep(page);
    assert.equal(added.rows, 5, kind + ': ' + JSON.stringify(added));
    const after = await state(page);
    assert.deepEqual([after.complete, after.moreFrom, after.rows, after.sources.includes(SOURCE)], [false, before.moreFrom, before.rows + 5, true], kind + ': the load is said to be complete after a session was added');
    assert.ok((await banner(page).innerText()).includes(line), kind + ': the yellow line is gone after a session was added: ' + await banner(page).innerText());
    assert.equal(await banner(page).getByRole('button', {name: next, exact: true}).count(), 1, kind + ': ' + next + ' is gone');
    assert.match((await overviewHead(page))[1], /^COMPLETE no, loaded only up to /, kind);
    await page.close();
  }
}

// browser-2: a session that cannot be added (429) says so, is not counted as
// loaded, leaves the yellow line of the range alone, and is asked for again.
async function failedAdd(t) {
  const page = await logsPage(t, 1440);
  const d = night(Date.now() - 30 * MINUTE);
  page.serve('range', url => body(d.head, asksStep(url) ? d.session : d.lines));
  let refuse = true;
  let stepAsks = 0;
  await page.route(url => url.pathname.endsWith('/api/logs/range') && asksStep(url), route => {
    stepAsks++;
    if (!refuse) return route.fallback();
    return route.fulfill({status: 429, contentType: 'application/json', body: JSON.stringify({error: BUSY})});
  });
  t.allow(/status of 429/);
  await page.goto(t.url + '#activity');
  await settled(page);
  await listed(page, d.lines.length);
  await failedCommands(page);
  await note(page).filter({hasText: /could not be added|No command failed|The command/}).waitFor();
  assert.equal(await note(page).innerText(), 'The session of 02a-refactor could not be added: ' + BUSY);
  assert.equal(await banner(page).innerText(), '', 'the yellow line speaks of the range when only the session failed');
  assert.deepEqual((await state(page)).sources, ['app', 'ui'], 'a session that could not be added counts as loaded');
  assert.deepEqual(await page.locator('[data-source]').evaluateAll(buttons => buttons.map(button => [button.dataset.source, button.getAttribute('aria-pressed')])), [['system', 'true'], ['ui', 'true'], ['agent', 'true']]);
  await listed(page, d.lines.length); // no filter of failed commands
  refuse = false;
  await failedCommands(page);
  await note(page).filter({hasText: 'The command that failed in the session of 02a-refactor.'}).waitFor();
  assert.equal(stepAsks, 2, 'the session was not asked for again');
  assert.ok((await state(page)).sources.includes(SOURCE));
  await page.close();
}

// browser-2, a session added only in part (the connection broke off, or the page
// filled up): it does not count as loaded, so Failed commands asks again for the
// rest behind what came, or says that only part of the session is there.
async function partAdded(t) {
  for (const kind of ['cut', 'full']) {
    const page = await logsPage(t, 1440);
    const d = night(Date.now() - 30 * MINUTE);
    const part = d.session.slice(0, 2); // the failed command is the fourth row
    const others = d.lines.length - 1; // 300 bytes each
    const lines = kind === 'cut' ? d.lines : d.lines.map((line, i) => i ? line : JSON.stringify({...JSON.parse(line), bytes: 100 * MB - 1000 - others * 300}));
    const asked = [];
    page.serve('range', url => {
      if (!asksStep(url)) return body(d.head, lines);
      const after = url.searchParams.getAll('after');
      asked.push(after);
      if (after.length) return body(d.head, d.session.slice(d.session.findIndex(line => JSON.parse(line).ref === after[0]) + 1)); // the rest
      return kind === 'cut' ? [d.head, ...part].join('\n') + '\n' : body(d.head, part, endLine(part, {more_from: iso(tsOf(d.session[2]))})); // as at max_bytes
    });
    await page.goto(t.url + '#activity');
    await settled(page);
    await listed(page, d.lines.length);
    const why = kind === 'cut' ? 'the connection broke off.' : 'the page holds the most rows it can.';
    const incomplete = 'No command failed in the part of this session that could be loaded. Its last 20 rows are shown instead. Only part of the session could be added: ' + why;
    await failedCommands(page);
    await note(page).filter({hasText: /failed|could not be added/}).waitFor();
    assert.equal(await note(page).innerText(), incomplete, kind);
    assert.deepEqual((await state(page)).partial, [SOURCE], kind + ': the session is not said to be there only in part');
    await page.evaluate(() => logsPage.setFilter({}));
    await note(page).filter({hasText: /failed|could not be added/}).waitFor({state: 'detached'});
    await listed(page, (await state(page)).rows);
    await failedCommands(page);
    await note(page).filter({hasText: /failed|could not be added/}).waitFor();
    if (kind === 'cut') {
      assert.equal(await note(page).innerText(), 'The command that failed in the session of 02a-refactor.');
      assert.deepEqual(asked, [[], [JSON.parse(part[1]).ref]], 'the rest was not asked for behind the rows that came');
      assert.deepEqual((await state(page)).partial, []);
    } else {
      assert.equal(await note(page).innerText(), incomplete, 'a full page: the second try does not say that the session is incomplete');
      assert.equal(asked.length, 1);
    }
    await page.close();
  }
}

// browser-4: at the limit with a complete load, an added session does not fit and
// says so; Load from without a time does nothing; Follow ends with a line that
// names the newest row and offers Load from it.
async function limitLine(t) {
  const page = await logsPage(t, 1440);
  const start = Date.now() - 30 * MINUTE;
  const lines = [JSON.stringify(record(RUN, 1, start, {level: 'error', event: 'step.failed', step: STEP, message: FAILED, bytes: 100 * MB}))];
  const head = stateLine(RUN, {started: start, finished: start + HOUR}, [{step: STEP, status: 'failed', session: 'kept'}]);
  page.serve('range', url => body(head, url.searchParams.getAll('after').length || asksStep(url) ? [] : lines));
  await page.goto(t.url + '#activity');
  await settled(page);
  const loaded = await state(page);
  assert.deepEqual([loaded.rows, loaded.bytes, loaded.complete], [1, 100 * MB, true]);
  const added = await addStep(page);
  assert.deepEqual([added.reason, added.added], ['limit', false], JSON.stringify(added));
  assert.equal(await banner(page).innerText(), '', 'a session that did not fit changed the yellow line of a complete load');
  await listed(page, 1);
  await failedCommands(page);
  await note(page).filter({hasText: 'The session of 02a-refactor could not be added: the page holds the most rows it can.'}).waitFor();
  assert.equal((await page.evaluate(() => logsPage.more('from'))).reason, 'empty');
  assert.deepEqual([(await state(page)).load, (await state(page)).rows], [loaded.load, 1], 'Load from without a time replaced the rows');
  await followButton(page).click();
  const line = 'Loaded ' + short(Number(loaded.range.from)) + ' to ' + short(start) + '. The rest of the range is not loaded.';
  await banner(page).getByText(line).waitFor().catch(async error => { throw new Error(error.message + '\nBanner: ' + JSON.stringify(await banner(page).innerText())); });
  assert.deepEqual(await banner(page).getByRole('button').allInnerTexts(), ['Load from ' + short(start), 'Choose a shorter range']);
  await banner(page).getByRole('button', {name: 'Choose a shorter range'}).click();
  assert.equal(await page.evaluate(() => document.activeElement?.dataset?.log), 'preset', 'the preset range was not focused');
  await page.waitForFunction(() => document.querySelector('[data-log=follow]').getAttribute('aria-pressed') === 'false');
  const before = await loads(page);
  await banner(page).getByRole('button', {name: 'Load from ' + short(start)}).click();
  await settled(page, before);
  const now = await state(page);
  assert.deepEqual([Number(now.range.from), now.rows, now.complete], [start, 0, true]);
  await page.close();
}

// browser-5: Continue and an added session can be stopped, and the stale Continue
// is not offered while they read. What arrived stays.
async function continueStop(t) {
  const page = await logsPage(t, 1440);
  await page.addInitScript(countBytes);
  const d = night(Date.now() - 30 * MINUTE);
  const first = [d.head, ...d.lines.slice(0, 6), d.lines[6].slice(0, 30)].join('\n');
  const rest = d.head + '\n' + d.lines.slice(6, 8).join('\n') + '\n';
  const stream = await streamed(page, (url, response) => {
    if (asksStep(url)) response.flushHeaders(); // a session that does not come
    else if (!url.searchParams.getAll('after').length) response.end(first);
    else response.write(rest); // the rest comes slowly
  });
  try {
    await page.goto(t.url + '#activity');
    await settled(page);
    await banner(page).getByText('Loaded up to ' + short(tsOf(d.lines[5])) + '.').waitFor();
    const stop = page.locator('[data-area=list]').getByRole('button', {name: 'Stop', exact: true}); // under the list, once a load takes longer than a second
    await banner(page).getByRole('button', {name: 'Continue'}).click();
    await stop.waitFor();
    assert.equal(await banner(page).getByRole('button', {name: 'Continue'}).count(), 0, 'the old Continue is offered while Continue reads');
    await bytesRead(page, Buffer.byteLength(first) + Buffer.byteLength(rest));
    await stop.click();
    await page.waitForFunction(() => !logsDB.state.loading);
    assert.equal((await state(page)).rows, 8, 'Stop did not keep what Continue brought');
    const stopped = 'Stopped. Loaded up to ' + short(tsOf(d.lines[7])) + '.';
    await banner(page).getByText(stopped).waitFor();
    await stop.waitFor({state: 'detached'});
    const adding = addStep(page);
    await stop.waitFor();
    for (const deadline = Date.now() + limit(10000); !stream.urls.some(asksStep); await sleep(20)) assert.ok(Date.now() < deadline, 'the session was not asked for');
    await stop.click();
    const added = await adding;
    assert.deepEqual([added.reason, added.added], ['stopped', false], JSON.stringify(added));
    assert.ok((await banner(page).innerText()).includes(stopped), 'the line of the load changed: ' + await banner(page).innerText());
    assert.equal((await state(page)).sources.includes(SOURCE), false);
  } finally {
    await stream.close();
  }
  await page.close();
}

// browser-9: the registry was never fetched, so a new load asks for it again;
// a Follow round in that time waits for the load instead of reading beside it.
async function registryRace(t) {
  const page = await logsPage(t, 1440);
  const d = night(Date.now() - 30 * MINUTE);
  page.serve('range', () => body(d.head, d.lines));
  await page.addInitScript(countReads);
  await page.addInitScript(() => {
    const real = window.fetch;
    window.fetch = async function (input, init) {
      if (String(input) === 'api/logs/events' && new Error().stack.includes('/logs-db.js:')) { // the database's, not the frame's
        await new Promise(resolve => setTimeout(resolve, 2500));
        throw new TypeError('Failed to fetch');
      }
      return real.call(this, input, init);
    };
  });
  await page.goto(t.url + '#activity');
  await settled(page);
  await followButton(page).click();
  await page.waitForFunction(() => window.rangeReads.urls.some(url => url.includes('max_rows')));
  const before = await loads(page);
  const asked = await page.evaluate(() => window.rangeReads.urls.length);
  await page.evaluate(() => { window.rangeReads.most = window.rangeReads.open; });
  await page.getByLabel('Range', {exact: true}).selectOption('hour');
  await settled(page, before);
  const now = await state(page);
  assert.deepEqual([now.rows, now.loading], [d.lines.length, false], await banner(page).innerText());
  assert.doesNotMatch(await banner(page).innerText(), /could not be loaded/);
  const urls = await page.evaluate(n => window.rangeReads.urls.slice(n), asked);
  assert.ok(urls.length && !urls[0].includes('max_rows'), 'a Follow round went out before the load: ' + urls.join('\n'));
  assert.equal(await page.evaluate(() => window.rangeReads.most), 1, 'two ranges were read at once');
  await page.close();
}

// browser-8: Show as SQL puts the query of the filter into the SQL tab, also with a
// run chosen, and it runs only when Run is pressed.
async function showSql(t) {
  const page = await logsPage(t, 1440);
  await page.addInitScript(() => {
    const post = Worker.prototype.postMessage;
    window.posted = [];
    Worker.prototype.postMessage = function (message, ...rest) {
      if (message?.action === 'query') window.posted.push(message.input.sql);
      return post.call(this, message, ...rest);
    };
  });
  const d = night(Date.now() - 30 * MINUTE);
  page.serve('range', () => body(d.head, d.lines));
  await page.goto(t.url + '#activity');
  await settled(page);
  await listed(page, d.lines.length);
  const list = page.locator('[data-area=list]');
  await list.getByLabel('Run', {exact: true}).selectOption(RUN);
  await page.waitForFunction(run => document.querySelector('[data-area=list] [data-log=run]')?.value === run, RUN);
  const sql = await page.evaluate(run => logsDB.sqlOf({run}), RUN);
  await list.getByRole('button', {name: 'Show as SQL'}).click();
  await page.waitForFunction(() => document.querySelector('.logs-sql')?.dataset.editor === 'monaco', undefined, {timeout: limit(30000)});
  await page.waitForFunction(text => logsPage.part('sql').test.getText() === text, sql);
  // A query that runs has set aria-busy by now, and one that ended shows its result.
  assert.deepEqual(await page.evaluate(() => [document.querySelector('.logs-sql').getAttribute('aria-busy') === 'true', document.querySelector('.logs-sql-result:not([hidden])') !== null]),
    [false, false], 'Show as SQL ran the query by itself');
  await page.locator('[data-log=sql-run]').click();
  await page.locator('.logs-sql-result:not([hidden])').waitFor();
  assert.deepEqual(await page.evaluate(text => window.posted.filter(item => item === text).length, sql), 1, 'Show as SQL ran the query by itself');
  await page.close();
}

// docs-4: a new range on a run's address, then another page and Back: the rows,
// the filter and the conversation stay, because the address no longer names the run.
async function comeBack(t) {
  const run = await finishedRun(t);
  const page = await logsPage(t, 1440);
  const start = Date.now() - 30 * MINUTE;
  const week = Array.from({length: 12}, (_, i) => JSON.stringify(record(run.id, i, start + i * 1000, {message: 'Week record number ' + i})));
  page.serve('range', () => body(stateLine(run.id, {started: start, finished: start + HOUR}), week));
  await page.goto(t.url + '#activity/run/' + encodeURIComponent(run.id));
  await settled(page);
  let before = await loads(page);
  await page.getByLabel('Range', {exact: true}).selectOption('week');
  await settled(page, before);
  const list = page.locator('[data-area=list]');
  await list.getByLabel('Search the rows').fill('number 1');
  await listed(page, 3); // 1, 10 and 11
  assert.equal(
    await page.evaluate(() => location.hash),
    '#activity?range=week&sources=system,ui',
    'the address did not keep the new range and sources',
  );
  const kept = {load: await loads(page), ranges: page.seen.ranges.length, sizes: page.seen.sizes.length};
  await page.getByRole('link', {name: 'Runs', exact: true}).click();
  await page.getByRole('heading', {name: 'Runs', exact: true}).first().waitFor();
  await page.goBack();
  await page.waitForFunction(() => document.querySelector('[data-log-page]')?.dataset.scopeLoaded === 'true');
  await listed(page, 3);
  assert.deepEqual(
    [await loads(page), page.seen.ranges.length, page.seen.sizes.length],
    [kept.load, kept.ranges, kept.sizes],
    'coming back loaded a range again',
  );
  assert.equal(await list.getByLabel('Search the rows').inputValue(), 'number 1');
  // The run's address still loads the run.
  before = await loads(page);
  await page.evaluate(id => { location.hash = '#activity/run/' + encodeURIComponent(id); }, run.id);
  await settled(page, before);
  assert.equal(Date.parse(page.seen.ranges.at(-1).searchParams.get('from')), Date.parse(run.started) - MINUTE);
  await page.close();
}

const FLOWS = {addAfterCut, failedAdd, partAdded, limitLine, continueStop, registryRace, showSql, comeBack};

module.exports = {
  settings: {schedule: {timezone: ZONE}},
  async run(t) {
    const flows = Object.entries(FLOWS)
      .filter(([name]) => !only.size || only.has(name))
      .map(([name, flow]) => ({name, run: () => flow(t)}));
    await t.runFlows(flows);
  }
};
