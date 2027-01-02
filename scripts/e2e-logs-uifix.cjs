'use strict';

const assert = require('node:assert/strict');
const {writeFile} = require('node:fs/promises');
const path = require('node:path');
const {expectCount, until} = require('./e2e-locator.cjs');
const {settled, loads} = require('./logs-list-flows-common.cjs');

const STEP = '1a-filter.md';
const UI_PRIVATE = 'Browser-only filter record';
const UI_SAFE = 'Error in the page';

async function run(t) {
  const page = await t.page({width: 1440});
  await writeFile(path.join(t.share, 'inbox', STEP), '# Logs filter check\n\nFinish normally.\n');
  const startedResponse = await fetch(t.url + 'api/runs', {
    method: 'POST',
    headers: {'Content-Type': 'application/json'},
    body: '{}',
  });
  assert.equal(startedResponse.status, 201);
  const started = await startedResponse.json();
  await page.goto(t.url + '#prompts');
  await page.getByRole('heading', {name: 'Prompts', exact: true}).waitFor();
  await until('the run ' + started.id + ' to finish', () =>
    page.evaluate(
      async ({baseURL, runID}) => {
        const status = await (await fetch(baseURL + 'api/status')).json();
        const found = status.runs?.find((item) => item.id === runID);
        return found?.finished && !found.finished.startsWith('0001-');
      },
      {baseURL: t.url, runID: started.id},
    ),
  );

  const uiSent = page.waitForResponse(
    (response) =>
      response.url().endsWith('/api/logs/ui') &&
      response.request().method() === 'POST' &&
      response.status() === 204,
  );
  await page.evaluate((message) => {
    window.dispatchEvent(new ErrorEvent('error', {message}));
  }, UI_PRIVATE);
  await uiSent;

  await page.goto(t.url + '#activity');
  await settled(page);
  const uiRow = page.locator('.logs-row', {
    has: page.locator('.logs-event', {hasText: 'ui.error'}),
  });
  const uiMessage = uiRow.locator('.logs-message').filter({hasText: UI_SAFE});
  await uiMessage.waitFor();
  assert.match(await uiMessage.innerText(), new RegExp(`^${UI_SAFE}(?:\\s|$)`));
  const uiRecord = await page.evaluate(() =>
    logsDB
      .query(
        "select event, message, origin from logs where event = 'ui.error' order by ts desc limit 1",
        {owner: 'page'},
      )
      .then((answer) => answer.rows[0]),
  );
  assert.deepEqual(uiRecord, ['ui.error', UI_SAFE, 'ui']);
  const loadedRows = await page.evaluate(() =>
    logsDB.query('select * from logs', {owner: 'page'}).then((answer) => answer.rows),
  );
  assert.equal(
    JSON.stringify(loadedRows).includes(UI_PRIVATE),
    false,
    'private error text reached the loaded rows',
  );

  // Run, Step, Source and Events are one kind of button, with the search field's height, radius and border.
  const list = page.locator('[data-area=list]');
  const runSelect = list.getByLabel('Run', {exact: true});
  const stepSelect = list.getByLabel('Step', {exact: true});
  const styles = await list.locator('[data-pick], [data-log=search]').evaluateAll((controls) =>
    controls.map((element) => {
      const style = getComputedStyle(element);
      return {height: style.height, radius: style.borderRadius, border: style.borderColor};
    }),
  );
  assert.equal(styles.length, 5);
  for (const style of styles) assert.deepEqual(style, styles[4]);
  await runSelect.selectOption(started.id);
  assert.equal(await runSelect.inputValue(), started.id);
  await stepSelect.selectOption(`${started.id}/${STEP}`);
  assert.equal(await stepSelect.inputValue(), `${started.id}/${STEP}`);
  assert.equal(await runSelect.inputValue(), started.id, 'choosing Step lost its Run');

  // A preset survives a reload through the address, while Custom alone reveals Start and End.
  const range = page.getByLabel('Range', {exact: true});
  await expectCount(page.getByLabel('Start', {exact: true}), 0);
  await expectCount(page.getByLabel('End', {exact: true}), 0);
  let before = await loads(page);
  await range.selectOption('hour');
  await settled(page, before);
  await page.waitForFunction(() => location.hash.includes('range=hour'));
  await page.reload();
  await settled(page);
  assert.equal(await page.getByLabel('Range', {exact: true}).inputValue(), 'hour');
  await page.getByLabel('Range', {exact: true}).selectOption('custom');
  await page.getByLabel('Start', {exact: true}).waitFor();
  await page.getByLabel('End', {exact: true}).waitFor();

  // UI off hides browser records and the address keeps that source choice.
  await uiMessage.waitFor();
  const ui = page.locator('[data-source=ui]');
  await ui.waitFor();
  assert.equal(await ui.getAttribute('aria-pressed'), 'true');
  before = await loads(page);
  await ui.click();
  await settled(page, before);
  assert.equal(await ui.getAttribute('aria-pressed'), 'false');
  await uiMessage.waitFor({state: 'detached'});
  assert.match(new URL(page.url()).hash, /sources=system,agent/);
  await page.reload();
  await settled(page);
  const reloadedUI = page.locator('[data-source=ui]');
  await reloadedUI.waitFor();
  assert.equal(await reloadedUI.getAttribute('aria-pressed'), 'false');
  await expectCount(uiMessage, 0);

  await t.sideways(page);
  await page.close();
}

module.exports = {
  settings: {folders: {schedule_by_name: true}},
  run,
};
