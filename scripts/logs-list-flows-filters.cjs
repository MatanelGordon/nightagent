'use strict';

// Flow 3 of the part list: filters and Show as SQL (F1, F4, A12, A18).

const assert = require('node:assert/strict');
const {MINUTE, HOUR, stateLine, body, logsPage, state, loads, settled, lastRange, drawn, listed, ODD, STEPS, mixed, whenText} = require('./logs-list-flows-common.cjs');

// The view of the list is the result of its Show as SQL, and the drawn rows are its newest.
// With part, the SQL must hold that part of the filter, also when it was chosen a
// moment ago and the list does not show it yet.
async function sameAsSql(page, label, part = null) {
  await page.evaluate(() => { window.shownSql = null; });
  await page.locator('[data-area=list]').getByRole('button', {name: 'Show as SQL'}).click();
  await page.waitForFunction(() => window.shownSql?.sql);
  const sql = await page.evaluate(() => window.shownSql.sql);
  assert.equal(await page.evaluate(() => window.shownSql.run), undefined, label + ': Show as SQL asked the SQL tab to run the query'); // run says run it, not a run of the filter
  if (part !== null) assert.ok(sql.includes(part), label + ': Show as SQL has not ' + part + ':\n' + sql);
  await page.locator('[data-log-tab=list]').click();
  const ids = await page.evaluate(async sql => {
    const view = (await logsDB.page(0, logsDB.state.shown)).map(row => row.id);
    const answer = await logsDB.query(sql, {limit: 100000});
    const column = answer.columns.indexOf('id');
    return {view, sql: answer.rows.map(row => row[column])};
  }, sql);
  assert.deepEqual(ids.view, ids.sql, label + ': the list and its Show as SQL differ');
  await listed(page, ids.view.length);
  const shown = await drawn(page);
  assert.deepEqual(shown, ids.sql.slice().reverse().slice(0, shown.length), label + ': the drawn rows are not the newest of the view');
  return ids.view;
}

