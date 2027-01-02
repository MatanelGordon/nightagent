'use strict';

// Settings coverage used by the logs browser partition against the real service.

const assert = require('node:assert/strict');
const {access, mkdtemp, readFile, realpath} = require('node:fs/promises');
const path = require('node:path');

const SECTIONS = ['Working hours', 'Appearance', 'Budget & retries', 'Harness', 'LLM models', 'Activity', 'Schedules', 'Folders & history', 'Server', 'Sources', 'Projects', 'Assistant instructions', 'Connect an AI'];
const LOG_KEYS = ['logs.level', 'logs.file_mb', 'logs.keep_days', 'logs.total_mb', 'logs.step_max_mb', 'logs.step_keep_days', 'logs.chat_context', 'logs.chat_rounds', 'logs.chat_template'];

async function values(t) {
  const response = await fetch(t.url + 'api/settings');
  assert.equal(response.status, 200);
  return (await response.json()).values;
}

async function settingsPage(t, width) {
  const page = await t.page({width});
  await page.goto(t.url + '#settings');
  await page.getByRole('heading', {name:'Settings', exact:true}).waitFor();
  const section = name => page.getByRole('navigation', {name:'Settings sections'}).getByRole('tab', {name, exact:true});
  // On a phone an open section is a page of its own, without the list: its way back shows the list again.
  const back = page.locator('[data-section-back]');
  const open = async name => {
    if (await back.isVisible()) {
      await back.click();
      await section(name).waitFor();
    }
    await section(name).click();
  };
  // The list is hidden behind an open section on a phone, so the mark of the open one is read by its attribute.
  const current = () => page.locator('[role="tab"][aria-current="true"]');
  const opened = async name => {
    assert.deepEqual(await current().evaluateAll(tabs => tabs.map(tab => tab.getAttribute('aria-label'))), [name]);
    await page.getByRole('heading', {name, exact:true}).last().waitFor();
    if (width < 620) {
      await back.waitFor();
      assert.equal(await section(name).isVisible(), false, 'the list of sections stays beside the open section on a phone');
    }
  };
  const field = key => page.locator('[data-key="' + key + '"]');
  const save = async () => {
    await page.getByRole('region', {name:'Unsaved changes'}).getByRole('button', {name:'Save', exact:true}).click();
    await page.getByText('Settings saved.', {exact:true}).waitFor();
  };
  return {page, section, open, opened, current, field, save};
}

async function sectionsAndLogs(t, width) {
  const {page, open, opened, current, field} = await settingsPage(t, width);
  const nav = page.getByRole('navigation', {name:'Settings sections'});
  assert.deepEqual(await nav.getByRole('tab').allInnerTexts().then(items => items.map(item => item.split('\n')[0])), SECTIONS);
  assert.equal(await nav.getByRole('tab', {name:'Git', exact:true}).count(), 0);
  for (const name of SECTIONS) {
    await open(name);
    await opened(name);
    const fields = page.locator('[data-key]:visible');
    const labels = await fields.evaluateAll((items) => items.map((item) => {
      const named = item.getAttribute('aria-labelledby');
      const label = named ? document.getElementById(named) : item.id ? document.querySelector(`label[for="${CSS.escape(item.id)}"]`) : null;
      return [item.dataset.key, label?.textContent?.trim() || item.getAttribute('aria-label') || ''];
    }));
    assert.deepEqual(
      labels.filter(([, label]) => !label),
      [],
      name + ' has a setting without a name',
    );
    const help = page.locator(`#panel-${(await current().getAttribute('id')).replace('tab-', '')}`).getByRole('button', {name:/^About /});
    for (let index = 0, count = await help.count(); index < count; index += 1) {
      const button = help.nth(index);
      const title = (await button.getAttribute('aria-label')).replace(/^About /, '');
      await button.click();
      const dialog = page.getByRole('dialog', {name: title, exact: true});
      await dialog.waitFor();
      assert.notEqual((await dialog.innerText()).trim(), '', title + ' has no help text');
      await page.keyboard.press('Escape');
      await dialog.waitFor({state:'detached'});
    }
    await t.sideways(page);
  }
  await open('Working hours');
  const helpButton = page.locator('#panel-schedule').getByRole('button', {name:/^About /}).first();
  const helpTitle = (await helpButton.getAttribute('aria-label')).replace(/^About /, '');
  await helpButton.click();
  const helpDialog = page.getByRole('dialog', {name:helpTitle, exact:true});
  await helpDialog.waitFor();
  const helpText = (await helpDialog.innerText()).trim();
  const metadata = await readFile(t.root + '/web/src/pages/settings/metadata.ts', 'utf8');
  assert.ok(metadata.includes(helpText), 'the shown help text is not in settings metadata');
  await page.keyboard.press('Escape');
  await helpDialog.waitFor({state:'detached'});
  await open('Activity');
  // The settings of the chat are behind Advanced, which is closed at first.
  assert.deepEqual(await page.locator('[data-key]:visible').evaluateAll(inputs => inputs.map(input => input.dataset.key)), LOG_KEYS.slice(0, 6));
  await page.locator('[data-advanced] > summary').click();
  assert.deepEqual(await page.locator('[data-key]:visible').evaluateAll(inputs => inputs.map(input => input.dataset.key)), LOG_KEYS);
  await open('Folders & history');
  await field('folders.logs').waitFor();
  const shown = await values(t);
  assert.deepEqual(LOG_KEYS.map(key => shown.logs[key.split('.')[1]]), ['info', 10, 30, 200, 200, 7, 16000, 8, t.settings().logs.chat_template]);
  assert.equal(shown.folders.logs, 'logs');
  await page.context().close();
}

