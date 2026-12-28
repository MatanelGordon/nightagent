'use strict';

// Flow 5 of the part list: Follow, the yellow lines and downloads (F3, F8, F9,
// F11, A6).

const assert = require('node:assert/strict');
const {readFile} = require('node:fs/promises');
const {MINUTE, HOUR, sleep, wall, short, record, many, stateLine, endLine, body, logsPage, state, loads, settled, lastRange, viewport, drawn, listed, mixed, RUN, followButton} = require('./logs-list-flows-common.cjs');
const {limit} = require('./e2e-time.cjs');

// A source that grows while the test runs. A request with after gets the rows behind it.
function growing(run, start) {
  const items = [];
  const add = n => {
    for (let k = 0; k < n; k++) {
      const i = items.length;
      items.push(JSON.stringify(record(run, i, start + i * 1000, {message: 'Followed record ' + i})));
    }
  };
  const behind = after => items.filter(line => Number(JSON.parse(line).ref.split(':')[2]) > Number(after.split(':')[2]));
  return {items, add, serve: (url, extra) => {
    const after = url.searchParams.getAll('after').find(ref => ref.startsWith('a:'));
    const lines = after ? behind(after) : items;
    return body(stateLine(run, {started: start, finished: start + HOUR}), lines, endLine(lines.length ? lines : items.slice(-1), extra));
  }};
}


const hide = (page, hidden) => page.evaluate(on => {
  Object.defineProperty(document, 'hidden', {configurable: true, get: () => on});
  Object.defineProperty(document, 'visibilityState', {configurable: true, get: () => on ? 'hidden' : 'visible'});
  document.dispatchEvent(new Event('visibilitychange'));
}, hidden);