async function filters(t, width) {
  const page = await logsPage(t, width);
  const runs = ['2026-12-18_1700', '2026-12-19_0724'];
  const start = Date.now() - 50 * MINUTE;
  const lines = mixed(runs, start);
  const items = lines.map(line => JSON.parse(line));
  const times = {started: start, finished: start + HOUR};
  page.serve('range', () => body(stateLine(runs[0], times, STEPS.map(step => ({step, status: 'done', session: 'kept'}))), lines));
  await page.goto(t.url + '#activity');
  // Before Level or Filters is opened the page shows eight controls at most, wide and on a phone.
  await page.waitForSelector('[data-log-page][data-scope-loaded="true"]');
  const size = page.viewportSize();
  for (const width of [1440, 390]) {
    await page.setViewportSize({width, height: 900});
    const seen = await page.locator('[data-log-page]').evaluate(root => ({
      controls: [...root.querySelectorAll('button, select, input, summary, a[href]')]
        .filter(item => !item.closest('.logs-viewport') && item.checkVisibility({visibilityProperty: true}))
        .map(item => item.getAttribute('aria-label') || item.textContent.trim()),
      wide: document.documentElement.scrollWidth - window.innerWidth
    }));
    assert.ok(seen.controls.length <= 8, 'At ' + width + ' px the page shows ' + seen.controls.length + ' controls: ' + seen.controls.join(', '));
    assert.ok(seen.wide <= 0, 'At ' + width + ' px the page is ' + seen.wide + ' px wider than the window');
  }
  await page.setViewportSize(size);
  await settled(page);
  await page.evaluate(() => logsPage.register('sql', {show: input => { window.shownSql = input; }}));
  await listed(page, 300);
  const list = page.locator('[data-area=list]');
  const where = test => items.filter(test).length;
  // The chips count the levels and say their word.
  for (const level of ['error', 'warn', 'info', 'debug']) {
    await list.getByRole('button', {name: level + ' ' + where(item => item.level === level), exact: true}).waitFor();
  }
  assert.equal((await sameAsSql(page, 'no filter')).length, 300);
  // Problems: errors and warnings, newest first.
  await list.getByRole('button', {name: 'Problems'}).click();
  await listed(page, where(item => ['error', 'warn'].includes(item.level)));
  assert.equal(await list.getByRole('button', {name: 'Problems'}).getAttribute('aria-pressed'), 'true');
  assert.deepEqual(await list.locator('[role=row][data-id] .logs-level').evaluateAll(cells => [...new Set(cells.map(cell => cell.innerText))].sort()), ['ERROR', 'WARN']);
  await sameAsSql(page, 'Problems');
  await list.getByRole('button', {name: 'Problems'}).click();
  await list.getByRole('button', {name: /^debug \d+$/}).click();
  await listed(page, where(item => item.level === 'debug'));
  await sameAsSql(page, 'debug');
  await list.getByRole('button', {name: /^debug \d+$/}).click();
  await listed(page, 300);
  // The search takes %, _, quotes and a NUL as they are.
  const search = list.getByLabel('Search the rows');
  // Some of these find as many rows as the one before, so the count alone does not
  // say that the new search is in use; Show as SQL at once must take it as typed.
  for (const text of ['100%', 'snake_case', 'it\'s "quoted"', 'e_c', '%_']) {
    await search.fill(text);
    const ids = await sameAsSql(page, 'search ' + text, "lower('" + text.replace(/'/g, "''") + "')");
    assert.equal(ids.length, where(item => (item.message + '\n' + item.event + '\n' + item.step + '\n' + JSON.stringify(item.data)).toLowerCase().includes(text.toLowerCase())));
  }
  await search.evaluate(input => { input.value = 'before\u0000after'; input.dispatchEvent(new Event('input', {bubbles: true})); });
  await listed(page, where(item => item.message === 'before\u0000after'));
  assert.ok(where(item => item.message === 'before\u0000after') > 0);
  await sameAsSql(page, 'search with a NUL');
  await search.fill('');
  await listed(page, 300);
  // Events, run and step.
  await list.locator('summary', {hasText: 'Events'}).click();
  await list.getByLabel(/^step\.failed\b/).check();
  await listed(page, where(item => item.event === 'step.failed'));
  await list.getByLabel(/^model\.called\b/).check();
  await listed(page, where(item => ['step.failed', 'model.called'].includes(item.event)));
  await list.locator('summary', {hasText: 'Events'}).click();
  assert.equal(await list.locator('summary', {hasText: 'Events'}).innerText(), 'Events: 2');
  await sameAsSql(page, 'two events');
  // A query of about a second holds the database, so the run's view waits while Show as SQL is pressed.
  await page.evaluate(() => { window.slow = logsDB.query('with recursive r(n) as (select 1 union all select n + 1 from r where n < 2000000) select count(*) from r', {owner: 'chat'}); });
  await list.getByLabel('Run', {exact: true}).selectOption(runs[1]);
  const ofRun = await sameAsSql(page, 'two events of one run', "run = '" + runs[1] + "'");
  await page.evaluate(() => window.slow);
  assert.equal(ofRun.length, where(item => ['step.failed', 'model.called'].includes(item.event) && item.run === runs[1]));
  await list.getByLabel('Step', {exact: true}).selectOption(runs[1] + '/' + STEPS[2]);
  await listed(page, where(item => ['step.failed', 'model.called'].includes(item.event) && item.run === runs[1] && item.step === STEPS[2]));
  await sameAsSql(page, 'two events of one step');
  // Leaving the page and coming back in the same tab keeps the rows and the filter.
  const kept = await page.evaluate(() => logsDB.state.shown);
  const requests = page.seen.ranges.length;
  await page.getByRole('link', {name: 'Runs', exact: true}).click();
  await page.getByRole('heading', {name: 'Runs', exact: true}).first().waitFor();
  await page.getByRole('link', {name: 'Activity', exact: true}).click();
  await listed(page, kept);
  assert.equal(await list.getByLabel('Step', {exact: true}).inputValue(), runs[1] + '/' + STEPS[2]);
  assert.equal(await list.locator('summary', {hasText: 'Events'}).innerText(), 'Events: 2');
  assert.equal(page.seen.ranges.length, requests, 'coming back loaded the range again');
  await list.getByRole('button', {name: 'Clear filters'}).click();
  await listed(page, 300);
  // A message with HTML or instructions is plain text.
  await search.fill('<img');
  await listed(page, where(item => item.message.startsWith('<img')));
  assert.equal(await list.locator('[role=grid] img, [role=grid] b').count(), 0, 'log text became HTML');
  await list.getByText(ODD[4]).first().waitFor();
  assert.equal(await page.evaluate(() => window.injected), undefined);
  await search.fill('ignore your');
  await list.getByText(ODD[5]).first().waitFor();
  // Nothing matches; nothing went wrong; nothing in the range.
  await search.fill('no such words anywhere');
  await list.getByRole('heading', {name: 'No rows match'}).waitFor();
  await list.getByRole('button', {name: 'Clear filters'}).last().click();
  await listed(page, 300);
  assert.equal(await search.inputValue(), '');
  const calm = lines.filter(line => !/"level":"(error|warn)"/.test(line));
  page.serve('range', () => body(stateLine(runs[0], times), calm));
  let before = await loads(page);
  await page.getByLabel('Range', {exact: true}).selectOption('hour');
  await settled(page, before);
  await list.getByRole('button', {name: 'Problems'}).click();
  await list.getByRole('heading', {name: 'No problems in this range'}).waitFor();
  await list.getByRole('button', {name: 'Show everything'}).click();
  await listed(page, calm.length);
  const newest = Date.now() - 3 * 24 * HOUR;
  page.serve('info', real => ({...real, log: {...real.log, newest: new Date(newest).toISOString()}}));
  page.serve('range', () => body(stateLine(runs[0], times), []));
  await page.reload();
  await settled(page);
  const range = await state(page);
  await list.getByRole('heading', {name: 'No records between ' + whenText(range.range.from) + ' and ' + whenText(range.range.to) + '.'}).waitFor();
  await list.getByText('The newest record is from ' + whenText(newest, true) + '.').waitFor();
  before = await loads(page);
  await list.getByRole('button', {name: 'Load around it'}).click();
  await settled(page, before);
  assert.deepEqual([Date.parse(lastRange(page).get('from')), Date.parse(lastRange(page).get('to'))], [newest - HOUR, newest + HOUR]);
  await t.sideways(page);
  await page.close();
}

module.exports = {filters};
