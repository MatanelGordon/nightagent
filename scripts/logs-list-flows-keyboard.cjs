'use strict';

// Flow 6 of the part list: the page by keyboard alone, the step page's line about
// cut or removed output (spec 7.3), and F1 on the night fixture.

const assert = require('node:assert/strict');
const {readFile} = require('node:fs/promises');
const path = require('node:path');
const {STEP, MINUTE, HOUR, sessionRow, stateLine, body, json, logsPage, state, loads, settled, lastRange, listed, mixed, RUN, A, detailsOf, reveal, followButton, number} = require('./logs-list-flows-common.cjs');

async function keyboard(t, width, run) {
  const phone = width < 621;
  const page = await logsPage(t, width);
  const lines = mixed([RUN, run.id], Date.now() - 50 * MINUTE);
  page.serve('range', () => body(stateLine(RUN, {started: 0, finished: 0}), lines));
  await page.goto(t.url + '#logs');
  await settled(page);
  await listed(page, 300);
  const at = () => page.evaluate(() => {
    const element = document.activeElement;
    return {log: element.dataset.log || '', id: element.dataset.id || '', text: element.textContent.trim(), tag: element.tagName, label: element.getAttribute('aria-label') || ''};
  });
  // Presses key until test holds. On failure it names the step and the last elements reached.
  const tabTo = async (test, key = 'Tab', goal = '') => {
    const trail = [];
    for (let i = 0; i < 80; i++) {
      const focus = await at();
      trail.push([focus.tag, focus.log || focus.id || focus.label || focus.text.slice(0, 24)].filter(Boolean).join(' '));
      if (await test(focus)) return;
      await page.keyboard.press(key);
    }
    assert.fail('the keyboard did not get there at ' + width + ' pixels: ' + goal + ' by ' + key + '; last reached: ' + trail.slice(-10).join(' → '));
  };
  // Sources: open, choose all sessions, close with Escape, and the range loads again.
  await tabTo(focus => focus.tag === 'SUMMARY' && focus.text.startsWith('Sources'), 'Tab', 'Sources');
  await page.keyboard.press('Enter');
  await tabTo(async () => (await page.evaluate(() => document.activeElement.dataset.source)) === 'all', 'Tab', 'All sessions');
  let before = await loads(page);
  await page.keyboard.press('Space');
  await page.keyboard.press('Escape');
  await settled(page, before);
  assert.equal(lastRange(page).get('steps'), 'all');
  assert.equal((await at()).tag, 'SUMMARY');
  // The search, Problems, and the rows.
  await tabTo(focus => focus.log === 'search', 'Tab', 'the search');
  await page.keyboard.type('number 1');
  await listed(page, lines.filter(line => JSON.parse(line).message.includes('number 1')).length);
  await tabTo(focus => focus.text === 'Problems', 'Tab', 'Problems');
  await page.keyboard.press('Enter');
  const problems = lines.map(line => JSON.parse(line)).filter(item => item.message.includes('number 1') && ['error', 'warn'].includes(item.level));
  assert.ok(problems.length > 0);
  await listed(page, problems.length);
  await page.keyboard.press('Enter');
  await listed(page, lines.filter(line => JSON.parse(line).message.includes('number 1')).length);
  await tabTo(focus => !!focus.id, 'Tab', 'a row');
  const first = (await at()).id;
  await page.keyboard.press('ArrowDown');
  await page.waitForFunction(id => document.activeElement.dataset.id && document.activeElement.dataset.id !== id, first);
  const second = (await at()).id;
  await page.keyboard.press('Enter');
  await detailsOf(page).waitFor();
  if (phone) {
    assert.equal((await at()).text, '← Back');
    await page.keyboard.press('Enter');
  } else {
    await page.keyboard.press('Escape');
  }
  await detailsOf(page).waitFor({state: 'hidden'});
  await page.waitForFunction(id => document.activeElement.dataset.id === id, second);
  await page.keyboard.press('Home');
  await page.waitForFunction(id => document.activeElement.dataset.id === id, first);
  // Follow and Download are reached and work from the keyboard too.
  await tabTo(focus => focus.log === 'follow', 'Shift+Tab', 'Follow');
  await page.keyboard.press('Enter');
  assert.equal(await followButton(page).getAttribute('aria-pressed'), 'true');
  await page.keyboard.press('Enter');
  assert.equal(await followButton(page).getAttribute('aria-pressed'), 'false');
  await t.sideways(page);
  await page.close();
}