async function followFlow(t, width, run) {
  const page = await logsPage(t, width);
  const source = growing(run.id, Date.now() - 30 * MINUTE);
  source.add(40);
  let cut = null;
  page.serve('range', url => source.serve(url, cut && url.searchParams.getAll('after').length ? cut : {}));
  await page.goto(t.url + '#activity');
  await settled(page);
  await listed(page, 40);
  assert.equal(await followButton(page).isEnabled(), true, 'Follow is not offered for the last 24 hours');
  // The frame takes its 24 hours from two clocks, which differ by a few milliseconds
  // under load: it is still the last 24 hours.
  const preset = page.getByLabel('Range', {exact: true});
  let reloaded = await loads(page);
  await page.evaluate(day => logsPage.load({from: Date.now() - day - 37, to: Date.now(), app: true, steps: [], allSteps: false}), 24 * HOUR);
  await settled(page, reloaded);
  assert.equal(await preset.inputValue(), 'day', 'the last 24 hours, a few milliseconds long, are shown as Custom');
  // A range of its own up to now, such as a running step's: choosing other sources
  // keeps its start and end to the millisecond, so Follow stays offered.
  const own = {from: Date.now() - 2 * HOUR - 12345, to: Date.now() - 1234};
  reloaded = await loads(page);
  await page.evaluate(range => logsPage.load({...range, app: true, steps: [], allSteps: true}), own);
  await settled(page, reloaded);
  assert.deepEqual([await preset.inputValue(), await followButton(page).isEnabled()], ['custom', true]);
  const agent = page.locator('[data-source=agent]');
  for (const all of [false, true]) {
    reloaded = await loads(page);
    if ((await agent.getAttribute('aria-pressed')) !== String(all)) await agent.click();
    await settled(page, reloaded);
    assert.deepEqual([Date.parse(lastRange(page).get('from')), Date.parse(lastRange(page).get('to'))], [own.from, own.to], 'other sources changed the range');
    assert.equal(await followButton(page).isEnabled(), true, 'Follow is not offered after other sources were chosen');
  }
  // On: the end goes away, new rows come every two seconds, and the list stays at the newest.
  await followButton(page).click();
  assert.equal(await followButton(page).getAttribute('aria-pressed'), 'true');
  assert.equal(await page.getByLabel('End', {exact: true}).inputValue(), '');
  source.add(3);
  await page.waitForFunction(() => logsDB.state.rows === 43, undefined, {timeout: limit(6000)});
  await listed(page, 43);
  assert.equal((await drawn(page))[0], 43, 'the newest row is not on top while following');
  const asked = lastRange(page);
  assert.deepEqual([asked.get('to'), asked.getAll('after').length > 0], [null, true], 'Follow did not go on behind the last row with an open end');
  // Scrolled away from the newest row: the rows on the screen stay, and the new ones are counted.
  await viewport(page).evaluate(element => { element.scrollTop = element.querySelector('[role=row][data-id]').offsetHeight * 10; });
  await page.waitForFunction(() => { const port = document.querySelector('[data-area=list] .logs-viewport'); return port.dataset.drawn === String(Math.round(port.scrollTop)); });
  const topRow = () => viewport(page).evaluate(element => {
    const box = element.getBoundingClientRect();
    return [...element.querySelectorAll('[role=row][data-id]')].find(row => row.getBoundingClientRect().bottom > box.top + 2)?.dataset.id;
  });
  const before = await topRow();
  source.add(5);
  await page.waitForFunction(() => logsDB.state.rows === 48, undefined, {timeout: limit(6000)});
  await listed(page, 48);
  assert.equal(await topRow(), before, 'new rows moved the rows that were read');
  const newer = page.locator('[data-area=list]').getByRole('button', {name: '5 newer rows ↑'});
  await newer.click();
  await page.waitForFunction(() => document.activeElement?.dataset?.id === '48');
  // A hidden tab waits.
  await hide(page, true);
  await sleep(2500);
  const quiet = page.seen.ranges.length;
  source.add(2);
  await sleep(4500);
  assert.equal(page.seen.ranges.length, quiet, 'Follow asked while the tab was hidden');
  await hide(page, false);
  await page.waitForFunction(() => logsDB.state.rows === 50, undefined, {timeout: limit(6000)});
  // At the limit Follow stops, and the yellow line offers Load from.
  const next = Date.now() - 5 * MINUTE;
  cut = {more_from: new Date(next).toISOString()};
  source.add(1);
  await page.waitForFunction(() => logsDB.state.rows === 51, undefined, {timeout: limit(6000)});
  await page.waitForFunction(() => document.querySelector('[data-log=follow]').getAttribute('aria-pressed') === 'false');
  const banner = page.locator('[data-area=banner]');
  const range = await state(page);
  await banner.getByText('Loaded ' + short(range.range.from) + ' to ' + short(next) + '. The rest of the range is not loaded.').waitFor();
  await banner.getByRole('button', {name: 'Choose a shorter range'}).click();
  assert.deepEqual([await page.getByLabel('Range', {exact: true}).inputValue(), await page.evaluate(() => document.activeElement.dataset.log)], ['custom', 'from']);
  cut = null;
  source.add(4);
  const loaded = await loads(page);
  await banner.getByRole('button', {name: 'Load from ' + short(next)}).click();
  await settled(page, loaded);
  assert.equal((await state(page)).rows, 4, 'Load from did not replace the rows with those behind them');
  assert.ok(lastRange(page).getAll('after').length, 'Load from did not go on behind the last row');
  await banner.getByText(/The rest of the range is not loaded/).waitFor({state: 'detached'});
  await banner.getByRole('button', {name: 'Choose a shorter range'}).waitFor({state: 'detached'});
  // A range with a fixed end ends Follow and does not offer it.
  await followButton(page).click();
  assert.equal(await followButton(page).getAttribute('aria-pressed'), 'true');
  const fixed = await loads(page);
  await page.getByLabel('Range', {exact: true}).selectOption('custom');
  await page.getByLabel('Start', {exact: true}).fill(wall(Date.now() - 2 * HOUR));
  await page.getByLabel('End', {exact: true}).fill(wall(Date.now() - HOUR));
  await settled(page, fixed);
  assert.deepEqual([await followButton(page).getAttribute('aria-pressed'), await followButton(page).isEnabled()], ['false', false]);
  await page.getByLabel('End', {exact: true}).fill('');
  await settled(page, fixed + 1);
  assert.equal(await followButton(page).isEnabled(), true, 'Follow is not offered for a range without an end');
  await t.sideways(page);
  await page.close();
}

// F11 and what the end of a range says: the log cannot be written, a note, damaged lines.
async function yellowFlow(t, width, run) {
  const page = await logsPage(t, width);
  const since = Date.now() - 3 * HOUR;
  page.serve('info', real => ({...real, log: {...real.log, writable: false, error: 'no space left on device', since: new Date(since).toISOString()}}));
  const lines = many(run.id, 10, Date.now() - 10 * MINUTE);
  page.serve('range', () => body(stateLine(run.id, {started: 0, finished: 0}), lines, endLine(lines, {damaged: 1, note: 'Log files were removed while this was loaded'})));
  await page.goto(t.url + '#activity');
  await settled(page);
  const banner = page.locator('[data-area=banner]');
  await banner.getByText('NightAgent cannot write its log since ' + short(since) + ': no space left on device').waitFor();
  await banner.getByText('Log files were removed while this was loaded').waitFor();
  await banner.getByText('1 damaged line was skipped.').waitFor();
  await t.sideways(page);
  await t.shot(page, 'logs-list-yellow-' + width);
  await page.close();
}

