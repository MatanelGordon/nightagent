'use strict';

const assert = require('node:assert/strict');
const {launch} = require('./e2e-browser.cjs');
const {until} = require('./e2e-locator.cjs');
const {dailySchedule, opening, withService} = require('./e2e-schedule-support.cjs');
const {capture} = require('./e2e-screenshot-support.cjs');
const {printPageState} = require('./e2e-page-diagnostics.cjs');

const role = (scope, kind, name) => scope.getByRole(kind, {name, exact: true});
const button = (scope, name) => role(scope, 'button', name);
const field = (page, name) => page.getByLabel(name, {exact: true});
const text = (scope, value) => scope.getByText(value, {exact: true});
const saved = (page) => text(page, 'Settings saved.').waitFor();
const reason = 'No weekday is chosen for the working hours.';

async function fits(page) {
  const widths = await page.evaluate(async () => {
    await document.fonts.ready;
    return [document.documentElement, ...document.querySelectorAll('[aria-modal=true]')].map(
      (element) => [element.scrollWidth, element.clientWidth],
    );
  });
  for (const [width, available] of widths)
    assert.ok(width <= available, page.url() + ': ' + width + 'px exceeds ' + available + 'px');
}

async function shot(page, name) {
  await fits(page);
  await capture(page, name + (page.viewportSize().width === 390 ? '-phone' : '-desktop'));
}

function watch(context, host) {
  const errors = [];
  const refusals = [];
  context.on('page', (page) => {
    page.on('pageerror', (error) => errors.push(String(error)));
    page.on('console', (message) => {
      if (
        message.type() === 'error' &&
        !/Failed to load resource: .*status of (409|412)\b/.test(message.text())
      )
        errors.push(message.text());
    });
  });
  context.on('request', (request) => {
    if (!request.url().startsWith(host + '/') && !request.url().startsWith('data:'))
      errors.push('Outside request: ' + request.url());
  });
  context.on('requestfailed', (request) =>
    errors.push(request.url() + ': ' + request.failure().errorText),
  );
  context.on('response', (reply) => {
    if (reply.status() >= 400)
      refusals.push([reply.request().method(), new URL(reply.url()).pathname, reply.status()]);
  });
  // Without a weekday the service refuses, at each check, a prompt that nothing would start.
  const nothingStartsIt = ([method, pathname, status]) =>
    method === 'POST' && pathname === '/api/queue' && status === 409;
  return () => {
    assert.deepEqual(errors, []);
    assert.ok(refusals.some(nothingStartsIt), 'no prompt was refused while no weekday was chosen');
    // Three attempts to remove the last weekday with a prompt waiting, one taken name
    // and three stale saves, including the one merged without a question.
    assert.deepEqual(
      refusals.filter((refusal) => !nothingStartsIt(refusal)),
      [
        ...Array(3).fill(['PUT', '/api/settings', 409]),
        ['POST', '/api/history/enqueue', 409],
        ...Array(3).fill(['PUT', '/api/settings', 412]),
      ],
    );
  };
}

