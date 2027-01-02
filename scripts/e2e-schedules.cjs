'use strict';

// Schedule workflows for the Svelte schedule list, detail and editor.

const assert = require('node:assert/strict');
const {readFile, writeFile} = require('node:fs/promises');
const path = require('node:path');
const {capture} = require('./e2e-screenshot-support.cjs');

async function desktopSchedules({page, goto, heading, shot, scheduled}) {
  const settingsFile = id => path.join(scheduled, id, 'settings.json');
  const repeats = name => page.getByRole('group', {name:'Repeats'}).getByRole('button', {name, exact:true});
  const preview = () => page.locator('section[aria-labelledby="next-dates"] li');
  const waitForValue = async (locator, value) => {
    const element = await locator.elementHandle();
    await page.waitForFunction(
      ({input, expected}) => input.value === expected,
      {input:element, expected:value},
    );
  };

  await goto('schedules');
  await page.getByText('No schedules yet').waitFor();
  // The link of the top bar; the invitation of the empty page has a second one.
  await page.locator('header').first().getByRole('link', {name:'New schedule', exact:true}).click();
  await page.getByLabel('Name', {exact:true}).waitFor();
  assert.equal(await page.getByRole('button', {name:'Create schedule'}).isDisabled(), true);
  await page.getByRole('status').getByText('Enter a name.', {exact:true}).waitFor();
  const enabled = page.getByRole('switch', {name:'Enabled', exact:true});
  assert.equal(await enabled.getAttribute('aria-checked'), 'true');
  await page.getByLabel('Name', {exact:true}).fill('Monday review');
  await waitForValue(page.getByLabel('Folder ID'), 'monday-review');
  await page.getByRole('textbox', {name:'Prompt', exact:true}).fill('---\nmodel: sonnet\n---\n## Review\n\nCheck the **open changes**.');
  await repeats('Cron').click();
  const cron = page.getByLabel('Cron expression');
  await cron.fill('not a cron');
  await cron.dispatchEvent('change');
  await page.getByText(/Use five fields/).waitFor();
  assert.equal(await cron.getAttribute('aria-invalid'), 'true');
  assert.equal(await page.getByRole('button', {name:'Create schedule'}).isDisabled(), true);
  await repeats('Weekly').click();
  await page.getByRole('button', {name:'Thursday', exact:true}).click();
  await page.locator('#schedule-at').fill('08:30');
  await page.locator('#schedule-at').dispatchEvent('change');
  await page.locator('summary[aria-label="Time zone"]').click();
  const zoneEdges = await page.locator('[data-tz] > div').evaluate((panel) =>
    [panel, panel.closest('form')].map((item) => item.getBoundingClientRect()).map(({left, right}) => [left, right]));
  assert.ok(
    zoneEdges[0][0] >= zoneEdges[1][0] && zoneEdges[0][1] <= zoneEdges[1][1],
    'the time zone panel leaves the editor, left and right edges of panel and editor: ' + zoneEdges,
  );
  await page.locator('#schedule-timezone').selectOption('Asia/Jerusalem');
  await page.waitForFunction(() => document.querySelectorAll('section[aria-labelledby="next-dates"] li').length === 5);
  await shot('schedule-edit-desktop');
  await enabled.click();
  await page.getByRole('button', {name:'Create schedule'}).click();
  await heading('Monday review').waitFor();
  const stored = JSON.parse(await readFile(settingsFile('monday-review'), 'utf8'));
  assert.deepEqual(stored.schedule, {type:'weekly', days:['Monday','Thursday'], at:'08:30'});
  assert.equal(stored.enabled, false);

  // Enabling and disabling are explicit in-page confirmations.
  await page.getByRole('button', {name:'Enable', exact:true}).click();
  const enable = page.getByRole('alertdialog', {name:'Enable schedule'});
  await enable.getByText(/next occurrence/i).waitFor();
  const scheduleEndpoint = url => url.pathname.endsWith('/api/schedules/monday-review');
  await page.route(scheduleEndpoint, route => route.request().method() === 'PUT'
    ? route.fulfill({status:412, contentType:'application/json', body:JSON.stringify({error:'The schedule changed for this browser check.', code:'revision_changed', retryable:false})})
    : route.fallback());
  await enable.getByRole('button', {name:'Enable', exact:true}).click();
  // The question stays open and says itself why it failed.
  await enable.getByRole('alert').filter({hasText:'The schedule could not be changed. The schedule changed for this browser check.'}).waitFor();
  await page.unroute(scheduleEndpoint);
  await enable.getByRole('button', {name:'Enable', exact:true}).click();
  await page.locator('header').getByRole('button', {name:'Disable', exact:true}).waitFor();

  // A draft blocks hash navigation without using the browser's confirm().
  await page.getByRole('link', {name:'Edit', exact:true}).click();
  await page.getByLabel('Name', {exact:true}).waitFor();
  await shot('schedule-edit-desktop');
  await page.getByLabel('Name', {exact:true}).fill('Team review');
  await page.getByRole('link', {name:'Cancel', exact:true}).click();
  const leave = page.getByRole('alertdialog', {name:'Discard unsaved schedule changes?'});
  await leave.waitFor();
  await leave.getByRole('button', {name:'Keep editing'}).click();
  await waitForValue(page.getByLabel('Name', {exact:true}), 'Team review');
  // Esc and the browser's Back ask the same question, and Esc in the question closes only the question.
  await page.keyboard.press('Escape');
  await leave.waitFor();
  await page.keyboard.press('Escape');
  await leave.waitFor({state:'hidden'});
  await page.goBack();
  await leave.waitFor();
  await leave.getByRole('button', {name:'Keep editing'}).click();
  await waitForValue(page.getByLabel('Name', {exact:true}), 'Team review');

  // If-Match protects a second editor's update and offers a field-by-field merge.
  const current = JSON.parse(await readFile(settingsFile('monday-review'), 'utf8'));
  await writeFile(settingsFile('monday-review'), JSON.stringify({...current, name:'External review', timezone:'UTC'}));
  await page.getByRole('button', {name:'Save', exact:true}).click();
  await heading('This schedule changed while you were editing').waitFor();
  await page.getByRole('group', {name:'Name'}).getByLabel('Your draft').check();
  if (await page.getByRole('group', {name:'Time zone'}).count()) {
    await page.getByRole('group', {name:'Time zone'}).getByLabel('Saved version').check();
  }
  await shot('schedule-conflict-desktop');
  await page.getByRole('button', {name:'Apply selected changes'}).click();
  await page.getByRole('button', {name:'Save', exact:true}).click();
  await heading('Team review').waitFor();

  // Scripts never execute merely because their editor opens.
  await goto('schedules/new');
  await page.getByLabel('Name', {exact:true}).waitFor();
  await page.getByLabel('Name', {exact:true}).fill('Release watch');
  await page.getByRole('textbox', {name:'Prompt', exact:true}).fill('Check the release.');
  await repeats('Script').click();
  await page.getByText('Select Preview next five to run the script.').waitFor();
  await page.getByRole('button', {name:'Preview next five'}).click();
  await preview().first().waitFor();
  await page.getByLabel('Script (JavaScript)').fill('const a =');
  await page.getByRole('button', {name:'Preview next five'}).click();
  await page.getByRole('alert').filter({hasText:/SyntaxError|Unexpected/}).waitFor();
  await page.getByRole('button', {name:'Insert example'}).click();
  await page.getByRole('button', {name:'Create schedule'}).click();
  await heading('Release watch').waitFor();
  assert.equal(JSON.parse(await readFile(settingsFile('release-watch'), 'utf8')).enabled, true);

  // Invalid settings written outside the app remain repairable.
  await writeFile(settingsFile('release-watch'), '{"version":1,"name":"Release watch",}');
  await goto('schedules/release-watch/edit');
  await page.getByLabel('settings.json as stored').waitFor();
  assert.equal(await page.getByRole('switch', {name:'Enabled', exact:true}).getAttribute('aria-checked'), 'false');
  await page.getByLabel('settings.json as stored').fill(JSON.stringify({version:1,name:5,enabled:false,timezone:'UTC',schedule:{type:'weekly',days:5,at:'07:30'}}));
  await page.getByRole('button', {name:'Read into form'}).click();
  await waitForValue(page.getByLabel('Name', {exact:true}), 'release-watch');
  await page.getByLabel('Name', {exact:true}).fill('Release watch');
  await repeats('Script').click();
  await page.getByRole('button', {name:'Save', exact:true}).click();
  await heading('Release watch').waitFor();

  await goto('schedules');
  await page.getByRole('link', {name:/Team review/}).waitFor();
  await shot('schedules-desktop');
  await page.getByRole('switch', {name:'Team review enabled'}).click();
  const disable = page.getByRole('alertdialog', {name:'Disable schedule'});
  await disable.getByText(/Future runs will stop/).waitFor();
  await disable.getByRole('button', {name:'Disable', exact:true}).click();
  const disabledSwitch = page.getByRole('switch', {name:'Team review enabled'}).first();
  await page.waitForFunction(element => element.getAttribute('aria-checked') === 'false', await disabledSwitch.elementHandle());
  assert.equal(await disabledSwitch.getAttribute('aria-checked'), 'false');
}

