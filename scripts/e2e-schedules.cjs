'use strict';

// Recurring prompt scenarios for e2e.cjs, in a desktop and a phone viewport.

const assert = require('node:assert/strict');
const {readFile, rm, writeFile} = require('node:fs/promises');
const path = require('node:path');
const {setTimeout: sleep} = require('node:timers/promises');

async function answer(page, accept, expected, action) {
  const seen = new Promise((resolve, reject) => page.once('dialog', async dialog => {
    try {
      const message = dialog.message();
      await (accept ? dialog.accept() : dialog.dismiss());
      resolve(message);
    } catch (error) { reject(error); }
  }));
  await action();
  assert.match(await seen, expected);
}

async function desktopSchedules({page, goto, heading, shot, scheduled}) {
  const settingsFile = id => path.join(scheduled, id, 'settings.json');
  const save = name => page.getByRole('button', {name, exact:true}).click();
  const saved = () => page.getByText('Schedule saved.').first().waitFor();

  // Create a weekly schedule, starting from the empty list.
  await goto('schedules');
  await page.getByText('No scheduled prompts yet').waitFor();
  await page.getByRole('link', {name:'New schedule'}).first().click();
  await heading('New schedule').waitFor();
  // The skip link must leave the editor working.
  await page.keyboard.press('Tab');
  await page.getByRole('link', {name:'Skip to content'}).press('Enter');
  await save('Create schedule');
  await page.locator('[data-error-for="schedule-name"]').filter({hasText:/./}).waitFor();
  await page.getByLabel('Name', {exact:true}).fill('Monday review');
  assert.equal(await page.locator('[data-error-for="schedule-name"]').textContent(), '');
  assert.equal(await page.getByLabel('Folder ID').inputValue(), 'monday-review');
  await page.getByLabel('prompt.md').fill('---\nmodel: sonnet\n---\n## Review\n\nCheck the **open changes**.');
  await page.getByText('model sonnet').waitFor();
  await page.getByLabel('Repeat').selectOption('weekly');
  await page.getByLabel('Thu').check();
  await page.getByLabel('Local time').fill('08:30');
  await page.getByLabel('Time zone').fill('Asia/Jerusalem');
  await page.waitForFunction(() => document.querySelectorAll('#schedule-preview li').length === 5 && /08:30/.test(document.querySelector('#schedule-preview li').textContent));
  await shot('schedule-edit-desktop');
  await save('Create schedule');
  await heading('Monday review').waitFor();
  await saved();
  await page.getByText('Disabled', {exact:true}).first().waitFor();
  const stored = JSON.parse(await readFile(settingsFile('monday-review'), 'utf8'));
  assert.deepEqual(stored.schedule, {type:'weekly',days:['Monday','Thursday'],at:'08:30'});
  assert.equal(stored.enabled, false);

  // Enabling names the first date before it changes anything.
  await page.getByRole('link', {name:'Skip to content'}).press('Enter');
  await answer(page, true, /next run is due .*08:30/, () => page.getByRole('button', {name:'Enable'}).click());
  await page.getByRole('button', {name:'Disable'}).waitFor();

  // Another editor changes the files while this form is open.
  await page.getByRole('link', {name:'Edit', exact:true}).click();
  await page.getByLabel('Name', {exact:true}).fill('Team review');
  await answer(page, false, /Discard your unsaved changes/, () => goto('tonight'));
  assert.equal(await page.getByLabel('Name', {exact:true}).inputValue(), 'Team review');
  await writeFile(settingsFile('monday-review'), JSON.stringify({...stored,enabled:true,timezone:'UTC'}));
  await save('Save changes');
  await heading('This schedule changed while you were editing').waitFor();
  assert.deepEqual(await page.locator('fieldset.conflict legend').allTextContents(), ['Name','Time zone']);
  await page.getByRole('group', {name:'Name'}).getByLabel('Your draft').check();
  assert.equal(await page.locator('input[type=radio]').first().evaluate(radio => getComputedStyle(radio).appearance), 'auto');
  await shot('schedule-conflict-desktop');
  await page.getByRole('group', {name:'Time zone'}).getByLabel('Saved version').check();
  await page.getByRole('button', {name:'Apply selected changes'}).click();
  await save('Save changes');
  await saved();
  await heading('Team review').waitFor();
  const merged = JSON.parse(await readFile(settingsFile('monday-review'), 'utf8'));
  assert.deepEqual([merged.name, merged.timezone, merged.enabled], ['Team review','UTC',true]);

  // A script only runs when asked.
  await goto('schedules/new');
  await page.getByLabel('Name', {exact:true}).fill('Release watch');
  await page.getByLabel('prompt.md').fill('Check the release.');
  await page.getByLabel('Repeat').selectOption('script');
  await page.getByText('to run the script').waitFor();
  await page.getByRole('button', {name:'Preview next five'}).click();
  await page.waitForFunction(() => document.querySelectorAll('#schedule-preview li').length === 5);
  await page.getByLabel('next.js').fill('const a =');
  await page.getByRole('button', {name:'Preview next five'}).click();
  await page.locator('#schedule-preview').getByText(/Syntax error/).waitFor();
  await page.getByRole('button', {name:'Insert example'}).click();
  await page.getByLabel('Run automatically after saving').check();
  await save('Create schedule');
  await saved();

  // An interval that is due in a moment really runs.
  await goto('schedules/new');
  await page.getByLabel('Name', {exact:true}).fill('Build check');
  await page.getByLabel('prompt.md').fill('[SLEEP:1s] Check the build.');
  await page.getByLabel('Repeat').selectOption('interval');
  await page.getByLabel('Every').fill('6');
  await page.getByLabel('Unit').selectOption('h');
  await page.getByLabel('First run').fill(new Date(Date.now() + 5000).toISOString().replace(/\.\d+Z$/, 'Z'));
  await page.getByLabel('Run automatically after saving').check();
  await save('Create schedule');
  await saved();
  await page.locator('#schedule-history').getByText('Done', {exact:true}).waitFor({timeout:30000});
  await page.locator('#schedule-history').getByRole('link', {name:'Report'}).waitFor({timeout:30000});
  await shot('schedule-desktop');
  await olderRuns({page, goto, heading});
  await goto('tonight');
  await page.getByText(/Next recurring prompt/).waitFor();

  // One failed load does not leave the page stuck on its error. A slow retry is not overtaken by another one.
  let loading = 0, mostLoading = 0;
  const slowLoad = async route => {
    mostLoading = Math.max(mostLoading, ++loading);
    await sleep(6000);
    loading--;
    await route.continue();
  };
  await page.route('**/api/schedules?*', slowLoad);
  await page.route('**/api/schedules?*', route => route.abort(), {times:1});
  await page.getByRole('link', {name:'Schedules', exact:true}).click();
  await heading('This page could not be loaded').waitFor();
  await page.locator('.schedules tbody tr').first().waitFor();
  await page.unroute('**/api/schedules?*', slowLoad);
  assert.equal(mostLoading, 1, 'retries ran at the same time');

  // Files written by hand: a broken one can be repaired here.
  await writeFile(settingsFile('release-watch'), '{"version":1,"name":"Release watch",}');
  await goto('schedules');
  await page.getByRole('link', {name:'Fix release-watch'}).or(page.getByRole('link', {name:'Fix Release watch'})).waitFor();
  await shot('schedules-desktop');
  await page.getByLabel('State').selectOption('problem');
  await page.waitForFunction(() => document.querySelectorAll('.schedules tbody tr').length === 1);
  await page.getByRole('link', {name:/^Fix/}).click();
  await page.locator('[data-error-for="schedule-raw"]').filter({hasText:/line 1/}).waitFor();
  await page.waitForFunction(() => document.activeElement.id === 'schedule-raw', null, {timeout:3000});
  // Values of the wrong type must not break the form.
  await page.getByLabel('settings.json as stored').fill(JSON.stringify({version:1,name:5,enabled:false,timezone:'UTC',schedule:{type:'weekly',days:5,at:'07:30'}}));
  await page.getByRole('button', {name:'Read into form'}).click();
  await page.locator('#schedule-prompt[aria-describedby="schedule-prompt-hint"]').waitFor();
  await page.waitForFunction(() => document.querySelector('#schedule-json').textContent.includes('"at": "07:30"'));
  await page.getByLabel('Name', {exact:true}).fill('Release watch');
  await page.getByLabel('Repeat').selectOption('script');
  await save('Save changes');
  await saved();

  // A forgotten interval unit must not change the number.
  await writeFile(settingsFile('release-watch'), JSON.stringify({version:1,name:'Release watch',enabled:false,timezone:'UTC',schedule:{type:'interval',every:'45',anchor:'2026-12-18T08:00:00Z'}}));
  await goto('schedules/release-watch/edit');
  await page.locator('#schedule-every').waitFor();
  assert.equal(await page.locator('#schedule-every').inputValue(), '45');
  assert.equal(await page.locator('#schedule-unit').inputValue(), 'm');
  await page.getByLabel('Repeat').selectOption('script');
  await save('Save changes');
  await saved();

  // A folder that disappears during editing can be created again.
  await page.getByRole('link', {name:'Edit', exact:true}).click();
  await page.getByLabel('Name', {exact:true}).fill('Release watch 2');
  await rm(path.join(scheduled, 'release-watch'), {recursive:true});
  await save('Save changes');
  await page.getByText(/was removed while you were editing/).waitFor();
  await save('Create schedule');
  await saved();
  await heading('Release watch 2').waitFor();

  await goto('schedules/monday-review');
  await answer(page, true, /Future runs will stop/, () => page.getByRole('button', {name:'Disable'}).click());
  await page.getByRole('button', {name:'Enable'}).waitFor();
  assert.equal(JSON.parse(await readFile(settingsFile('monday-review'), 'utf8')).enabled, false);
  await goto('schedules');
  await page.getByLabel('State').selectOption('');
}

