'use strict';

// Flow 4 of the part list: the details of a row and their buttons (F1, F2, F4,
// A10, A18).

const assert = require('node:assert/strict');
const {STEP, MINUTE, HOUR, record, sessionRow, body, logsPage, state, loads, settled, lastRange, listed, STEPS, RUN, A, B, D, stepOf, rowByText, detailsOf, reveal, focusedId, whenText} = require('./logs-list-flows-common.cjs');
const {limit} = require('./e2e-time.cjs');

// A failed step with a failed command (A), one without (B), a retried step of
// the real run whose session was removed, and a session row without its own
// time of a step that began before the range (D).
function detailData(real, start) {
  const at = k => start + k * 1000;
  const lines = [];
  for (let i = 0; i < 30; i++) lines.push(JSON.stringify(record(RUN, i, at(i * 20), {step: STEPS[i % 3], message: 'Plain record number ' + i})));
  const failed = (i, step, k) => record(RUN, i, at(k), {level: 'error', event: 'step.failed', step, message: stepOf(step) + ' failed after 4 attempts: the harness reported: tests failed',
    data: {cause: 'attempt', phase: 'run', exit_code: 1, attempts: 4, err: 'the harness reported: tests failed', last_lines: ['> npm test', 'Error: Cannot find module ./legacy-cart']}});
  lines.push(JSON.stringify(sessionRow(RUN, D, 900, at(290), {message: 'Bash: ls -la', exact: false})));
  lines.push(JSON.stringify(failed(40, A, 300)), JSON.stringify(failed(41, B, 310)));
  lines.push(JSON.stringify(record(real.id, 42, at(320), {level: 'warn', event: 'step.retrying', step: STEP, message: '1a-check will be tried again', data: {cause: 'attempt', attempt: 1, err: 'exit status 1'}})));
  const sessionA = [];
  for (let i = 0; i < 10; i++) {
    sessionA.push(JSON.stringify(sessionRow(RUN, A, i, at(280 + i), i === 6 ?
      {level: 'warn', event: 'session.tool_failed', message: 'Bash failed (exit 1): npm test', data: {attempt: 1, tool: 'Bash', input: 'npm test', exit_code: 1, output: 'Cannot find module ./legacy-cart'}} : {})));
  }
  const sessionB = [];
  for (let i = 0; i < 30; i++) sessionB.push(JSON.stringify(sessionRow(RUN, B, 100 + i, at(i + 0.5))));
  const steps = [{step: A, status: 'failed', session: 'cut', started: at(-5), finished: at(300)}, {step: B, status: 'failed', session: 'kept', started: at(-5), finished: at(310)},
    {step: D, status: 'done', session: 'kept', started: Date.now() - 25 * HOUR, finished: at(295)}];
  const stateOf = {state: {runs: [{run: RUN, started: at(-10), finished: at(60), steps: 3, done: 1, failed: 2, other: 0}, {run: real.id, started: at(-10), finished: at(60), steps: 1, done: 1, failed: 0, other: 0}],
    steps: [...steps.map(item => ({run: RUN, chain: 'a', attempts: 4, waits: 0, harness: 'claude', ...item})), {run: real.id, step: STEP, chain: 'a', status: 'done', attempts: 2, session: 'removed', started: at(-5), finished: at(60)}]}};
  return {lines, sessionA, sessionB, state: JSON.stringify(stateOf), steps};
}



// A part of the details that a row does not have is left out, not shown as "null".
async function noNull(details, label) {
  const text = await details.innerText();
  assert.ok(!/\bnull\b/.test(text), 'the details of ' + label + ' show "null":\n' + text);
}