// F9: these rows as CSV and JSON lines from the browser; the whole range and a run from the server.
async function downloads(t, width, run) {
  const page = await logsPage(t, width);
  const start = Date.now() - 50 * MINUTE;
  const lines = mixed([RUN, run.id], start);
  const items = lines.map(line => JSON.parse(line));
  page.serve('range', () => JSON.stringify({state: {runs: [{run: RUN, started: start, finished: start + HOUR}, {run: run.id, started: start + 1, finished: start + HOUR}], steps: []}}) + '\n' + lines.join('\n') + '\n' + endLine(lines) + '\n');
  await page.goto(t.url + '#activity');
  await settled(page);
  await listed(page, 300);
  await page.locator('[data-area=list]').getByLabel('Search the rows').fill('HYPERLINK');
  const wanted = items.filter(item => item.message.includes('HYPERLINK'));
  await listed(page, wanted.length);
  const menuButton = page.getByLabel('Download this range');
  // The menu opens at once, also while a query holds the database, and fits the
  // screen; the runs as ZIP come when the query has ended.
  await page.evaluate(timeout => {
    window.slowDone = false;
    window.slow = logsDB.query('with recursive r(n) as (select 1 union all select n + 1 from r where n < 15000000) select count(*) from r', {owner: 'sql', timeout})
      .finally(() => { window.slowDone = true; });
  }, limit(60000));
  await menuButton.click();
  await page.getByRole('menuitem', {name: 'These rows as CSV'}).waitFor({timeout: limit(2000)});
  assert.equal(await page.evaluate(() => window.slowDone), false, 'the query ended before the menu was seen, so this proves nothing');
  await page.getByRole('menuitem', {name: 'Run ' + RUN + ' as ZIP'}).waitFor({timeout: limit(60000)});
  const outside = await page.getByRole('menuitem').evaluateAll(items => items.filter(item => {
    const box = item.getBoundingClientRect();
    return box.left < 0 || box.right > innerWidth;
  }).map(item => item.textContent));
  assert.deepEqual(outside, [], 'menu items stick out of the screen at ' + width + ' pixels');
  await page.keyboard.press('Escape');
  await page.evaluate(() => window.slow);
  const save = async name => {
    await menuButton.click();
    const [file] = await Promise.all([page.waitForEvent('download'), page.getByRole('menuitem', {name}).click()]);
    return {name: file.suggestedFilename(), text: await readFile(await file.path(), 'utf8')};
  };
  const csv = await save('These rows as CSV');
  assert.match(csv.name, /^nightagent-rows-\d{8}-\d{4}\.csv$/);
  const csvLines = csv.text.trimEnd().split('\r\n');
  assert.equal(csvLines.length, wanted.length + 1);
  assert.equal(csvLines[0].split(',')[0], 'id');
  assert.ok(csvLines.slice(1).every(line => line.includes(',"\'=HYPERLINK(""http://example.invalid"")",')), 'a cell that begins with = has no leading quote:\n' + csvLines[1]);
  const jsonl = await save('These rows as JSON lines');
  const rows = jsonl.text.trimEnd().split('\n').map(line => JSON.parse(line));
  assert.deepEqual(rows.map(row => row.message), wanted.map(item => item.message));
  await menuButton.click();
  const range = (await state(page)).range;
  const href = name => page.getByRole('menuitem', {name}).getAttribute('href');
  for (const [name, format] of [['The whole range as JSON lines', 'jsonl'], ['The whole range as plain text', 'text']]) {
    const address = new URL(await href(name), t.url);
    assert.equal(address.pathname, new URL('api/logs/download', t.url).pathname);
    assert.deepEqual([address.searchParams.get('format'), Date.parse(address.searchParams.get('from')), Date.parse(address.searchParams.get('to')), address.searchParams.get('app')],
      [format, Number(range.from), Number(range.to), '1']);
  }
  assert.equal(new URL(await href('Run ' + run.id + ' as ZIP')).searchParams.get('run'), run.id);
  assert.equal(new URL(await href('Run ' + RUN + ' as ZIP')).searchParams.get('run'), RUN);
  // By keyboard: Down moves, Escape closes and gives the focus back.
  await page.keyboard.press('ArrowDown');
  assert.equal(await page.evaluate(() => document.activeElement.textContent), 'These rows as JSON lines');
  await page.keyboard.press('Escape');
  assert.equal(await page.getByRole('menu').isVisible(), false);
  assert.equal(await page.evaluate(() => document.activeElement.dataset.log), 'download');
  await t.sideways(page);
  await page.close();
}

module.exports = {followFlow, yellowFlow, downloads};