// Starts on the page of a schedule that ran, after other runs.
async function olderRuns({page, goto, heading}) {
  const schedule = new URL(page.url()).hash.slice(1);
  const fetched = route => route.fetch({headers:{accept:'application/json'}});
  // Playwright answers a request itself when its route is removed meanwhile.
  const answered = (route, options) => route.fulfill(options).catch(() => {});
  // As when newer runs have pushed the others out of the status.
  const newerRun = async route => {
    const response = await fetched(route), status = await response.json();
    await answered(route, {response, json:{...status, runs:[{...status.runs[0], id:'newer', steps:[]}]}, headers:{...response.headers(),etag:'"newer"'}});
  };
  const delayed = ms => async route => { await sleep(ms); await route.continue(); };
  const openReport = () => page.frameLocator('iframe.document').getByRole('heading', {name:'Overnight session summary'}).waitFor();

  // The report of a run opens in the app.
  await page.route('**/api/status*', newerRun);
  await page.reload();
  await page.locator('#schedule-history').getByRole('link', {name:'Report'}).click();
  await openReport();
  await page.unroute('**/api/status*', newerRun);
  // A run that drops out while its report is open changes nothing, also while the run is loaded separately.
  await page.reload();
  await openReport();
  await page.evaluate(() => { window.openFrame = document.querySelector('iframe'); });
  await page.route('**/api/runs/*', delayed(2500), {times:1});
  await page.route('**/api/status*', newerRun);
  await page.waitForResponse(/\/api\/runs\/[^?]+$/);
  assert.ok(await page.evaluate(() => window.openFrame.isConnected), 'the open report was loaded again');

  // Responses notices when the report of an older run is ready.
  const writing = async route => {
    const response = await fetched(route), run = await response.json();
    await answered(route, {response, json:{...run, steps:run.steps.map(step => ({...step, report:'generating'}))}});
  };
  await page.route('**/api/runs/*', writing);
  await page.reload();
  await page.getByText('The report is being written').waitFor();
  await page.getByRole('link', {name:'Responses', exact:true}).click();
  await page.getByText('Generating', {exact:true}).waitFor();
  await page.unroute('**/api/runs/*', writing);
  await page.getByRole('link', {name:'Open report'}).waitFor();

  // Going from one older run to another shows no error while the second one loads.
  const [first, second] = (await page.evaluate(() => api('runs'))).items;
  await goto('run/' + first.id);
  await page.locator('a.origin').filter({hasText:'Build check'}).waitFor();
  await page.route('**/api/runs/' + first.id, delayed(1500), {times:1});
  await page.waitForRequest('**/api/runs/' + first.id);
  await page.route('**/api/runs/' + second.id, delayed(3000), {times:1});
  const late = page.waitForResponse('**/api/runs/' + first.id);
  await goto('run/' + second.id);
  await late;
  await sleep(300);
  assert.equal(await page.getByText('Run unavailable').count(), 0, 'a run that still loads was called unavailable');
  await page.waitForFunction(() => !document.querySelector('#page').inert);

  // A link without a run ID does not break the other pages.
  await goto('run/');
  await page.getByText('Run unavailable').waitFor();
  await goto('responses');
  await heading('Responses').waitFor();
  await page.unroute('**/api/status*', newerRun);

  await goto(schedule);
  await page.locator('#schedule-history').getByRole('link', {name:'Run', exact:true}).click();
  await page.locator('a.origin').filter({hasText:'Build check'}).waitFor();
}

async function phoneSchedules({page, goto, heading, shot}) {
  const pages = [['schedules','schedules','Schedules'],['schedule','schedules/build-check','Build check'],['schedule-edit','schedules/build-check/edit','Edit Build check']];
  for (const width of [320, 390]) {
    await page.setViewportSize({width,height:844});
    for (const [name, route, title] of pages) {
      await goto(route);
      await heading(title).waitFor();
      if (name === 'schedules') await page.locator('.schedules tbody tr').first().waitFor();
      if (name === 'schedule-edit') await page.locator('#schedule-preview li').first().waitFor();
      assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), name + ' overflows at ' + width);
      const small = await page.evaluate(() => [...document.querySelectorAll('main button, main select, main a.btn, main .days label, main .check')].filter(item => item.offsetHeight && item.offsetHeight < 44).map(item => item.textContent.trim().slice(0, 30)));
      assert.deepEqual(small, [], name + ' has small touch targets at ' + width);
      if (width === 390) await shot(name + '-phone');
    }
  }
}

module.exports = {desktopSchedules, phoneSchedules};