async function phoneSchedules({page, goto, heading, shot}) {
  await page.setViewportSize({width:390, height:844});
  await goto('schedules/new');
  const time = page.locator('#schedule-at');
  await time.waitFor();
  const widths = await time.evaluate(async input => {
    await document.fonts.ready;
    const clone = input.cloneNode();
    clone.value = input.value;
    clone.style.cssText = 'position: absolute; visibility: hidden; width: auto';
    input.after(clone);
    const natural = clone.clientWidth;
    clone.remove();
    return {natural, shown:input.clientWidth, scroll:input.scrollWidth};
  });
  assert.ok(widths.shown >= Math.max(widths.scroll, widths.natural), 'At clips the time: ' + JSON.stringify(widths));
  await capture(page, 'schedule-new-390');

  const pages = [
    ['schedules', 'schedules', 'Schedules'],
    ['schedule', 'schedules/monday-review', 'Team review'],
    ['schedule-edit', 'schedules/monday-review/edit', 'Edit Team review']
  ];
  for (const width of [320, 390]) {
    await page.setViewportSize({width, height:844});
    for (const [name, route, title] of pages) {
      await goto(route);
      await heading(title).waitFor();
      const layout = await page.evaluate(() => ({
        fits: document.documentElement.scrollWidth <= innerWidth,
        scrollWidth: document.documentElement.scrollWidth,
        tableParent: (() => { const parent = document.querySelector('table')?.parentElement; return parent ? {className:parent.className, width:parent.getBoundingClientRect().width, clientWidth:parent.clientWidth, scrollWidth:parent.scrollWidth, overflowX:getComputedStyle(parent).overflowX} : null; })(),
        offenders: [...document.querySelectorAll('main *')].map(element => {
          const box = element.getBoundingClientRect();
          return {tag:element.tagName, cls:element.className, left:box.left, right:box.right, width:box.width};
        }).filter(item => item.right > innerWidth + 1 || item.left < -1).slice(0, 8)
      }));
      assert.ok(layout.fits, name + ' overflows at ' + width + ': ' + JSON.stringify(layout));
      const tooSmall = await page.evaluate(() => [...document.querySelectorAll('main button, main input, main select, main summary')]
        .filter(item => item.offsetHeight && item.offsetHeight < 44 && !item.classList.contains('sr-only'))
        .map(item => item.getAttribute('aria-label') || item.textContent.trim().slice(0, 30)));
      assert.deepEqual(tooSmall, [], name + ' has small touch targets at ' + width);
      if (width === 390) await shot(name + '-phone');
    }
  }
}

module.exports = {desktopSchedules, phoneSchedules};