async function saves(t, width) {
  const {page, open, opened, field, save} = await settingsPage(t, width);
  await open('Activity');
  await field('logs.file_mb').fill('0');
  await open('Server');
  await page.getByRole('region', {name:'Unsaved changes'}).getByRole('button', {name:'Save', exact:true}).click();
  await page.getByRole('alert').getByText(/^logs\.file_mb must be/).waitFor();
  await opened('Activity');
  assert.ok(await field('logs.file_mb').evaluate(element => element === document.activeElement), 'the refused file size is not in focus');
  await field('logs.file_mb').fill('10');
  await field('logs.level').fill('debug');
  await save();
  assert.equal(await page.getByText(/Restart NightAgent/).count(), 0, 'the level asks for a restart');
  assert.equal((await values(t)).logs.level, 'debug');
  assert.match(await readFile(t.config, 'utf8'), /level: debug/);
  await open('Folders & history');
  await field('folders.logs').getByRole('button', {name:/^Change/}).click();
  await field('folders.logs').getByLabel('Folder name', {exact:true}).fill('other-logs');
  await save();
  await page.getByText(/Restart NightAgent/).waitFor();
  assert.equal((await values(t)).folders.logs, 'other-logs');
  await t.sideways(page);
  await page.context().close();
}

async function keyboard(t, width) {
  const {page, section, opened, field} = await settingsPage(t, width);
  await section('Working hours').focus();
  for (let i = 0; i < SECTIONS.indexOf('Activity'); i++) await page.keyboard.press('ArrowDown');
  assert.ok(await section('Activity').evaluate(element => element === document.activeElement), 'the keyboard does not reach Activity');
  await page.keyboard.press('Enter');
  await opened('Activity');
  for (let i = 0; i < 40 && !await field('logs.level').evaluate(element => element === document.activeElement); i++) await page.keyboard.press('Tab');
  assert.ok(await field('logs.level').evaluate(element => element === document.activeElement), 'the keyboard does not reach the level');
  await field('logs.level').fill('warn');
  for (let i = 0; i < 40 && !await page.getByRole('button', {name:'Save', exact:true}).isVisible(); i++) await page.keyboard.press('Tab');
  await page.getByRole('region', {name:'Unsaved changes'}).getByRole('button', {name:'Save', exact:true}).press('Enter');
  await page.getByText('Settings saved.', {exact:true}).waitFor();
  assert.equal((await values(t)).logs.level, 'warn');
  await page.context().close();
}

async function note(t) {
  const response = await fetch(t.url + 'api/output-note');
  assert.equal(response.status, 200);
  return response.json();
}