// The step page says when and why the output of a step was cut or removed (spec 7.3).
async function stepPage(t, width, run) {
  const page = await logsPage(t, width);
  let output = {state: 'cut', at: new Date(Date.now() - HOUR).toISOString(), limit_mb: 200};
  page.serve('status', status => ({...status, runs: status.runs.map(item => item.id !== run.id ? item : {...item, steps: item.steps.map(step => ({...step, output}))})}));
  await page.route(url => url.pathname.endsWith('/api/runs/' + run.id), async route => {
    const real = await (await route.fetch()).json();
    await route.fulfill({status: 200, contentType: 'application/json', body: json({...real, steps: real.steps.map(step => ({...step, output}))})});
  });
  await page.goto(t.url + '#step/' + run.id + '/' + STEP);
  const facts = page.locator('#detail-facts');
  await facts.getByText(/^Stored up to 200 MB of an attempt, cut on .+$/).waitFor();
  output = {state: 'removed', at: new Date(Date.now() - HOUR).toISOString(), keep_days: 7};
  await facts.getByText(/^Removed after 7 days, on .+$/).waitFor();
  await t.sideways(page);
  await page.close();
}

// F1 on the night of the fixture: Problems, the failed step, its failed command.
async function night(t, width) {
  const page = await logsPage(t, width);
  const fixture = await readFile(path.join(t.root, 'testdata', 'logs', 'range.jsonl'), 'utf8');
  const records = fixture.trim().split('\n').map(line => JSON.parse(line)).filter(item => item.ref);
  const failed = records.find(item => item.event === 'step.failed' && item.step === A);
  const session = [];
  for (let i = 0; i < 8; i++) {
    session.push(JSON.stringify(sessionRow(failed.run, A, 5000 + i, failed.ts - (10 - i) * 1000, i === 5 ?
      {level: 'warn', event: 'session.tool_failed', message: 'Bash failed (exit 1): npm test', data: {attempt: 4, tool: 'Bash', input: 'npm test', exit_code: 1}} : {})));
  }
  page.serve('range', url => url.searchParams.getAll('step').includes(failed.run + '/' + A) ? body(fixture.split('\n')[0], session) : fixture);
  await page.goto(t.url + '#logs');
  await settled(page);
  let before = await loads(page);
  await page.getByLabel('Range', {exact: true}).selectOption('custom');
  await page.getByLabel('From', {exact: true}).fill('2026-12-17T08:00');
  await page.getByLabel('To', {exact: true}).fill('2026-12-19T12:00');
  await settled(page, before);
  assert.equal(lastRange(page).get('from'), '2026-12-17T06:00:00.000Z');
  await page.getByText(new RegExp('^' + number(records.length) + ' rows · loaded')).waitFor();
  const list = page.locator('[data-area=list]');
  await list.getByRole('button', {name: 'Problems'}).click();
  const problems = records.filter(item => ['error', 'warn'].includes(item.level)).sort((a, b) => b.ts - a.ts);
  await listed(page, problems.length);
  const newest = await list.locator('[role=row][data-id]').first().locator('.logs-event').innerText();
  assert.equal(newest, problems[0].event, 'the newest problem is not on top');
  await (await reveal(page, failed.message)).click();
  const details = detailsOf(page);
  await details.getByText(failed.data.err).first().waitFor();
  await details.getByText('What to do: ').waitFor();
  // The fixture may hold the session already (page-reader's range.jsonl); then nothing is asked for.
  const loaded = records.filter(item => item.event === 'session.tool_failed' && item.run === failed.run && item.step === A).length;
  const requests = page.seen.ranges.length;
  await details.getByRole('button', {name: 'Failed commands of this step'}).click();
  await list.getByText(new RegExp('^The ' + (loaded > 1 ? loaded + ' commands' : 'command') + ' that failed in the session of 02a-refactor\\.')).waitFor();
  await listed(page, loaded || 1);
  assert.equal(page.seen.ranges.length - requests, loaded ? 0 : 1, 'the session was asked for ' + (loaded ? 'although it was loaded' : 'not at all'));
  const row = list.locator('[role=row][data-id]', {hasText: 'npm test'}).first();
  assert.equal(await row.locator('.logs-event').innerText(), 'session.tool_failed');
  await page.waitForFunction(() => document.activeElement?.closest?.('[role=row]'));
  await t.sideways(page);
  await t.shot(page, 'logs-list-night-' + width);
  await page.close();
}

module.exports = {keyboard, stepPage, night};