async function conflicts(first, app, request) {
  const second = await first.context().newPage();
  const edit = async (page, label, value) => {
    await field(page, label).fill(value);
    await button(page, 'Save').click();
  };
  // Both editors read a third value before the first saves 21:00.
  const startPair = async () => {
    await request('/settings', 'PUT', {schedule: {days: [], start: '22:00'}});
    for (const editor of [first, second]) {
      await editor.goto(app + '#settings/schedule');
      assert.equal(await field(editor, 'Start').inputValue(), '22:00');
      await fits(editor);
    }
    await edit(first, 'Start', '21:00');
    await saved(first);
  };
  const dialog = role(second, 'alertdialog', 'These settings changed in another tab or program');
  try {
    for (const choice of ['Use the latest version', 'Keep mine']) {
      await startPair();
      await edit(second, 'Start', '20:00');
      // The settings of the working hours are one question.
      const hours = dialog.getByRole('listitem').filter({has: text(second, 'Working hours')});
      await hours.waitFor();
      assert.deepEqual(await hours.locator('dt').allTextContents(), ['Latest', 'Mine']);
      assert.deepEqual(await hours.locator('dd').allTextContents(), [
        'No weekday, 24 hours from 21:00',
        'No weekday, 24 hours from 20:00',
      ]);
      if (choice === 'Use the latest version') await shot(second, 'settings-conflict');
      else await fits(second);
      await button(dialog, choice).click();
      await dialog.waitFor({state: 'detached'});
      if (choice === 'Keep mine') await saved(second);
      const expected = choice === 'Keep mine' ? '20:00' : '21:00';
      assert.equal((await request('/settings')).values.schedule.start, expected);
      assert.equal(await field(second, 'Start').inputValue(), expected);
      await fits(second);
      // Leave Settings so the next pair reads a fresh version.
      for (const editor of [first, second]) {
        await editor.goto(app + '#prompts');
        await editor.locator('[data-chain-status]').waitFor();
      }
    }
    await startPair();
    await second.goto(app + '#settings/harness');
    await second.locator('[data-advanced]:not([open]) > summary').click();
    await edit(second, 'Branch name', 'night/{date}/{chain}');
    await saved(second);
    await second.goto(app + '#settings/schedule');
    assert.equal(await dialog.isVisible(), false);
    const {schedule, chains} = (await request('/settings')).values;
    assert.equal(schedule.start, '21:00');
    assert.equal(chains.branch_pattern, 'night/{date}/{chain}');
    assert.equal(await field(second, 'Start').inputValue(), schedule.start);
    await fits(second);
  } catch (error) {
    await printPageState(second);
    throw error;
  }
}

async function putBack(page, request) {
  await request('/prompts/recover.md', 'PUT', {original: '', content: '# Existing draft\n'});
  await page.evaluate(() => {
    location.hash = '#runs/prompts';
  });
  await text(role(page, 'table', 'Prompts that ran'), 'recover.md').click();
  const details = role(page, 'dialog', 'recover.md');
  await button(details, 'Put back as a draft').click();
  const notices = role(page, 'region', 'Notices');
  const alert = details.getByRole('alert');
  const message = text(
    alert,
    'A waiting file named recover.md already exists. Choose another name.',
  );
  const name = field(alert, 'Another name');
  for (const item of [message, name]) {
    await item.waitFor();
    assert.ok(
      await item.evaluate((element) => {
        const box = element.getBoundingClientRect();
        return (
          box.left >= 0 && box.right <= innerWidth && box.top >= 0 && box.bottom <= innerHeight
        );
      }),
      item + ' is outside the visible details',
    );
  }
  await shot(page, 'putback-in-details');
  await name.fill('restored.md');
  await button(alert, 'Try this name').click();
  await notices.getByRole('status').filter({hasText: 'restored.md is a draft.'}).waitFor();
  await alert.waitFor({state: 'detached'});
  await fits(page);
  await button(details, 'Close').click();
  const {items} = await request('/queue/waiting');
  for (const file of ['recover.md', 'restored.md'])
    assert.ok(
      items.some((item) => item.name === file && !item.runs),
      file + ' is missing',
    );
}

