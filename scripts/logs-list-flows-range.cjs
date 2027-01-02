'use strict';

// Flows 1 and 2 of the part list: the range and its sources (F3), and the list
// with its scrolling through 200,000 rows (F4, A11).

const assert = require('node:assert/strict');
const {BIG, JUMPS, CAP_PX, MINUTE, HOUR, sleep, partsOf, wall, short, many, stateLine, body, logsPage, streamed, countBytes, bytesRead, state, loads, settled, lastRange, viewport, drawn, listed} = require('./logs-list-flows-common.cjs');
const {limit} = require('./e2e-time.cjs');

const LIST_BUFFER = 30;
const MAX_PAGE_CALLS_PER_JUMP = 2;

// ---- 1. Range and sources (F3) --------------------------------------------------------

async function rangeFlow(t, width, run) {
  const page = await logsPage(t, width);
  await page.addInitScript(countBytes);
  const times = {started: Date.parse(run.started), finished: Date.parse(run.finished)};
  const state0 = stateLine(run.id, times);
  page.serve('range', () => body(state0, many(run.id, 30, Date.now() - 20 * MINUTE)));
  await page.goto(t.url + '#activity');
  await settled(page);
  const preset = page.getByLabel('Range', {exact: true});
  const from = page.getByLabel('Start', {exact: true});
  const to = page.getByLabel('End', {exact: true});
  assert.equal(await preset.inputValue(), 'day');
  let asked;
  assert.deepEqual([await from.count(), await to.count()], [0, 0], 'preset dates are shown before Custom is chosen');
  await page.locator('summary[aria-label="Time zone"]').click();
  const displayZone = await page.getByRole('combobox', {name: 'Time zone'}).inputValue();
  assert.equal(await page.locator('[data-area=range]').getByText(displayZone, {exact: true}).count() > 0, true);
  await page.keyboard.press('Escape');
  // An open Custom range keeps its own address through reload and Back.
  let before = await loads(page);
  await preset.selectOption('custom');
  await from.fill(wall(Date.now() - 2 * HOUR));
  await to.fill('');
  await page.waitForFunction(load => {
    const params = new URLSearchParams(location.hash.split('?')[1]);
    return params.get('range') === 'custom' && params.has('from') && !params.has('to') &&
      logsDB.state.load > load && logsDB.state.range?.to == null && !logsDB.state.loading;
  }, before);
  const openAddress = await page.evaluate(() => location.hash);
  const openParams = new URLSearchParams(openAddress.split('?')[1]);
  assert.equal(openParams.get('range'), 'custom');
  assert.ok(openParams.get('from'));
  assert.equal(openParams.has('to'), false, 'the open end was frozen in the address');
  assert.equal(await page.getByRole('button', {name: 'Follow'}).isEnabled(), true);
  await page.reload();
  await settled(page);
  assert.equal(await page.evaluate(() => location.hash), openAddress, 'reload changed the open Custom address');
  assert.equal(lastRange(page).has('to'), false, 'reload gave the open range an end');
  await page.getByRole('link', {name: 'Runs', exact: true}).click();
  await page.getByRole('heading', {name: 'Runs', exact: true}).first().waitFor();
  await page.goBack();
  await page.waitForFunction(address => location.hash === address && document.querySelector('[data-log-page]')?.dataset.scopeLoaded === 'true', openAddress);
  assert.equal(await page.getByRole('button', {name: 'Follow'}).isEnabled(), true);
  // Last hour: the size first, then the rows, because they are few.
  before = await loads(page);
  const sizes = page.seen.sizes.length;
  await preset.selectOption('hour');
  await settled(page, before);
  asked = lastRange(page);
  assert.equal(Date.parse(asked.get('to')) - Date.parse(asked.get('from')), HOUR);
  assert.equal(page.seen.sizes.length, sizes + 1, 'the size was not asked for first');
  assert.equal(page.seen.sizes.at(-1).searchParams.get('from'), asked.get('from'));
  before = await loads(page);
  await preset.selectOption('week');
  await settled(page, before);
  asked = lastRange(page);
  assert.equal(Date.parse(asked.get('to')) - Date.parse(asked.get('from')), 7 * 24 * HOUR);
  // Start after end, and a range in the future: said at the field, nothing asked.
  const requests = () => page.seen.ranges.length + page.seen.sizes.length;
  const count = requests();
  await preset.selectOption('custom');
  await from.waitFor();
  await from.fill(wall(Date.now() + 2 * HOUR));
  await to.fill('2026-12-18T09:00');
  await from.fill('2026-12-18T10:00');
  await page.getByText('The start must be before the end.').waitFor();
  assert.equal(await from.getAttribute('aria-invalid'), 'true');
  await from.fill(wall(Date.now() + 2 * HOUR));
  await to.fill(wall(Date.now() + 3 * HOUR));
  await page.getByText('This range is in the future.').waitFor();
  assert.equal(requests(), count, 'a wrong range was asked for');
  // A large range: the page asks before it loads.
  page.serve('size', () => ({bytes: 325058560, rows: 180400, sources: [{source: 'app', bytes: 91000, rows: 412}]}));
  const start = Date.now() - 5 * HOUR;
  const rangesBeforeLarge = page.seen.ranges.length;
  await from.fill(wall(start));
  await to.fill(wall(start + 3 * HOUR));
  await page.getByText('About 180,000 rows, 310.0 MB to read on the server.').waitFor();
  assert.equal(await from.getAttribute('aria-invalid'), null);
  assert.equal(page.seen.ranges.length, rangesBeforeLarge, 'a large range was loaded without asking');
  assert.equal(requests(), count + 1, 'a wrong range was asked for before the valid size request');
  const wrong = [...page.seen.ranges, ...page.seen.sizes].filter(url => {
    const [askedFrom, askedTo] = ['from', 'to'].map(name => Date.parse(url.searchParams.get(name)));
    return Number.isFinite(askedFrom) && Number.isFinite(askedTo) && (askedFrom >= askedTo || askedFrom > Date.now() || askedTo > Date.now());
  });
  assert.deepEqual(wrong, [], 'a request carried one of the wrong ranges');
  before = await loads(page);
  await page.locator('[data-area=banner]').getByRole('button', {name: 'Load', exact: true}).click();
  await settled(page, before);
  asked = lastRange(page);
  assert.equal(asked.get('from'), new Date(Date.parse(wall(start) + ':00Z') - offsetOf(start)).toISOString());
  page.serve('size', () => ({bytes: 91000, rows: 412, sources: []}));
  // The three sources begin on, and the last one stays on.
  const system = page.locator('[data-source=system]');
  const ui = page.locator('[data-source=ui]');
  const agent = page.locator('[data-source=agent]');
  assert.deepEqual([await system.getAttribute('aria-pressed'), await ui.getAttribute('aria-pressed'), await agent.getAttribute('aria-pressed')], ['true', 'true', 'true']);
  before = await loads(page);
  await agent.click();
  await settled(page, before);
  assert.deepEqual([lastRange(page).get('app'), lastRange(page).get('ui'), lastRange(page).get('steps')], ['1', '1', null]);
  before = await loads(page);
  await ui.click();
  await settled(page, before);
  assert.equal(await system.getAttribute('aria-disabled'), 'true');
  const requestsBeforeLast = page.seen.ranges.length;
  await system.evaluate(button => button.click());
  before = await loads(page);
  await agent.click();
  await settled(page, before);
  assert.equal(page.seen.ranges.length, requestsBeforeLast + 1, 'clicking the last source sent an extra request');
  assert.deepEqual([lastRange(page).get('app'), lastRange(page).get('steps')], ['1', 'all'], 'the next load did not keep the last source');
  before = await loads(page);
  await system.click();
  await settled(page, before);
  assert.deepEqual([lastRange(page).get('app'), lastRange(page).get('ui'), lastRange(page).get('steps')], [null, null, 'all']);
  assert.equal(await agent.getAttribute('aria-disabled'), 'true');
  before = await loads(page);
  await ui.click();
  await settled(page, before);
  before = await loads(page);
  await system.click();
  await settled(page, before);
  // Last run: a minute before it began to a minute after it ended.
  before = await loads(page);
  await page.evaluate(id => { location.hash = '#activity/run/' + encodeURIComponent(id); }, run.id);
  await settled(page, before);
  asked = lastRange(page);
  assert.deepEqual([Date.parse(asked.get('from')), Date.parse(asked.get('to'))], [times.started - MINUTE, times.finished + MINUTE]);
  // Stop keeps what arrived; Continue brings the rest behind it. The range streams:
  // eight rows, then nothing until Stop.
  const rest = many(run.id, 20, Date.now() - 10 * MINUTE);
  const stream = await streamed(page, (url, response) => {
    if (!url.searchParams.getAll('after').length) response.write(state0 + '\n' + rest.slice(0, 8).join('\n') + '\n');
    else response.end(body(state0, rest.slice(8)));
  });
  try {
    before = await loads(page);
    const read = await page.evaluate(() => window.bytesRead);
    await preset.selectOption('hour');
    for (const deadline = Date.now() + limit(10000); !stream.urls.length; await sleep(20)) assert.ok(Date.now() < deadline, 'the range was not asked for');
    await bytesRead(page, read + Buffer.byteLength(state0 + '\n' + rest.slice(0, 8).join('\n') + '\n')); // the eight rows reached the page
    await page.locator('[data-area=list]').getByRole('button', {name: 'Stop', exact: true}).click(); // under the list, once a load takes longer than a second
    await settled(page, before);
    assert.equal((await state(page)).rows, 8, 'Stop did not keep the rows that arrived');
    const line = page.locator('[data-area=banner]').getByText('Stopped. Loaded up to ' + short(JSON.parse(rest[7]).ts) + '.');
    await line.waitFor();
    await page.locator('[data-area=banner]').getByRole('button', {name: 'Continue'}).click();
    await page.waitForFunction(() => logsDB.state.rows === 20 && logsDB.state.complete);
    assert.deepEqual(stream.urls[1].searchParams.getAll('after'), [JSON.parse(rest[7]).ref], 'Continue did not go on behind the last row that arrived');
    await line.waitFor({state: 'detached'});
  } finally {
    await stream.close();
  }
  // A broken connection: the rows stay, Continue goes on behind the last of each source.
  const all = many(run.id, 50, Date.now() - 30 * MINUTE);
  page.serve('range', url => url.searchParams.getAll('after').length ?
    body(state0, all.filter(item => Number(JSON.parse(item).ref.split(':')[2]) > Number(url.searchParams.get('after').split(':')[2]))) :
    [state0, ...all.slice(0, 30), all[30].slice(0, 40)].join('\n'));
  before = await loads(page);
  await preset.selectOption('day');
  await settled(page, before);
  await page.locator('[data-area=banner]').getByText('Loaded up to ' + short(JSON.parse(all[29]).ts) + '.').waitFor();
  await page.locator('[data-area=banner]').getByRole('button', {name: 'Continue'}).click();
  await page.waitForFunction(() => logsDB.state.rows === 50 && logsDB.state.complete);
  await t.sideways(page);
  await page.close();
}

