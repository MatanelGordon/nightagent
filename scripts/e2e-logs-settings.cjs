'use strict';

// The Logs tab of Settings and the log folder, against the real service. See scripts/e2e-logs.cjs.

const assert = require('node:assert/strict');
const {readFile} = require('node:fs/promises');

const TABS = ['Schedule', 'Budget & retries', 'Chains & Git', 'Harness', 'Claude setup', 'Report model', 'Logs', 'Recurring prompts', 'Folders', 'Server'];
const LOG_KEYS = ['logs.level', 'logs.file_mb', 'logs.keep_days', 'logs.total_mb', 'logs.step_max_mb', 'logs.step_keep_days', 'logs.chat_context', 'logs.chat_rounds', 'logs.chat_template'];
const SAVED = 'Settings saved.';
const RESTART = 'Settings saved. Restart NightAgent to apply listener or path changes.';
const MAX_TAB_PRESSES = 40;

async function values(t) {
  const response = await fetch(t.url + 'api/settings');
  assert.equal(response.status, 200);
  return (await response.json()).values;
}

async function settingsPage(t, width) {
  const page = await t.page({width});
  await page.goto(t.url + '#settings');
  await page.getByRole('heading', {name: 'Settings', exact: true}).waitFor();
  const tab = name => page.getByRole('tab', {name, exact: true});
  const opened = async name => {
    assert.deepEqual(await page.locator('[role=tab][aria-selected=true]').allInnerTexts(), [name]);
    assert.equal(await page.getByRole('tabpanel').count(), 1, 'more than one section shows');
  };
  const field = key => page.locator('[data-key="' + key + '"]');
  const focused = key => field(key).evaluate(element => element === document.activeElement);
  const notice = () => page.locator('#notice span').innerText();
  const save = async expected => {
    await page.getByRole('button', {name: 'Save settings'}).click();
    await page.locator('#notice').getByText(expected, {exact: true}).waitFor();
  };
  return {page, tab, opened, field, focused, notice, save};
}

// Every tab opens as before, and the Logs tab has every setting of the log, each with its "i".
async function tabs(t, width) {
  const {page, tab, opened, field} = await settingsPage(t, width);
  assert.deepEqual(await page.getByRole('tab').allInnerTexts(), TABS);
  for (const name of TABS) {
    await tab(name).click();
    await opened(name);
    const fields = page.locator('[data-key]:visible');
    assert.equal(await page.getByRole('button', {name: /^About /}).count(), await fields.count(), name + ' has a setting without an "i"');
    await t.sideways(page);
  }
  await tab('Logs').click();
  assert.deepEqual(await page.locator('[data-key]:visible').evaluateAll(inputs => inputs.map(input => input.dataset.key)), LOG_KEYS);
  await tab('Folders').click();
  assert.ok(await field('folders.logs').isVisible(), 'the Folders tab has no log folder');
  const texts = await page.locator('[data-key^="logs."], [data-key="folders.logs"]').evaluateAll(inputs =>
    inputs.map(input => [input.dataset.key, document.getElementById(input.getAttribute('aria-describedby'))?.textContent || '']));
  assert.equal(texts.length, LOG_KEYS.length + 1);
  for (const [key, text] of texts) assert.ok(text.length >= 20, key + ' has no "i" text');
  const shown = await values(t);
  assert.deepEqual(LOG_KEYS.map(key => shown.logs[key.split('.')[1]]), ['info', 10, 30, 200, 200, 7, 16000, 8, 'templates/logs-chat.txt']);
  assert.equal(shown.folders.logs, 'logs');
  await page.context().close(); // an open page would poll the service while the part restarts it
}

// A refused value opens its tab and stays in focus. The level needs no restart, the folder does.
async function saves(t, width) {
  const {page, tab, opened, field, focused, notice, save} = await settingsPage(t, width);
  await tab('Logs').click();
  await field('logs.file_mb').fill('0');
  await tab('Server').click();
  await page.getByRole('button', {name: 'Save settings'}).click();
  await page.locator('#notice').getByText(/^logs\.file_mb must be/).waitFor();
  await opened('Logs');
  assert.ok(await focused('logs.file_mb'), 'the refused file size is not in focus');
  assert.match(await notice(), /^logs\.file_mb must be from 1 to 100$/);
  await field('logs.file_mb').fill('10');
  await field('logs.level').fill('debug');
  await save(SAVED);
  assert.equal(await page.locator('#restart-note').count(), 0, 'the level asks for a restart');
  assert.equal((await values(t)).logs.level, 'debug');
  assert.match(await readFile(t.config, 'utf8'), /level: debug/);
  await tab('Folders').click();
  await field('folders.logs').fill('other-logs');
  await save(RESTART);
  await page.locator('#restart-note').waitFor();
  assert.equal((await values(t)).folders.logs, 'other-logs');
  await t.sideways(page);
  await page.context().close();
}

// The same tab by keyboard alone: to the tabs, to Logs, into the level, and save with Enter.
async function keyboard(t, width) {
  const {page, opened, focused} = await settingsPage(t, width);
  for (let i = 0; i < MAX_TAB_PRESSES && !await page.evaluate(() => document.activeElement.matches('[role=tab]')); i++) await page.keyboard.press('Tab');
  await page.keyboard.press('End');
  await opened('Server');
  for (let i = 0; i < 3; i++) await page.keyboard.press('ArrowLeft');
  await opened('Logs');
  for (let i = 0; i < MAX_TAB_PRESSES && !await focused('logs.level'); i++) await page.keyboard.press('Tab');
  assert.ok(await focused('logs.level'), 'the keyboard does not reach the level');
  await page.keyboard.press('End');
  for (let i = 0; i < 'info'.length; i++) await page.keyboard.press('Backspace');
  await page.keyboard.type('warn');
  await page.keyboard.press('Enter');
  await page.locator('#notice').getByText(SAVED, {exact: true}).waitFor();
  await opened('Logs');
  assert.equal((await values(t)).logs.level, 'warn');
  await page.context().close();
}

module.exports = {
  async run(t) {
    t.allow(/status of 400/); // the refused file size
    for (const width of [1440, 390]) {
      await tabs(t, width);
      await keyboard(t, width);
      await saves(t, width);
      await t.restart(); // the settings file as it was, for the other width
    }
  }
};
