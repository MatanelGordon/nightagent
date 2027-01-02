'use strict';

// Schedule workflows for the Svelte schedule list, detail and editor.

const assert = require('node:assert/strict');
const {mkdir, readFile, rm, writeFile} = require('node:fs/promises');
const path = require('node:path');
const {until} = require('./e2e-locator.cjs');
const {capture} = require('./e2e-screenshot-support.cjs');
const {limit} = require('./e2e-time.cjs');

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

  await whenSchedules({page, goto, heading, scheduled});
}

const daily = {type:'daily', at:'00:00'};
const longName = 'W'.repeat(120);
const whenFixtures = [
  {id:'when-daily', name:'When daily', rule:daily},
  {id:'when-weekly', name:'When weekly', rule:{type:'weekly', days:['Monday', 'Wednesday', 'Friday'], at:'23:00'}},
  // Both day fields are set: a day of the month and weekdays. Either is enough.
  {id:'when-cron', name:'When cron', rule:{type:'cron', expression:'*/15 9-17 1,15 * MON-FRI'}},
  {id:'when-interval', name:'When interval', timezone:'Asia/Kolkata', rule:{type:'interval', every:'6h', anchor:'2026-12-18T00:00:00Z'}},
  {id:'when-script', name:'When script', rule:{type:'script'}, script:'console.log(new Date(Date.parse(process.env.AFTER) + 6 * 3600000).toISOString())\n'},
  {id:'when-bad-cron', name:'When bad cron', rule:{type:'cron', expression:'0 25 * * *'}},
  {id:'when-long-name', name:longName, rule:daily},
];

// The When column of the list at three widths: the table where it has room, the cards where it has not, and
// no sideways scroll anywhere. The schedules are disabled, so that none of them runs, and are removed at the end.
async function whenSchedules({page, goto, heading, scheduled}) {
  const size = page.viewportSize();
  const folders = whenFixtures.map(item => path.join(scheduled, item.id));
  try {
    for (const item of whenFixtures) {
      const folder = path.join(scheduled, item.id);
      await mkdir(folder, {recursive:true});
      await writeFile(path.join(folder, 'prompt.md'), 'Check the build.\n');
      if (item.script) await writeFile(path.join(folder, 'next.js'), item.script);
      await writeFile(path.join(folder, 'settings.json'), JSON.stringify({version:1, name:item.name, enabled:false, timezone:item.timezone || 'UTC', schedule:item.rule}));
    }
    for (const [width, table] of [[1440, true], [660, false], [390, false]]) {
      await page.setViewportSize({width, height:900});
      await goto('schedules');
      await page.getByRole('link', {name:'When daily'}).first().waitFor({timeout:limit(10000)});
      await checkWhenList(page, width, table);
    }
    // The viewport is still 390 px wide. The name has no space to break at.
    await goto('schedules/when-long-name');
    await heading(longName).waitFor();
    assert.ok(await page.locator('h1').evaluate(name => name.scrollWidth <= name.clientWidth + 1), 'the long name leaves its place at 390 px');
    await goto('schedules/when-daily');
    await heading('When daily').waitFor();
    await page.waitForFunction(() => document.querySelectorAll('section[aria-labelledby="next-dates-title"] li').length === 5, null, {timeout:limit(10000)});
  } finally {
    if (size) await page.setViewportSize(size);
    for (const folder of folders) await rm(folder, {recursive:true, force:true});
  }
  // The service forgets a folder at its next scan. The pictures of the later steps must not show these schedules.
  const left = new URL('api/schedules?q=when-', page.url()).href;
  await until('the removed schedules to leave the list', async () => !(await (await page.request.get(left)).json()).items.length, limit(10000));
}

async function checkWhenList(page, width, table) {
  const at = width + ' px';
  assert.equal(await page.getByRole('table', {name:'Schedules'}).isVisible(), table, 'the table at ' + at);
  assert.equal(await page.getByRole('list', {name:'Schedules'}).isVisible(), !table, 'the cards at ' + at);
  const sideways = await page.evaluate(() => {
    const wide = element => element.scrollWidth > element.clientWidth + 1;
    const scrollable = [...document.querySelectorAll('main *')].filter(element => element.clientWidth && /auto|scroll/.test(getComputedStyle(element).overflowX) && wide(element));
    const section = document.querySelector('section[data-route="schedules"]');
    return {
      page: document.documentElement.scrollWidth > innerWidth,
      section: wide(section),
      boxes: scrollable.map(element => element.tagName + '.' + element.className),
    };
  });
  assert.deepEqual(sideways, {page:false, section:false, boxes:[]}, 'sideways scroll at ' + at);

  const rows = table ? page.locator('tbody tr') : page.getByRole('list', {name:'Schedules'}).locator(':scope > li');
  const row = name => rows.filter({hasText:name}).first();
  const cron = row('When cron');
  const words = (await cron.locator('[data-when="cron"] p').first().innerText()).trim();
  const code = (await cron.locator('code').first().innerText()).trim();
  assert.equal(code, '*/15 9-17 1,15 * MON-FRI');
  assert.ok(words && words !== code, 'the cron has words beside the expression at ' + at);
  assert.ok(await row('When interval').getByText('GMT+5:30').first().isVisible(), 'the offset of the zone at ' + at);

  const bad = row('When bad cron');
  const note = await bad.getByRole('switch').getAttribute('aria-describedby');
  assert.ok(note, 'the switch of a schedule with a problem is described at ' + at);
  const error = page.locator('[id="' + note + '"]');
  assert.ok(await error.isVisible());
  assert.match(await error.innerText(), /Problem:/);
  assert.equal(await bad.getByRole('link').first().getAttribute('aria-describedby'), note);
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