// The offset of NightAgent's timezone from UTC at a time, in ms.
function offsetOf(ms) {
  const p = partsOf(ms);
  return Date.UTC(+p.year, p.month - 1, +p.day, +p.hour, +p.minute, +p.second) - Math.floor(ms / 1000) * 1000;
}

// ---- 2. The list and its scrolling (F4, A11) -----------------------------------------------

async function scrolling(t, width, big) {
  const page = await logsPage(t, width);
  page.serve('range', () => big.text);
  await page.goto(t.url + '#activity');
  await settled(page);
  await listed(page, BIG);
  const grid = page.getByRole('grid', {name: 'Log rows'});
  assert.equal(await grid.getAttribute('aria-rowcount'), String(BIG + 1));
  assert.equal((await drawn(page))[0], BIG, 'the newest row is not on top');
  const port = viewport(page);
  const geometry = await port.evaluate(element => ({height: element.scrollHeight, row: element.querySelector('[role=row][data-id]').offsetHeight}));
  assert.ok(geometry.height <= CAP_PX, 'the list is ' + geometry.height + ' pixels high');
  assert.ok(geometry.row * BIG > CAP_PX, 'the rows fit below the cap, so the cap is not tested');
  // LogList loads the visible rows plus two BUFFERs. A row-height measurement can trigger one second load,
  // and the DOM contains only that page, so these bounds do not grow with the full row count.
  const jumps = await page.evaluate(async ([count, jumps, buffer]) => {
    const port = document.querySelector('[data-area=list] .logs-viewport');
    const realPage = logsDB.page.bind(logsDB);
    const pageCalls = [];
    logsDB.page = async (from, rows) => {
      const answer = await realPage(from, rows);
      pageCalls.push({asked: rows, returned: answer.length});
      return answer;
    };
    const times = [];
    const wrong = [];
    const work = [];
    for (let i = 0; i < jumps; i++) {
      pageCalls.length = 0;
      const started = performance.now();
      port.scrollTop = Math.random() * (port.scrollHeight - port.clientHeight);
      const top = String(Math.round(port.scrollTop));
      while (port.dataset.drawn !== top) await new Promise(resolve => requestAnimationFrame(resolve));
      times.push(performance.now() - started);
      // The drawn rows are the rows of the view at their places, newest first.
      const rows = [...port.querySelectorAll('[role=row][data-id]')];
      const rowHeight = rows[0].getBoundingClientRect().height;
      const rowLimit = Math.max(12, Math.ceil(port.clientHeight / rowHeight)) + buffer * 2;
      const virtualizerCalls = pageCalls.splice(0);
      work.push({calls: virtualizerCalls.length, asked: Math.max(0, ...virtualizerCalls.map(call => call.asked)), returned: Math.max(0, ...virtualizerCalls.map(call => call.returned)), dom: rows.length, rowLimit});
      const index = Number(rows[0].getAttribute('aria-rowindex')) - 2;
      const want = (await logsDB.page(count - index - rows.length, rows.length)).map(row => row.id).reverse();
      if (JSON.stringify(want) !== JSON.stringify(rows.map(row => Number(row.dataset.id)))) wrong.push(index);
      const box = port.getBoundingClientRect();
      if (!rows.some(row => { const r = row.getBoundingClientRect(); return r.top <= box.top + 1 && r.bottom > box.top; })) wrong.push('no row at the top after ' + index);
    }
    times.sort((a, b) => a - b);
    return {median: times[Math.floor(times.length / 2)], wrong, work};
  }, [BIG, JUMPS, LIST_BUFFER]);
  assert.deepEqual(jumps.wrong, [], 'rows drawn at the wrong place');
  assert.ok(jumps.work.every(item => item.calls <= MAX_PAGE_CALLS_PER_JUMP), 'a jump made too many page calls: ' + JSON.stringify(jumps.work));
  assert.ok(jumps.work.every(item => item.asked <= item.rowLimit && item.returned <= item.rowLimit), 'a page call loaded too many rows: ' + JSON.stringify(jumps.work));
  assert.ok(jumps.work.every(item => item.dom <= item.rowLimit), 'a jump drew too many rows: ' + JSON.stringify(jumps.work));
  console.log('list: ' + JUMPS + ' jumps in ' + BIG + ' rows at ' + width + ' pixels, median ' + jumps.median.toFixed(1) + ' ms');
  // The bottom of the list: the oldest row, whole, also beyond the height of an element.
  await port.evaluate(element => { element.scrollTop = element.scrollHeight; });
  await page.waitForFunction(() => {
    const element = document.querySelector('[data-area=list] .logs-viewport');
    return element?.dataset.drawn === String(Math.round(element.scrollTop));
  });
  await listed(page, BIG);
  const bottom = await port.evaluate(element => {
    const rows = [...element.querySelectorAll('[role=row][data-id]')];
    const last = rows.at(-1);
    return {id: Number(last.dataset.id), index: Number(last.getAttribute('aria-rowindex')), inside: last.getBoundingClientRect().bottom <= element.getBoundingClientRect().bottom + 1};
  });
  assert.deepEqual(bottom, {id: 1, index: BIG + 1, inside: true});
  // Home and End by keyboard.
  await port.evaluate(element => { element.scrollTop = 0; });
  await listed(page, BIG);
  await page.locator('[data-area=list] [role=row][data-id]').first().focus();
  await page.keyboard.press('End');
  await page.waitForFunction(() => document.activeElement?.dataset.id === '1');
  await page.keyboard.press('Home');
  await page.waitForFunction(id => document.activeElement?.dataset.id === String(id), BIG);
  await page.keyboard.press('ArrowDown');
  await page.waitForFunction(id => document.activeElement?.dataset.id === String(id - 1), BIG);
  await t.sideways(page);
  await page.close();
}


function bigData(run) {
  const start = Date.now() - 8 * HOUR;
  const lines = many(run.id, BIG, start);
  return {text: body(stateLine(run.id, {started: start, finished: start + 8 * HOUR}), lines)};
}

module.exports = {rangeFlow, scrolling, bigData};