// The note of prompts without a project: no folder means no note, and the editor saves and resets the file.
async function outputNote(t, width) {
  const {page, open, field, save} = await settingsPage(t, width);
  await open('Harness');
  const folder = field('harness.output_dir');
  await folder.waitFor();
  const preview = page.locator('[data-testid="note-preview"]');
  await page.getByText('No output folder is set, so no note is sent. Only a prompt that names its own output_dir gets it.', {exact:true}).waitFor();
  assert.equal((await note(t)).output_dir, '');
  await t.sideways(page);

  const out = await realpath(await mkdtemp(path.join(t.dir, 'night-note-')));
  await folder.fill(out);
  await page.getByText(/^After you save, a prompt without a project/).waitFor();
  await save();
  await page.getByText('A prompt without a project and without a working folder of its own starts with this note:', {exact:true}).waitFor();
  const builtin = await note(t);
  assert.equal(builtin.output_dir, out);
  assert.equal(builtin.is_default, true);
  const told = place => builtin.text.split('{output_dir}').join(place).trim();
  assert.equal((await preview.innerText()).trim(), told(out + '/k7m2x4q5w3hn6tbd'));
  await field('harness.output_per_step').uncheck();
  assert.equal((await preview.innerText()).trim(), told(out));
  await save();
  assert.equal((await values(t)).harness.output_per_step, false);

  const editor = page.getByRole('dialog', {name:'Output note'});
  const box = editor.getByRole('textbox', {name:'Output note'});
  const statusLine = text => page.getByText(text, {exact:true}).waitFor();
  const own = 'Put new files in {output_dir}/night and nowhere else.';
  await page.getByRole('button', {name:'Edit the note', exact:true}).click();
  await box.fill(own);
  await editor.getByRole('button', {name:'Save', exact:true}).click();
  await statusLine('The note is saved. New sessions use it.');
  assert.ok(await page.getByRole('button', {name:'Edit the note', exact:true}).evaluate(element => element === document.activeElement), 'the focus does not return to Edit the note');
  const saved = await note(t);
  assert.equal(saved.text, own);
  assert.equal(saved.is_default, false);
  assert.equal(await readFile(saved.path, 'utf8'), own);
  assert.equal((await preview.innerText()).trim(), own.split('{output_dir}').join(out));

  await page.getByRole('button', {name:'Edit the note', exact:true}).click();
  await box.fill('No folder in this text.');
  await editor.getByRole('alert').getByText(/must contain \{output_dir\}/).waitFor();
  assert.equal(await editor.getByRole('button', {name:'Save', exact:true}).isDisabled(), true, 'Save is on without {output_dir}');
  await t.sideways(page);
  if (width < 620) { // The section was opened from the list, so Back would return there.
    await page.evaluate(() => window.history.back());
    await page.getByRole('alertdialog', {name:'Discard what you typed?'}).getByRole('button', {name:'Keep editing', exact:true}).click();
    assert.equal(await box.inputValue(), 'No folder in this text.');
  }
  await editor.getByRole('button', {name:'Cancel', exact:true}).click();
  await page.getByRole('alertdialog', {name:'Discard what you typed?'}).getByRole('button', {name:'Discard', exact:true}).click();
  await editor.waitFor({state:'detached'});
  assert.equal((await note(t)).text, own);

  await page.getByRole('button', {name:'Edit the note', exact:true}).click();
  await editor.getByRole('button', {name:'Reset to default', exact:true}).click();
  await page.getByRole('alertdialog', {name:'Reset the output note?'}).getByRole('button', {name:'Reset to default', exact:true}).click();
  await statusLine('The built-in text is used again.');
  const reset = await note(t);
  assert.equal(reset.is_default, true);
  assert.equal(reset.text, builtin.text);
  await assert.rejects(access(saved.path), 'the file of the note is still there');
  await t.sideways(page);

  await folder.fill('');
  await field('harness.output_per_step').check();
  await save();
  await page.getByText('No output folder is set, so no note is sent. Only a prompt that names its own output_dir gets it.', {exact:true}).waitFor();
  assert.equal((await values(t)).harness.output_dir, '');
  assert.equal((await note(t)).output_dir, '');
  await page.context().close();
}

module.exports = {
  async run(t) {
    t.allow(/status of 400/);
    for (const width of [1440, 390]) {
      await sectionsAndLogs(t, width);
      await keyboard(t, width);
      await saves(t, width);
      await outputNote(t, width);
      await t.restart();
    }
  }
};