async function exercise({context, host, app, api}) {
  const verify = watch(context, host);
  const page = await context.newPage();
  const goto = (route) => page.goto(app + '#' + route);
  const request = async (endpoint, method = 'GET', data) => {
    const reply = await context.request.fetch(api + endpoint, {method, data});
    assert.ok(reply.ok(), method + ' ' + endpoint + ' returned ' + reply.status());
    return reply.json();
  };
  const queue = async (...names) => {
    const {entries} = await request('/queue');
    assert.deepEqual(
      entries.map((entry) => entry.name),
      names,
    );
  };
  const schedule = async () => (await request('/settings')).values.schedule;
  const whenItStarts = role(page, 'status', 'When it starts');
  const addPrompt = button(page, 'Add to queue');
  // A prompt of the chain: its node in the graph, or its line in the list of a phone.
  const card = (name) =>
    page.locator('.svelte-flow__node, ol[aria-label$="steps, in order"] > li').filter({
      has: page.getByRole('button', {
        name: new RegExp('^Details \\S+ ' + name.replace('.', '\\.') + '$'),
      }),
    });
  const waiting = (name) =>
    role(page, 'list', 'Drafts')
      .getByRole('listitem')
      .filter({has: button(page, 'Edit ' + name)});
  // A plain draft says nothing about when it runs: the tab itself says it is a draft.
  const plainDraft = (name) =>
    waiting(name)
      .filter({hasNot: page.locator('[data-row-state]')})
      .waitFor();
  const upload = async (name) => {
    await goto('prompts/add');
    await button(page, 'Upload').click();
    await page.getByLabel('Choose a Markdown file', {exact: true}).setInputFiles({
      name,
      mimeType: 'text/markdown',
      buffer: Buffer.from('# Review the release notes\n'),
    });
    const chosen = role(page, 'group', 'Chosen prompt');
    await button(chosen, 'Change').waitFor();
    assert.ok((await chosen.boundingBox()).height <= 56);
    // The list of prompts is closed. The options of Where it works are no prompts.
    assert.equal(await page.getByRole('listbox').getByRole('option').count(), 0);
    await page
      .getByRole('note', {name: 'Answer destination'})
      .getByText('Answer stays in NightAgent')
      .waitFor();
    assert.equal(await page.getByRole('heading', {name: 'Where the answer goes'}).count(), 0);
    await fits(page);
  };
  const run = async (scope, name, label = 'Run now') => {
    const started = page.waitForResponse(
      (response) => response.url() === api + '/runs' && response.request().method() === 'POST',
    );
    await button(scope, label).click();
    const reply = await started;
    assert.ok(reply.ok(), 'Run now returned ' + reply.status());
    const {id} = await reply.json();
    assert.ok(id);
    await until('the run ' + id + ' to finish with ' + name + ' done', () =>
      page.evaluate(
        async ({api, id, name}) => {
          const response = await fetch(api + '/status?limit=5');
          if (!response.ok) throw new Error('Status returned ' + response.status);
          const run = (await response.json()).runs.find((item) => item.id === id);
          return (
            run?.finished &&
            !run.finished.startsWith('0001-') &&
            run.steps.some((step) => step.name === name && step.status === 'done')
          );
        },
        {api, id, name},
      ),
    );
    await queue();
    await fits(page);
  };
  const noWeekday = role(page, 'alertdialog', 'Save without a weekday?');
  const selectedDay = role(page, 'group', 'Days').locator('[data-day][aria-pressed=true]');
  const removeDay = async () => {
    await selectedDay.click();
    await button(page, 'Save').click();
    await text(
      noWeekday,
      '1 prompt is waiting and nothing will run it. Without a weekday there are no working hours.',
    ).waitFor();
    await fits(page);
  };
  const banner = page
    .getByRole('status')
    .filter({hasText: '1 prompt is waiting and nothing will run it. ' + reason});
  const checkBanner = async () => {
    await banner.waitFor();
    await button(banner, 'Run now').waitFor();
    assert.equal(
      await role(banner, 'link', 'Open settings').getAttribute('href'),
      '#settings/schedule',
    );
    await fits(page);
  };

  try {
    await queue();
    await upload('discard.md');
    await page.getByRole('tab', {name: /^Drafts/}).click();
    const discard = role(page, 'alertdialog', 'Discard unsaved prompt changes?');
    await button(discard, 'Keep editing').click();
    await page.getByText('discard.md', {exact: true}).waitFor();
    await page.keyboard.press('Escape');
    await button(discard, 'Discard and leave').click();
    await discard.waitFor({state: 'detached'});
    await page.getByRole('heading', {name: 'Queue', exact: true}).waitFor();
    await goto('prompts/add');
    await page.getByLabel('Name', {exact: true}).fill('notes');
    await page.getByLabel('Prompt text').fill('# Review the release notes\n');
    await whenItStarts.filter({hasText: 'Nothing starts it. ' + reason}).waitFor();
    assert.equal(
      await role(whenItStarts, 'link', 'Open settings').getAttribute('href'),
      '#settings/schedule',
    );
    assert.ok(await addPrompt.isDisabled());
    await shot(page, 'when-no-run');
    await page.getByRole('radio', {name: 'Save draft', exact: true}).check();
    await button(page, 'Save draft').click();
    await plainDraft('notes.md');
    await queue();
    await fits(page);
    await goto('prompts/add');
    await page.getByLabel('Name', {exact: true}).fill('now');
    await page.getByLabel('Prompt text').fill('# Run now\n');
    await page.getByRole('radio', {name: 'Run now', exact: true}).check();
    await run(page, 'now.md');
    await text(page.locator('[data-run-summary]'), 'Run now').waitFor();

    // Working hours on the weekday of their next opening only, so removing it leaves none. They are closed now.
    const now = new Date();
    const {start} = dailySchedule(now);
    const {weekday, text: at} = opening(now);
    const atTheOpening = `Starts ${at}, when working hours begin.`;
    const addFile = async (name) => {
      await request('/settings', 'PUT', {schedule: {days: [weekday], start}});
      await upload(name);
      await whenItStarts.filter({hasText: atTheOpening}).waitFor();
      await page.getByRole('radio', {name: 'Run now', exact: true}).waitFor();
      if (name === 'review.md') await shot(page, 'when-hours');
      await addPrompt.click();
      await text(role(page, 'region', 'Notices'), `${name} was added. ${atTheOpening}`).waitFor();
      await text(card(name), at).waitFor();
      await queue(name);
      await fits(page);
    };
    await addFile('review.md');
    await shot(page, 'chain-hours');

    // The address of the Open settings links: on a phone plain #settings is the list of sections alone.
    await goto('settings/schedule');
    await removeDay();
    await shot(page, 'settings-no-weekday');
    await button(noWeekday, 'Keep the weekdays').click();
    await noWeekday.waitFor({state: 'detached'});
    assert.equal(await selectedDay.getAttribute('data-day'), weekday);
    assert.deepEqual((await schedule()).days, [weekday]);
    await queue('review.md');
    await removeDay();
    await button(noWeekday, 'Move to drafts').click();
    await saved(page);
    assert.deepEqual((await schedule()).days, []);
    await queue();
    await goto('prompts/waiting');
    await plainDraft('review.md');
    await fits(page);

    await addFile('publish.md');
    await goto('settings/schedule');
    await removeDay();
    await run(noWeekday, 'publish.md');
    await saved(page);
    assert.deepEqual((await schedule()).days, []);

    await request('/queue', 'POST', {
      name: 'recover.md',
      content: '# Check the release\n',
      new_chain: true,
    });
    await goto('prompts');
    await queue('recover.md');
    await checkBanner();
    await text(card('recover.md'), 'Nothing starts it').waitFor();
    await shot(page, 'chain-no-run');
    await goto('prompts/waiting');
    await plainDraft('notes.md');
    await checkBanner();
    await goto('prompts');
    await run(banner, 'recover.md');
    await goto('prompts');
    await page.locator('[data-chain-status]').waitFor();
    await putBack(page, request);

    await request('/settings', 'PUT', {
      schedule: {days: [weekday]},
      folders: {schedule_by_name: true},
    });
    await request('/prompts/1a-brief.md', 'PUT', {original: '', content: '# Prepare a brief\n'});
    await goto('prompts/waiting');
    await plainDraft('notes.md');
    await text(waiting('1a-brief.md'), 'Starts ' + at).waitFor();
    await shot(page, 'waiting-labels');
    await conflicts(page, app, request);
    verify();
  } catch (error) {
    await printPageState(page);
    throw error;
  }
}

async function main() {
  const browser = await launch();
  try {
    const port = Number(process.env.NIGHTAGENT_E2E_QUEUE_RULE_PORT || 18422);
    const schedule = {days: [], start: '22:00', stop_after: '', timezone: 'UTC'};
    for (const viewport of [
      {width: 1440, height: 1000},
      {width: 390, height: 844},
    ]) {
      await withService(browser, {basePath: '', port, schedule, viewport}, exercise);
    }
    console.log('Chain, draft, history and settings checks passed at desktop and phone widths.');
  } finally {
    await browser.close();
  }
}

main().catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
