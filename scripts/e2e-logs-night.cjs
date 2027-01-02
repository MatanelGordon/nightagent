'use strict';

// One night against the real service (tests.md, section 5, row night): the fake
// harness runs a night with a done and a failed step, the fake model answers the
// reports and the chat, and nothing comes from a Playwright route. F1 to the
// failing command in three clicks and by keyboard, the same row by SQL, the chat's
// link to it, F2 from the step page and the run page, the downloads of F9; then,
// with a page of each width open at once, F10 (debug adds model.called without a
// restart), F8 (Follow within 3 seconds and after a restart, A21) and F11 (a file
// in place of the log folder, A6). It writes the pictures of the Activity page for the
// documentation. See scripts/e2e-logs.cjs for t.

const assert = require('node:assert/strict');
const {readFile, rename, rm, writeFile} = require('node:fs/promises');
const path = require('node:path');
const {inflateRawSync} = require('node:zlib');
const {ZONE, short, api, settled, loads, state, listed, detailsOf} = require('./logs-list-flows-common.cjs');
const {limit} = require('./e2e-time.cjs');
const {moreAction} = require('./e2e-step-actions.cjs');

const DONE = '1a-tests.md';
const FAILED = '1b-refactor.md';
const COMMAND = 'npm test';
const PROMPTS = {[DONE]: '[TOOL:npm run lint] Write the missing tests of the cart.', [FAILED]: '[TOOL:git status] [TOOLFAIL:' + COMMAND + '] [FAIL] Refactor the cart.'};
const WIDTHS = [1440, 390];
const PHONE = 621; // below this the details cover the list
const MINUTE = 60000;
const FOLLOW_MS = limit(3000); // A21: a new record is on the page within 3 seconds on a machine that does nothing else
const TIMEOUT_MS = limit(30000);
const LOG_TICK_MS = limit(15000); // the log looks at its folder every 10 seconds
const POKE_MS = 1000;
const JOURNAL_LINE = /^(DEBUG|INFO|WARN|ERROR) [a-z_]+\.[a-z_]+ /;
const OFFLINE = /Failed to load resource: net::ERR_(CONNECTION_REFUSED|CONNECTION_RESET|EMPTY_RESPONSE)/;
const sleep = ms => new Promise(resolve => setTimeout(resolve, ms));
const slug = step => step.replace(/^\d+[a-z]-/, '').replace(/\.md$/, '');
const stepName = step => step.replace(/\.md$/, '');
const literal = text => "'" + String(text).replace(/'/g, "''") + "'";

// ---- The service ----------------------------------------------------------------------

async function waitFor(what, test, timeout = TIMEOUT_MS) {
  const deadline = Date.now() + timeout;
  while (Date.now() < deadline) {
    const value = await test();
    if (value) return value;
    await sleep(200);
  }
  throw new Error('waited in vain for ' + what);
}

// Starts a run of the prompts and waits until its finish state is visible. When
// the log is writable, it also waits for the finish record.
async function night(t, prompts, finishRecord = true) {
  for (const [name, text] of Object.entries(prompts)) await writeFile(path.join(t.share, 'inbox', name), text);
  const started = await api(t, 'runs', {method: 'POST', body: '{}'});
  const expected = finishRecord ? ' to finish and write its finish record' : ' to finish';
  return waitFor('the run ' + started.id + expected, async () => {
    const run = (await api(t, 'status')).runs.find(item => item.id === started.id);
    const finished = run && !run.finished.startsWith('0001-');
    if (!finished) return null;
    if (!finishRecord) return run;
    const query = new URLSearchParams({from: run.started, app: '1'});
    const response = await fetch(t.url + 'api/logs/range?' + query);
    assert.ok(response.ok, 'The Logs range could not be read while waiting for the finish record.');
    const rows = (await response.text()).trimEnd().split('\n').filter(Boolean).map(line => JSON.parse(line));
    const hasFinishRecord = rows.some(
      row => row.event === 'run.finished' && row.run === started.id,
    );
    return hasFinishRecord ? run : null;
  }, 2 * TIMEOUT_MS);
}

// A new record of NightAgent, at once: a start with an empty inbox.
async function poke(t) {
  const at = Date.now();
  const response = await fetch(t.url + 'api/runs', {method: 'POST', headers: {'Content-Type': 'application/json'}, body: '{}'});
  assert.equal(response.status, 409);
  assert.deepEqual(await response.json(), {
    error: 'The chain is empty. Add a prompt first.',
    code: 'nothing_scheduled',
    retryable: false,
  });
  return at;
}

const health = async t => (await api(t, 'logs')).log;

// ---- The page -------------------------------------------------------------------------

// The Activity page with the last 24 hours loaded. ranges lists what it asked the server.
async function logsPage(t, width) {
  const page = await t.page({width});
  page.ranges = [];
  page.on('request', request => {
    if (/\/api\/logs\/range\?/.test(request.url())) page.ranges.push(new URL(request.url()).searchParams);
  });
  await page.goto(t.url + '#activity');
  await settled(page);
  await page.waitForFunction(() => window.logsPage?.info?.events?.length > 0);
  return page;
}

const list = page => page.locator('[data-area=list]');
const rows = page => list(page).locator('[role=row][data-id]');
const rowOf = (page, event, text = '') => rows(page).filter({has: page.locator('.logs-event', {hasText: new RegExp('^' + event.replace('.', '\\.') + '$')}), hasText: text}).first();
const one = (page, sql) => page.evaluate(text => logsDB.query(text, {owner: 'page'}).then(answer => answer.rows[0]?.[0] ?? null), sql);
const failedCommandId = (page, run) => one(page, "select id from logs where event = 'session.tool_failed' and run = " + literal(run) + ' and step = ' + literal(FAILED) + ' order by ts, id limit 1');
const shown = page => page.evaluate(async () => (await logsDB.page(0, logsDB.state.shown)));
const scopeLoaded = (page, route) => page.locator(`[data-log-page][data-route="${route}"][data-scope-loaded="true"]`).waitFor();

// Leaving the page and coming back reads GET api/logs again, as a reload does.
async function revisit(page) {
  await page.evaluate(() => {
    window.infoReads = 0;
    if (!window.infoCounted) logsPage.on('info', () => { window.infoReads++; });
    window.infoCounted = true;
    location.hash = '#runs';
  });
  await page.locator('main h1').first().waitFor();
  await page.evaluate(() => { location.hash = '#activity'; });
  await page.waitForFunction(() => window.infoReads > 0);
}

// Presses key until the focus is where test says.
async function tabTo(page, test, goal, key = 'Tab') {
  const trail = [];
  for (let i = 0; i < 80; i++) {
    const focus = await page.evaluate(() => {
      const element = document.activeElement;
      return {id: element.dataset.id || '', log: element.dataset.log || '', text: element.textContent.trim().slice(0, 40), tag: element.tagName};
    });
    if (await test(focus)) return;
    trail.push(focus.tag + ' ' + (focus.log || focus.id || focus.text));
    await page.keyboard.press(key);
  }
  assert.fail('the keyboard did not reach ' + goal + '; last: ' + trail.slice(-8).join(' → '));
}

// What the page shows wrongly but does not stop the flows. They are collected and
// fail the part at its end, so that one of them does not hide the others.
let defects = [];

// Text that stands loose in the details, such as "null" for a part they lack.
async function looseText(details, where) {
  const loose = await details.evaluate(section => [...section.childNodes].filter(node => node.nodeType === Node.TEXT_NODE && node.textContent.trim()).map(node => node.textContent));
  if (loose.length) defects.push(where + ' show loose text: ' + JSON.stringify(loose));
}

// ---- F1: to the failing command in three clicks, and by keyboard --------------------

// The list after Failed commands of this step: the step's session is loaded and
// only its failed command is shown.
async function atFailingCommand(page, run) {
  await page.locator('[data-log=said]').getByText('The command that failed in the session of ' + stepName(FAILED) + '.', {exact: false}).waitFor();
  await listed(page, 1);
  const row = rowOf(page, 'session.tool_failed', COMMAND);
  await row.waitFor();
  const id = await failedCommandId(page, run.id);
  assert.equal(Number(await row.getAttribute('data-id')), id, 'the list does not show the failed command of the session');
  return id;
}

async function threeClicks(t, width, run) {
  const page = await logsPage(t, width);
  let clicks = 0;
  const click = async locator => { clicks++; await locator.click(); };
  await click(list(page).getByRole('button', {name: 'Problems'}));
  const problems = await one(page, "select count(*) from logs where level in ('error', 'warn')");
  await listed(page, problems);
  const failed = rowOf(page, 'step.failed', slug(FAILED));
  await click(failed);
  const details = detailsOf(page);
  await details.getByRole('heading', {name: 'step.failed', exact: true}).waitFor();
  await details.getByRole('heading', {name: 'What to do', exact: true}).waitFor();
  await looseText(details, 'the details of step.failed');
  await t.sideways(page);
  await t.shot(page, 'logs-list-' + (width < PHONE ? 'phone' : 'desktop'));
  await click(details.getByRole('button', {name: 'Failed commands of this step'}));
  const id = await atFailingCommand(page, run);
  assert.equal(clicks, 3);
  await rowOf(page, 'session.tool_failed', COMMAND).click();
  await details.getByText('The command: ' + COMMAND).waitFor();
  await looseText(details, 'the details of session.tool_failed');
  await t.sideways(page);
  return {page, id};
}

async function byKeyboard(t, width, run) {
  const page = await logsPage(t, width);
  await tabTo(page, focus => focus.text.startsWith('Problems'), 'Problems');
  await page.keyboard.press('Enter');
  await listed(page, await one(page, "select count(*) from logs where level in ('error', 'warn')"));
  await tabTo(page, focus => !!focus.id, 'a row');
  const wanted = String(await one(page, "select id from logs where event = 'step.failed' and step = " + literal(FAILED)));
  await tabTo(page, focus => focus.id === wanted, 'the failed step', 'ArrowDown');
  await page.keyboard.press('Enter');
  await detailsOf(page).getByRole('heading', {name: 'step.failed', exact: true}).waitFor();
  await tabTo(page, focus => focus.text.startsWith('Failed commands'), 'Failed commands of this step');
  await page.keyboard.press('Enter');
  await atFailingCommand(page, run);
  await page.waitForFunction(() => document.activeElement?.closest?.('[role=row]'));
  await page.close();
}

// ---- The same row by SQL, and the chat's link to it ---------------------------------

// Puts text into the editor: Monaco on a desktop, the plain field on a phone.
const setQuery = (page, text) => page.evaluate(text => {
  logsPage.part('sql').test.setText(text);
}, text);

// On a phone the details cover the screen until Back.
async function closeDetails(page, width) {
  if (width >= PHONE || await detailsOf(page).isHidden()) return;
  const closeAsk = page.locator('[data-log=close-ask]');
  if (await closeAsk.isVisible()) await closeAsk.click();
  await detailsOf(page).getByRole('button', {name: 'Back', exact: true}).click();
  await detailsOf(page).waitFor({state: 'hidden'});
}

async function bySql(t, page, width, run, id) {
  await closeDetails(page, width);
  await page.locator('[data-log-tab=sql]').click();
  await page.waitForFunction(kind => document.querySelector('.logs-sql')?.dataset.editor === kind, width < PHONE ? 'plain' : 'monaco', {timeout: TIMEOUT_MS});
  await setQuery(page, "select id, time, step, message from logs\nwhere event = 'session.tool_failed' and run = " + literal(run.id) + '\norder by ts, id');
  const sql = page.locator('[data-area=sql]');
  await sql.locator('[data-log=sql-run]').click();
  const result = sql.locator('.logs-sql-result:not([hidden]) tbody tr');
  await result.first().waitFor();
  assert.equal(await result.count(), 1, 'the query found more than the failed command');
  assert.equal(Number(await result.first().getAttribute('data-id')), id, 'SQL found another row than the list');
  await sql.locator('.logs-sql-status').getByText(/^1 row/).waitFor();
  await t.sideways(page);
  await t.shot(page, 'logs-sql-' + (width < PHONE ? 'phone' : 'desktop'));
  await result.first().click();
  assert.equal(await page.locator('[data-log-tab=list]').getAttribute('aria-selected'), 'true');
  await detailsOf(page).getByText('The command: ' + COMMAND).waitFor();
}

// Ask is a tab on a narrow screen. On a wide one it floats, starts closed, and its launcher opens it.
async function openAsk(page) {
  const launcher = page.locator('[data-log="open-ask"]');
  if (await launcher.isVisible()) await launcher.click();
}

async function byChat(t, page, width, id) {
  await closeDetails(page, width);
  await openAsk(page);
  const question = 'Why did ' + stepName(FAILED) + ' fail?';
  await page.locator('.chat-host').getByText('Activity inquiry model at 127.0.0.1:' + t.modelPort, {exact: false}).waitFor();
  await page.locator('.chat-suggestion', {hasText: question}).click();
  await page.waitForFunction(() => {
    const entry = [...document.querySelectorAll('.chat-entry')].pop();
    return entry && entry.querySelector('.chat-usage').textContent !== '' && document.querySelector('[data-chat="stop"]').hidden;
  }, undefined, {timeout: 2 * TIMEOUT_MS});
  const entry = page.locator('.chat-entry').last();
  const links = await entry.locator('.chat-answer .chat-row').evaluateAll(items => items.map(item => Number(item.dataset.chatRow)));
  assert.deepEqual(links, [id], 'the answer does not link the failed command');
  await t.sideways(page);
  await t.shot(page, 'logs-chat-' + (width < PHONE ? 'phone' : 'desktop'));
  await entry.locator('.chat-answer .chat-row').click();
  assert.equal(await page.locator('[data-log-tab=list]').getAttribute('aria-selected'), 'true');
  await detailsOf(page).getByText('The command: ' + COMMAND).waitFor();
}

// ---- F2: from the step page and the run page ----------------------------------------

async function fromStepAndRun(t, width, run) {
  const page = await t.page({width});
  page.ranges = [];
  page.on('request', request => {
    if (/\/api\/logs\/range\?/.test(request.url())) page.ranges.push(new URL(request.url()).searchParams);
  });
  const step = run.steps.find(item => item.name === FAILED);
  await page.goto(t.url + '#step/' + run.id + '/' + FAILED);
  await page.getByRole('heading', {name: FAILED, exact: true}).waitFor();
  await (await moreAction(page, 'Open in Activity')).click();
  await page.waitForFunction(address => location.hash === address, '#activity/step/' + run.id + '/' + FAILED);
  await settled(page);
  await scopeLoaded(page, 'logs-step');
  let asked = page.ranges.at(-1);
  assert.deepEqual([Date.parse(asked.get('from')), Date.parse(asked.get('to')), asked.get('app'), asked.getAll('step')],
    [Date.parse(step.started) - MINUTE, Date.parse(step.finished) + MINUTE, '1', [run.id + '/' + FAILED]]);
  const stepFilter = page.locator('[data-area=list] [data-log=step]');
  assert.equal(await stepFilter.inputValue(), run.id + '/' + FAILED, JSON.stringify(await stepFilter.locator('option').evaluateAll(items => items.map(item => [item.value, item.textContent]))));
  const timeline = await shown(page);
  const events = timeline.map(row => row.event);
  assert.ok(events.includes('step.failed') && events.includes('session.tool_failed'), 'the records and the session are not in one time line: ' + events.join(', '));
  assert.ok(timeline.every(row => row.run === run.id && row.step === FAILED), 'the list shows rows of another step');
  const times = timeline.map(row => row.ts);
  assert.ok(times.every((ts, i) => i === 0 || ts <= times[i - 1]) || times.every((ts, i) => i === 0 || ts >= times[i - 1]), 'the time line is out of order');
  await t.sideways(page);
  await page.evaluate(address => { location.hash = address; }, '#run/' + run.id);
  await page.getByRole('tab', {name: /^Events/}).click();
  const before = await loads(page);
  await page.locator('main').getByRole('link', {name: 'Open in Activity', exact: true}).click();
  await page.waitForFunction(address => location.hash === address, '#activity/run/' + run.id);
  await settled(page, before);
  await scopeLoaded(page, 'logs-run');
  await page.waitForFunction(value => document.querySelector('[data-area=list] [data-log=run]')?.value === value && !document.querySelector('[data-area=list] [data-log=step]').value, run.id);
  asked = page.ranges.at(-1);
  assert.deepEqual([Date.parse(asked.get('from')), Date.parse(asked.get('to')), asked.get('app'), asked.getAll('step')],
    [Date.parse(run.started) - MINUTE, Date.parse(run.finished) + MINUTE, '1', []]);
  const ofRun = await shown(page);
  assert.ok(ofRun.length > 0 && ofRun.every(row => row.run === run.id && !row.ref.startsWith('s:')), 'the run page did not load NightAgent\'s records of the run alone');
  assert.ok(ofRun.some(row => row.event === 'run.finished'));
  await t.sideways(page);
  await page.close();
}

// ---- F9: the three downloads open and contain the rows ------------------------------

// The files of a ZIP, by name, as text.
function unzip(buffer) {
  let end = buffer.length - 22;
  while (end >= 0 && buffer.readUInt32LE(end) !== 0x06054b50) end--;
  assert.ok(end >= 0, 'the download is not a ZIP');
  const files = new Map();
  let at = buffer.readUInt32LE(end + 16);
  for (let i = 0; i < buffer.readUInt16LE(end + 10); i++) {
    assert.equal(buffer.readUInt32LE(at), 0x02014b50, 'a damaged ZIP');
    const [method, size, nameLength] = [buffer.readUInt16LE(at + 10), buffer.readUInt32LE(at + 20), buffer.readUInt16LE(at + 28)];
    const local = buffer.readUInt32LE(at + 42);
    const name = buffer.toString('utf8', at + 46, at + 46 + nameLength);
    const start = local + 30 + buffer.readUInt16LE(local + 26) + buffer.readUInt16LE(local + 28);
    const data = buffer.subarray(start, start + size);
    files.set(name, (method === 8 ? inflateRawSync(data) : data).toString('utf8'));
    at += 46 + nameLength + buffer.readUInt16LE(at + 30) + buffer.readUInt16LE(at + 32);
  }
  return files;
}

async function downloads(t, page, width, run, id) {
  await closeDetails(page, width);
  const menu = page.getByLabel('Download this range');
  const save = async name => {
    await menu.click();
    const [file] = await Promise.all([page.waitForEvent('download'), page.getByRole('menuitem', {name}).click()]);
    return {name: file.suggestedFilename(), bytes: await readFile(await file.path())};
  };
  // These rows: the list shows the failed command.
  const csv = (await save('These rows as CSV')).bytes.toString('utf8').trimEnd().split('\r\n');
  assert.equal(csv.length, 2, 'the CSV does not hold the one row of the list');
  assert.ok(csv[1].startsWith(id + ',') && csv[1].includes(COMMAND), csv[1]);
  const jsonl = (await save('These rows as JSON lines')).bytes.toString('utf8').trimEnd().split('\n').map(line => JSON.parse(line));
  assert.deepEqual(jsonl.map(row => [row.id, row.event]), [[id, 'session.tool_failed']]);
  // The whole range: every row of the page, and a last line with their number.
  const loaded = await page.evaluate(() => logsDB.query('select ref from logs order by ts, id', {owner: 'page', limit: 100000}).then(answer => answer.rows.map(row => row[0])));
  const whole = (await save('The whole range as JSON lines')).bytes.toString('utf8').trimEnd().split('\n').map(line => JSON.parse(line));
  assert.match(whole[0].note, /^NightAgent log from .+ This file is complete only when its last line gives the number of rows\.$/);
  const end = whole.at(-1);
  const body = whole.slice(1, -1);
  assert.equal(end.end, true, 'the whole range has no last line');
  assert.equal(end.rows, body.length);
  const refs = new Set(body.map(row => row.ref));
  assert.ok(loaded.every(ref => refs.has(ref)), 'the whole range lacks rows of the page');
  assert.ok(body.some(row => row.event === 'step.failed' && row.run === run.id) && body.some(row => row.event === 'session.tool_failed'));
  const text = (await save('The whole range as plain text')).bytes.toString('utf8').trimEnd().split('\n');
  assert.equal(text.at(-1), '# End: ' + end.rows + ' rows.');
  assert.ok(text.some(line => line.includes('ERROR step.failed') && line.includes(run.id)), 'the text has no failed step');
  // The run as ZIP: its records, the session of each step, its state, its answers.
  const zip = await save('Run ' + run.id + ' as ZIP');
  const files = unzip(zip.bytes);
  const inRun = name => files.get(run.id + '/' + name) || '';
  for (const name of ['README.txt', 'records.jsonl', 'run.json', 'sessions/' + FAILED + '.log', 'sessions/' + DONE + '.log']) assert.ok(files.has(run.id + '/' + name), 'the ZIP has no ' + name + ': ' + [...files.keys()].join(', '));
  const records = inRun('records.jsonl').trimEnd().split('\n').map(line => JSON.parse(line));
  assert.ok(records.some(item => item.event === 'step.failed' && item.step === FAILED) && records.every(item => item.run === run.id));
  assert.ok(inRun('sessions/' + FAILED + '.log').includes('fake error of ' + COMMAND), 'the session in the ZIP lacks the failed command');
  assert.equal(JSON.parse(inRun('run.json')).id, run.id);
  assert.ok([...files.keys()].some(name => name.startsWith(run.id + '/answers/')), 'the ZIP has no answer');
}

// ---- F10, F8 and F11 with a page of each width open at once -------------------------

async function settingsLevel(page, level) {
  await page.evaluate(() => { location.hash = '#settings'; });
  await page.getByRole('tab', {name: 'Activity', exact: true}).click();
  await page.locator('[data-key="logs.level"]').fill(level);
  await page.getByRole('region', {name: 'Unsaved changes'}).getByRole('button', {name: 'Save', exact: true}).click();
  await page.getByText('Settings saved.', {exact: true}).waitFor();
  assert.equal(await page.locator('#restart-note').count(), 0, 'the level asks for a restart');
  await page.evaluate(() => { location.hash = '#activity'; });
  await page.locator('[data-area=list]').waitFor();
}

async function askAnything(page) {
  await openAsk(page);
  const before = await page.locator('.chat-entry').count();
  await page.locator('#chat-question').fill('What happened tonight?');
  await page.locator('[data-chat="ask"]').click();
  await page.waitForFunction(n => {
    const entries = document.querySelectorAll('.chat-entry');
    return entries.length > n && entries[entries.length - 1].querySelector('.chat-usage').textContent !== '' && document.querySelector('[data-chat="stop"]').hidden;
  }, before, {timeout: 2 * TIMEOUT_MS});
  await page.locator('[data-log="close-ask"]').click();
}

const modelCalled = (page, since) => one(page, "select count(*) from logs where event = 'model.called' and ts >= " + since);

// F10: debug adds model.called at once, info takes it away again, without a restart.
async function levels(t, [wide, phone]) {
  const starts = t.output().match(/INFO service\.started/g).length;
  for (const page of [wide, phone]) assert.equal(await modelCalled(page, 0), 0, 'model.called at the level info');
  let since = Date.now();
  await settingsLevel(wide, 'debug');
  await askAnything(wide);
  await reload(wide);
  const debug = await modelCalled(wide, since);
  assert.ok(debug >= 2, 'debug added ' + debug + ' model.called');
  assert.ok(await one(wide, "select count(*) from logs where event = 'model.called' and data ->> 'purpose' = 'chat' and ts >= " + since) >= 2);
  since = Date.now();
  await settingsLevel(phone, 'info');
  await askAnything(phone);
  await reload(phone);
  assert.equal(await modelCalled(phone, since), 0, 'model.called after the level went back to info');
  assert.equal(t.output().match(/INFO service\.started/g).length, starts, 'the service was restarted');
}

// Loads the last 24 hours again.
async function reload(page) {
  const before = await loads(page);
  await page.getByLabel('Range', {exact: true}).selectOption('hour');
  await settled(page, before);
  const again = await loads(page);
  await page.getByLabel('Range', {exact: true}).selectOption('day');
  await settled(page, again);
}

// The newest drawn row, while the list stays at the newest.
const newest = page => page.evaluate(() => {
  const row = document.querySelector('[data-area=list] [role=row][data-id]');
  return row ? {id: Number(row.dataset.id), event: row.querySelector('.logs-event').textContent} : null;
});

// The highest row number of the page.
const lastId = page => one(page, 'select coalesce(max(id), 0) from logs');

// Waits until each page draws a row of this event after its row number after[i],
// and gives the time that took.
async function drawnWithin(pages, after, event, since, limit) {
  await Promise.all(pages.map((page, i) => page.waitForFunction(([event, after]) =>
    [...document.querySelectorAll('[data-area=list] [role=row][data-id]')].some(row => Number(row.dataset.id) > after && row.querySelector('.logs-event').textContent === event),
  [event, after[i]], {timeout: limit, polling: 100})));
  return Date.now() - since;
}

// F8, A21: Follow shows a new record within 3 seconds, and goes on after a restart.
async function following(t, pages) {
  for (const page of pages) await reload(page);
  await pages[0].getByRole('button', {name: 'Follow'}).click();
  await pages[1].getByRole('button', {name: 'Follow'}).focus();
  await pages[1].keyboard.press('Enter');
  for (const page of pages) assert.equal(await page.getByRole('button', {name: 'Follow'}).getAttribute('aria-pressed'), 'true');
  await sleep(500);
  let after = await Promise.all(pages.map(lastId));
  const took = await drawnWithin(pages, after, 'run.nothing_to_start', await poke(t), FOLLOW_MS);
  assert.ok(took <= FOLLOW_MS, 'Follow took ' + took + ' ms');
  for (const page of pages) assert.equal((await newest(page)).event, 'run.nothing_to_start', 'the list does not stay at the newest row');
  t.allow(OFFLINE);
  after = await Promise.all(pages.map(lastId));
  await t.restart();
  await drawnWithin(pages, after, 'service.started', Date.now(), TIMEOUT_MS);
  after = await Promise.all(pages.map(lastId));
  const again = await drawnWithin(pages, after, 'run.nothing_to_start', await poke(t), FOLLOW_MS);
  assert.ok(again <= FOLLOW_MS, 'Follow took ' + again + ' ms after the restart');
  // Nothing twice and nothing missing: the page holds what the server has for the same range.
  for (const page of pages) {
    const {range} = await state(page);
    assert.deepEqual([range.app, range.ui, range.allSteps], [true, true, true]);
    // With the rows of the page itself: it can report the restart as a request that failed.
    const query = new URLSearchParams({from: new Date(range.from).toISOString(), app: '1', ui: '1', steps: 'all'});
    // The page first: Follow goes on, so a record written between the two is on the server only.
    const mine = await page.evaluate(() => logsDB.query('select ref from logs order by ts, id', {owner: 'page', limit: 100000}).then(answer => answer.rows.map(row => row[0])));
    const server = (await (await fetch(t.url + 'api/logs/range?' + query)).text()).trimEnd().split('\n').map(line => JSON.parse(line)).filter(item => item.ref).map(item => item.ref);
    assert.deepEqual(mine, server.slice(0, mine.length), 'Follow lost or repeated a row');
    assert.equal(await one(page, "select count(*) from logs where event = 'run.nothing_to_start'"), 2);
    await page.getByRole('button', {name: 'Follow'}).click();
  }
}

// F11, A6: a file in place of the log folder. The run finishes, the yellow line
// comes and goes, and log.write_resumed counts the records that only the journal has.
async function unwritable(t, pages) {
  const folder = path.join(t.share, 'logs');
  await rename(folder, folder + '-away');
  await writeFile(folder, 'not a folder');
  // The log finds the folder gone at its next look, and fails at the record after that.
  await waitFor('the log to fail', async () => {
    await poke(t);
    if (!(await health(t)).writable) return true;
    await sleep(POKE_MS);
    return false;
  }, LOG_TICK_MS);
  const run = await night(t, {'2a-docs.md': 'Write the docs while the log cannot be written.'}, false);
  assert.ok(run.steps.every(step => step.status === 'done'), 'the run did not finish its step');
  const {since, error} = await health(t);
  for (const page of pages) {
    await revisit(page);
    await page.locator('[data-area=banner]').getByText('NightAgent cannot write its log since ' + short(Date.parse(since)) + ': ' + error, {exact: true}).waitFor();
    await t.sideways(page);
  }
  await rm(folder);
  await rename(folder + '-away', folder);
  await waitFor('the log to be written again', async () => (await health(t)).writable, LOG_TICK_MS);
  const journal = t.output().split('\n');
  const failedAt = journal.findLastIndex(line => line.startsWith('ERROR log.write_failed '));
  const resumedAt = journal.findIndex((line, i) => i > failedAt && line.startsWith('WARN log.write_resumed '));
  assert.ok(failedAt > 0 && resumedAt > failedAt, 'the journal has no failure and resumption');
  assert.match(journal[failedAt - 1], JOURNAL_LINE, 'the record that failed is not in the journal');
  const missed = 1 + journal.slice(failedAt + 1, resumedAt).filter(line => JOURNAL_LINE.test(line)).length;
  assert.match(journal[resumedAt], new RegExp(' missed=' + missed + '( |$)'));
  for (const page of pages) {
    await revisit(page);
    await page.locator('[data-area=banner]').getByText(/^NightAgent cannot write its log/).waitFor({state: 'detached'});
    await reload(page);
    assert.equal(await one(page, "select data ->> 'missed' from logs where event = 'log.write_resumed'"), missed);
    await rowOf(page, 'log.write_resumed', missed + ' records are only in the system journal').waitFor();
    await t.sideways(page);
  }
}

module.exports = {
  settings: t => ({schedule: {timezone: ZONE}, logs: {chat_template: path.join(t.root, 'templates', 'logs-chat.txt')}}),
  async run(t) {
    defects = [];
    const run = await night(t, PROMPTS);
    assert.deepEqual(run.steps.map(step => [step.name, step.status]).sort(), [[DONE, 'done'], [FAILED, 'failed']]);
    for (const width of WIDTHS) {
      try {
        const {page, id} = await threeClicks(t, width, run);
        await bySql(t, page, width, run, id);
        await byChat(t, page, width, id);
        await downloads(t, page, width, run, id);
        await page.close();
        await byKeyboard(t, width, run);
        await fromStepAndRun(t, width, run);
      } catch (error) {
        error.message = width + ' pixels: ' + error.message;
        throw error;
      }
    }
    const pages = [await logsPage(t, 1440), await logsPage(t, 390)];
    await levels(t, pages);
    await following(t, pages);
    await unwritable(t, pages);
    assert.deepEqual(defects, [], 'the night found defects of the page:\n' + defects.join('\n'));
  }
};