async function detailsFlow(t, width, real) {
  const phone = width < 621;
  const page = await logsPage(t, width, {permissions: ['clipboard-read', 'clipboard-write']});
  const start = Date.now() - 40 * MINUTE;
  const data = detailData(real, start);
  const removedAt = Date.now() - 2 * HOUR;
  page.serve('status', status => ({...status, runs: status.runs.map(run => run.id !== real.id ? run :
    {...run, steps: run.steps.map(step => ({...step, output: {state: 'removed', at: new Date(removedAt).toISOString(), keep_days: 7}}))})}));
  page.serve('range', url => {
    const steps = url.searchParams.getAll('step');
    if (steps.includes(RUN + '/' + A)) return body(data.state, data.sessionA);
    if (steps.includes(RUN + '/' + B)) return body(data.state, data.sessionB);
    return body(data.state, data.lines);
  });
  page.serve('raw', url => ({text: url.searchParams.get('offset') === '0' ? '<b>full</b> ' + url.searchParams.get('view') + ' of the line ' : 'and its end', next: url.searchParams.get('offset') === '0' ? 6000 : 0, total: 6011}));
  await page.goto(t.url + '#activity');
  await settled(page);
  await page.evaluate(() => {
    logsPage.register('sql', {show: input => { window.shownSql = input; }});
    logsPage.register('ask', {show: input => { window.asked = input; }});
  });
  await listed(page, data.lines.length);
  const list = page.locator('[data-area=list]');
  const details = detailsOf(page);
  const registry = await page.evaluate(() => logsPage.info.events.find(event => event.name === 'step.failed'));
  // The details of a failed step: meaning, error, exit code, last lines, hint.
  const failedA = {click: async () => (await reveal(page, stepOf(A) + ' failed after')).click()};
  const idA = await (await reveal(page, stepOf(A) + ' failed after')).getAttribute('data-id');
  await failedA.click();
  await details.waitFor();
  // Beside open details the message keeps at least 300 px.
  if (width >= 1100) {
    const message = await page.locator('[role=row][aria-selected=true] .logs-message').evaluate(cell => cell.getBoundingClientRect().width);
    assert.ok(message >= 300, 'the message is ' + message + ' px wide beside the details');
  }
  if (phone) {
    assert.equal(await page.evaluate(() => {
      scrollTo(0, 0); // The switch is above the screen when the row that was clicked is far down.
      const toggle = document.querySelector('[aria-label="Views of Activity"]');
      const panel = document.querySelector('.logs-details');
      const box = toggle.getBoundingClientRect();
      return panel.contains(document.elementFromPoint(box.x + box.width / 2, box.y + box.height / 2));
    }), true, 'the List/SQL switch shows through phone details');
  }
  await details.getByRole('heading', {name: 'step.failed', exact: true}).waitFor();
  await details.getByText(registry.meaning).waitFor();
  await details.getByText('What to do: ' + registry.hints['cause=attempt']).waitFor();
  for (const text of ['exit_code', 'attempts', 'the harness reported: tests failed', 'Error: Cannot find module ./legacy-cart']) await details.getByText(text, {exact: false}).first().waitFor();
  assert.equal(await details.getByRole('link', {name: 'Open step'}).getAttribute('href'), '#step/' + RUN + '/' + A);
  await noNull(details, 'step.failed');
  if (!phone) {
    // The list is lower while details are open; the row stays in view with the focus.
    await page.waitForFunction(() => document.querySelector('[data-area=list] .logs-viewport').clientHeight <= 360);
    await page.waitForFunction(id => document.activeElement?.dataset?.id === id, idA, {timeout: limit(5000)});
    // Up and Down move through the rows, and the details go along.
    assert.equal(await focusedId(page), idA);
    await page.keyboard.press('ArrowDown');
    await page.waitForFunction(id => document.activeElement?.dataset?.id && document.activeElement.dataset.id !== id, idA);
    await details.getByRole('heading', {name: 'step.failed', exact: true}).waitFor({state: 'detached'});
    await page.keyboard.press('ArrowUp');
    await page.waitForFunction(id => document.activeElement?.dataset?.id === id, idA);
    await details.getByRole('heading', {name: 'step.failed', exact: true}).waitFor();
    await page.keyboard.press('Escape');
  } else {
    assert.equal(await page.evaluate(() => document.activeElement?.getAttribute('aria-label')), 'Back');
    await details.getByRole('button', {name: 'Back'}).click();
  }
  await details.waitFor({state: 'hidden'});
  await page.waitForFunction(id => document.activeElement?.dataset?.id === id, idA);
  // Failed commands of this step: the session is added and only its failed command stays.
  await failedA.click();
  const ranges = page.seen.ranges.length;
  await details.getByRole('button', {name: 'Failed commands of this step'}).click();
  await list.getByText('The command that failed in the session of ' + stepOf(A) + '. The session of this step was cut: it reached its limit.').waitFor();
  await listed(page, 1);
  assert.deepEqual(page.seen.ranges.slice(ranges).map(url => url.searchParams.getAll('step')), [[RUN + '/' + A]]);
  await rowByText(page, 'Bash failed (exit 1): npm test').waitFor();
  await page.waitForFunction(() => document.activeElement?.closest?.('[role=row]'));
  await (await reveal(page, 'Bash failed (exit 1): npm test')).click();
  await details.getByText('The command: npm test').waitFor();
  await noNull(details, 'session.tool_failed');
  if (phone) await details.getByRole('button', {name: 'Back'}).click();
  else await page.keyboard.press('Escape');
  await list.getByRole('button', {name: 'Clear filters'}).first().click();
  await listed(page, data.lines.length + data.sessionA.length);
  // A step whose session has no failed command: the last 20 rows of it.
  await (await reveal(page, stepOf(B) + ' failed after')).click();
  await details.getByRole('button', {name: 'Failed commands of this step'}).click();
  await list.getByText('No command failed in this session. Its last 20 rows are shown instead.').waitFor();
  await listed(page, 20);
  const shown = await page.evaluate(async () => (await logsDB.page(0, logsDB.state.shown)).map(row => row.ref));
  assert.deepEqual(shown, data.sessionB.slice(-20).map(line => JSON.parse(line).ref));
  await list.getByRole('button', {name: 'Clear filters'}).first().click();
  const all = data.lines.length + data.sessionA.length + data.sessionB.length;
  await listed(page, all);
  // A session that was removed is said with its reason, and nothing is asked for.
  await page.waitForFunction(([run, step]) => logsPage.info?.step_outputs?.[run + '/' + step], [real.id, STEP]);
  await (await reveal(page, '1a-check will be tried again')).click();
  const gone = 'The session of this step is gone: Removed after 7 days (' + whenText(removedAt) + ').';
  await details.getByText(gone).waitFor();
  const before = page.seen.ranges.length;
  await details.getByRole('button', {name: 'Failed commands of this step'}).click();
  await page.locator('[data-area=banner]').getByText(gone).waitFor();
  assert.equal(page.seen.ranges.length, before, 'a removed session was asked for');
  // Only this event, run and step; Around this moment.
  await failedA.click();
  await details.getByRole('button', {name: 'Only this event'}).click();
  await listed(page, 2);
  await failedA.click();
  await details.getByRole('button', {name: 'Only this step'}).click();
  await listed(page, 1);
  await list.getByRole('button', {name: 'Clear filters'}).first().click();
  await listed(page, all);
  await failedA.click();
  await details.getByRole('button', {name: 'Only this run'}).click();
  await listed(page, all - 1);
  await failedA.click();
  await details.getByRole('button', {name: 'Around this moment'}).click();
  const ts = start + 300 * 1000;
  const around = await page.evaluate(([run, from, to]) => logsDB.query("select count(*) from logs where run = '" + run + "' and ts >= " + from + ' and ts < ' + to).then(answer => answer.rows[0][0]), [RUN, ts - 2 * MINUTE, ts + 2 * MINUTE + 1]);
  assert.ok(around > 1 && around < all, 'the moment covers ' + around + ' of ' + all + ' rows');
  await listed(page, around);
  await list.getByText('Rows from ' + whenText(ts - 2 * MINUTE, true) + ' to ' + whenText(ts + 2 * MINUTE + 1, true)).waitFor();
  if (phone) await failedA.click();
  // Copy as JSON and Ask about this.
  await details.getByRole('button', {name: 'Copy as JSON'}).click();
  await details.getByText('Copied.').waitFor();
  const copied = JSON.parse(await page.evaluate(() => navigator.clipboard.readText()));
  assert.deepEqual([String(copied.id), copied.event, copied.data.exit_code], [idA, 'step.failed', 1]);
  await details.getByRole('button', {name: 'Ask about this'}).click();
  assert.match(await page.evaluate(() => window.asked.text), new RegExp('#' + idA + '\\b'));
  const ask = page.locator('#logs-panel-ask');
  if (phone) {
    await ask.getByRole('button', {name: 'Close Ask'}).click();
    await ask.waitFor({state: 'hidden'});
    await page.waitForFunction(() => document.activeElement?.dataset?.log === 'open-ask');
  } else await page.locator('[data-log-tab=list]').click();
  await list.getByRole('button', {name: 'All times'}).click();
  await list.getByRole('button', {name: 'All times'}).waitFor({state: 'detached'});
  await listed(page, all - 1);
  await list.getByRole('button', {name: 'Clear filters'}).click();
  await listed(page, all);
  assert.equal(await list.getByRole('button', {name: 'Clear filters'}).count(), 0, 'an empty filter offers Clear filters');
  // A row without its own time; its full text and raw line as text.
  const approx = await reveal(page, 'Bash: ls -la');
  assert.match(await approx.locator('.logs-time').innerText(), /^≈ \d\d:\d\d:\d\d$/);
  await approx.click();
  await details.getByText(/^≈ The time of this row is estimated\./).waitFor();
  await details.getByRole('button', {name: 'Full text'}).click();
  const raw = page.locator('.logs-raw');
  await raw.getByText('<b>full</b> text of the line').waitFor();
  await raw.getByRole('button', {name: 'More'}).click();
  await raw.getByText('<b>full</b> text of the line and its end').waitFor();
  assert.equal(await raw.locator('b').count(), 0, 'the full text became HTML');
  await raw.getByRole('button', {name: 'Close raw text'}).click();
  await details.getByRole('button', {name: 'Raw line'}).click();
  await raw.getByText('<b>full</b> line of the line').waitFor();
  const raws = page.seen.raws.map(url => [url.searchParams.get('ref'), url.searchParams.get('view'), url.searchParams.get('offset')]);
  assert.deepEqual(raws.slice(-3), [['s:' + RUN + '/' + D + ':360000:0', 'text', '0'], ['s:' + RUN + '/' + D + ':360000:0', 'text', '6000'], ['s:' + RUN + '/' + D + ':360000:0', 'line', '0']]);
  // Something in front of the service answers with a page of its own: said, not shown as the text.
  const signIn = url => url.pathname.endsWith('/api/logs/raw');
  await page.route(signIn, route => route.fulfill({status: 200, contentType: 'text/html', body: '<html><body>Sign in to continue</body></html>'}));
  await raw.getByRole('button', {name: 'Close raw text'}).click();
  await details.getByRole('button', {name: 'Full text'}).click();
  await raw.getByText('Something in front of NightAgent answered instead, such as a sign-in page.', {exact: true}).waitFor();
  await page.unroute(signIn);
  // A step that began before the range: Load the whole step.
  await details.getByText(/^This step began before the range, at /).waitFor();
  const loaded = await loads(page);
  await details.getByRole('button', {name: 'Load the whole step'}).click();
  await settled(page, loaded);
  const asked = lastRange(page);
  assert.deepEqual([Date.parse(asked.get('from')), asked.getAll('step'), asked.get('app')], [data.steps[2].started - MINUTE, [RUN + '/' + D], '1']);
  await page.waitForFunction(([run, step]) => logsDB.state.shown >= 0 && document.querySelector('[data-area=list] [data-log=step]')?.value === run + '/' + step, [RUN, D]);
  // A row that the filter hides, asked for by another part.
  const hiddenId = await page.evaluate(() => logsDB.query("select id from logs where event = 'step.started' limit 1").then(answer => answer.rows[0][0]));
  await page.evaluate(id => logsPage.showRow(id), hiddenId);
  await details.getByText('The current filter hides this row.').waitFor();
  await details.getByRole('button', {name: 'Clear filters'}).click();
  await details.getByText('The current filter hides this row.').waitFor({state: 'hidden'});
  await t.sideways(page);
  await page.close();
}

module.exports = {detailsFlow};
