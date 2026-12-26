'use strict';

// The chain: a prompt that can run, runs. Inside the working hours it starts by itself, and the next one after
// it; outside them the pages say when they open, and Run now instead starts one prompt at once.

const assert = require('node:assert/strict');
const {chromium} = require(process.env.NIGHTAGENT_PLAYWRIGHT || 'playwright-core');
const {held, holdCommand, release} = require('./e2e-hold-support.cjs');
const {printPageState} = require('./e2e-page-diagnostics.cjs');
const {dailySchedule, opening, withService} = require('./e2e-schedule-support.cjs');
const {capture} = require('./e2e-screenshot-support.cjs');

const firstPort = Number(process.env.NIGHTAGENT_E2E_CHAIN_PORT || 18423);
const desktop = {width: 1440, height: 1000};
const phone = {width: 390, height: 844};
const everyDay = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday'];
// A held step counts against the time limit of the harness, so the limit is long.
const more = {harness: {command: holdCommand, timeout: '90s'}, recurring: {enabled: true}};

const role = (scope, kind, name) => scope.getByRole(kind, {name, exact: true});
const button = (scope, name) => role(scope, 'button', name);
const heading = (page, name) => role(page, 'heading', name).first();
const escaped = (name) => name.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
const whenItStarts = (page) => role(page, 'status', 'When it starts');
const hours = (page) => page.locator('[data-chain-status]').getByRole('status');
const runLink = (page) => page.locator('[data-chain-status] a[href^="#run/"]').first();
const notice = (page, text) =>
  role(page, 'region', 'Notices').getByText(text, {exact: true}).waitFor();

// A step of a run or a prompt of the chain: its node in the graph, or its line in the list of a phone.
function card(page, name) {
  const named = new RegExp('(^|\\s)' + escaped(name) + '(,|$)');
  return page.locator('.svelte-flow__node, ol[aria-label$="steps, in order"] > li').filter({
    has: page.getByRole('link', {name: named}).or(page.getByRole('button', {name: named})),
  });
}
const stands = (page, name, where) => card(page, name).filter({hasText: where}).waitFor();

async function settled(page) {
  await page.evaluate(async () => {
    await document.fonts.ready;
    await new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)));
  });
}

// shots takes one picture at each width, once ready says that the page shows what the picture is for, and
// checks that nothing scrolls sideways.
async function shots(page, name, ready) {
  for (const size of [desktop, phone]) {
    await page.setViewportSize(size);
    await ready();
    await settled(page);
    assert.ok(
      await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth),
      `${name} scrolls sideways at ${size.width} px`,
    );
    await capture(page, `${name}-${size === phone ? 'phone' : 'desktop'}`);
  }
  await page.setViewportSize(desktop);
  await ready();
}

function watch(context, host) {
  const errors = [];
  context.on('page', (page) => {
    page.on('pageerror', (error) => errors.push('page error: ' + error));
    page.on('console', (message) => {
      // A reload ends the reads that were on their way.
      if (message.type() === 'error' && !/ERR_ABORTED/.test(message.text()))
        errors.push('console error: ' + message.text());
    });
  });
  context.on('request', (request) => {
    if (!request.url().startsWith(host + '/') && !request.url().startsWith('data:'))
      errors.push('outside request: ' + request.url());
  });
  return () => assert.deepEqual(errors, []);
}

function helpers({context, app, api}, page) {
  const request = async (endpoint, method = 'GET', data) => {
    const reply = await context.request.fetch(api + endpoint, {method, data});
    assert.ok(reply.ok(), `${method} ${endpoint} answered ${reply.status()}`);
    return reply.json();
  };
  return {
    request,
    goto: (route) => page.goto(app + '#' + route),
    names: async () => (await request('/queue')).entries.map((entry) => entry.name),
    // finished answers the run once every one of its steps has ended.
    finished: async (id) => {
      await page.waitForFunction(
        async ({endpoint, run}) => {
          const status = await (await fetch(endpoint)).json();
          const found = status.runs?.find((item) => item.id === run);
          return found?.finished && !found.finished.startsWith('0001-');
        },
        {endpoint: api + '/status?limit=20', run: id},
        {timeout: 30000},
      );
      return (await request('/status?limit=20')).runs.find((run) => run.id === id);
    },
    upload: async (name, content) => {
      await button(page, 'Add a prompt').first().click();
      await heading(page, 'Add a prompt').waitFor();
      await page
        .getByLabel('Choose a Markdown file')
        .setInputFiles({name, mimeType: 'text/markdown', buffer: Buffer.from(content)});
    },
    // The page says when the prompt starts before it is added, and the same afterwards.
    add: async (name, starts) => {
      await whenItStarts(page).filter({hasText: starts}).waitFor();
      const sentence = (await whenItStarts(page).innerText()).trim();
      await button(page, 'Add prompt').click();
      await notice(page, `${name} was added. ${sentence}`);
      return sentence;
    },
  };
}

// Where the page, the canvas and each step are, and the first step itself: a canvas that was made again has
// other elements.
async function placed(page) {
  return page.evaluate(() => {
    const box = (element) => {
      const {x, y, width, height} = element.getBoundingClientRect();
      return [x, y, width, height].map(Math.round).join(' ');
    };
    const steps = [...document.querySelectorAll('.svelte-flow__node')];
    const same = !window.chainStep || window.chainStep === steps[0];
    window.chainStep = steps[0];
    return {
      same,
      boxes: ['[data-route=prompts]', '[data-flow-canvas]']
        .map((selector) => document.querySelector(selector))
        .concat(steps)
        .map(box),
    };
  });
}

// still answers where everything is once two looks in a row agree: a canvas is fitted a moment after it is made
// or shown again.
async function still(page) {
  await page.locator('[data-flow-canvas]').waitFor();
  let last = await placed(page);
  for (let end = Date.now() + 5000; Date.now() < end;) {
    await settled(page);
    const now = await placed(page);
    if (now.same && JSON.stringify(now.boxes) === JSON.stringify(last.boxes)) return now;
    last = now;
  }
  return assert.fail('the chain did not come to rest');
}

async function insideHours(service) {
  const {context, host, app, state} = service;
  const verify = watch(context, host);
  const page = await context.newPage();
  const {request, goto, names, finished, upload, add} = helpers(service, page);
  try {
    // Prompts is the first page, and the old address of Tonight leads to it.
    await page.goto(app);
    await page.locator('[data-route=prompts]').waitFor();
    await heading(page, 'The chain is empty').waitFor();
    await goto('tonight');
    await page.waitForURL(app + '#prompts');
    await heading(page, 'The chain is empty').waitFor();
    assert.equal(await role(page, 'link', 'Tonight').count(), 0, 'Tonight is still in the menu');

    // Inside the working hours nothing is to be started by hand.
    await hours(page)
      .filter({hasText: /^Working hours are open/})
      .waitFor();
    assert.equal(await button(page, 'Run now').count(), 0, 'Run now shows inside working hours');
    await shots(page, 'chain-empty', () => heading(page, 'The chain is empty').waitFor());

    // A prompt that is added starts by itself.
    await upload('first.md', '# First\n\n[HOLD:first]\n');
    await whenItStarts(page).filter({hasText: 'Starts right away.'}).waitFor();
    assert.equal(
      await button(page, 'Run now instead').count(),
      0,
      'Run now instead shows where the prompt starts by itself',
    );
    assert.equal(
      await page.getByRole('radio').count(),
      0,
      'the add form still has choices of when',
    );
    await add('first.md', 'Starts right away.');
    await held(state, 'first');
    await runLink(page).waitFor();
    const first = decodeURIComponent((await runLink(page).getAttribute('href')).slice(5));
    await stands(page, 'first.md', /Running since/);
    assert.deepEqual(await names(), [], 'the prompt that runs is still ahead in the chain');
    for (const control of ['Pause', 'Stop'])
      await button(page.locator('[data-chain-status]'), control).waitFor();

    // A second one, added while the first runs, waits behind that run.
    await upload('second.md', '# Second\n\n[HOLD:second]\n');
    await add('second.md', `Starts after run ${first}.`);
    await stands(page, 'second.md', 'Next');
    assert.deepEqual(await names(), ['second.md']);
    assert.equal((await request('/status')).runs.length, 1, 'the second prompt started too early');
    await shots(page, 'chain-running', () => stands(page, 'first.md', /Running since/));

    // Reading the state again moves nothing and makes no new canvas. The page asks for the status without a
    // limit; the shell around it asks with one.
    const before = await still(page);
    for (let read = 0; read < 2; read += 1)
      await page.waitForResponse(
        (response) => response.ok() && response.url().endsWith('/api/status'),
      );
    await settled(page);
    const after = await placed(page);
    assert.ok(after.same, 'a read of the state made the canvas again');
    assert.deepEqual(after.boxes, before.boxes, 'a read of the state moved the chain');

    // A reload shows the same chain.
    await page.reload();
    await stands(page, 'first.md', /Running since/);
    await stands(page, 'second.md', 'Next');
    assert.equal(new URL(page.url()).hash, '#prompts');

    // When the first run ends, the second prompt starts by itself.
    await release(state, 'first');
    await held(state, 'second');
    const firstRun = await finished(first);
    assert.deepEqual(
      firstRun.steps.map((step) => [step.name, step.status]),
      [['first.md', 'done']],
    );
    await stands(page, 'second.md', /Running since/);
    const {runs} = await request('/status');
    assert.equal(runs.length, 2, 'the second prompt did not get a run of its own');
    const second = runs.find((run) => run.id !== first);
    assert.deepEqual(
      second.steps.map((step) => step.name),
      ['second.md'],
    );
    assert.ok(
      Date.parse(second.started) >= Date.parse(firstRun.finished),
      'the second prompt started before the first run ended',
    );
    assert.deepEqual(await names(), []);

    await release(state, 'second');
    await finished(second.id);
    await hours(page)
      .filter({hasText: /^Working hours are open/})
      .waitFor();
    await role(hours(page), 'link', second.id).waitFor();
    await stands(page, 'second.md', /Done/);
    verify();
  } catch (error) {
    await printPageState(page);
    throw error;
  }
}

async function outsideHours(now, service) {
  const {context, host} = service;
  const verify = watch(context, host);
  const page = await context.newPage();
  const {request, goto, names, finished, upload, add} = helpers(service, page);
  const {text: at} = opening(now);
  try {
    // Outside the working hours the pages say when they open, and a prompt waits for that.
    await goto('prompts');
    await hours(page)
      .filter({hasText: `Working hours open ${at}.`})
      .waitFor();
    await upload('later.md', '# Later\n\nWait for the working hours.');
    const atTheOpening = `Starts ${at}, when working hours begin.`;
    await whenItStarts(page).filter({hasText: atTheOpening}).waitFor();
    await button(page, 'Run now instead').waitFor();
    await page.getByText('Starts now, as a run of its own.', {exact: true}).waitFor();
    await shots(page, 'add-when', () =>
      whenItStarts(page).filter({hasText: atTheOpening}).waitFor(),
    );
    await add('later.md', atTheOpening);
    await stands(page, 'later.md', at);
    assert.deepEqual(await names(), ['later.md']);
    assert.deepEqual(
      (await request('/status')).runs ?? [],
      [],
      'a prompt started outside working hours',
    );

    // Pick is a button, and says so once it is picked.
    await request('/queue', 'POST', {
      name: 'other.md',
      content: '# Other\n\nA line of its own.',
      new_chain: true,
    });
    await page.reload();
    await stands(page, 'other.md', at);
    await upload('after.md', '# After\n\nGo on from later.');
    const pick = page.getByRole('button', {name: /^Run after \S+ later\.md$/});
    const other = page.getByRole('button', {name: /^Run after \S+ other\.md$/});
    await pick.waitFor();
    const look = await pick.evaluate((element) => {
      const style = getComputedStyle(element);
      return {
        border: parseFloat(style.borderTopWidth),
        fill: style.backgroundColor,
        height: element.offsetHeight,
        text: element.innerText.trim(),
      };
    });
    assert.equal(look.text, 'Pick');
    assert.ok(look.border >= 1, 'Pick has no border');
    assert.notEqual(look.fill, 'rgba(0, 0, 0, 0)', 'Pick has no fill');
    assert.ok(look.height >= 32, `Pick is ${look.height} px high`);
    await pick.click();
    assert.equal(await pick.getAttribute('aria-pressed'), 'true');
    assert.equal((await pick.innerText()).trim(), 'Picked');
    assert.equal(await other.getAttribute('aria-pressed'), 'false');
    await shots(page, 'pick', () => pick.getByText('Picked', {exact: true}).waitFor());
    await page.setViewportSize(phone);
    for (const row of [pick, other]) {
      const height = await row.evaluate((element) => element.offsetHeight);
      assert.ok(height >= 44, `a pick is ${height} px high on a phone`);
    }
    assert.equal(await pick.getAttribute('aria-pressed'), 'true');
    await page.setViewportSize(desktop);
    await add('after.md', /^Starts after \S+ later\.md\.$/);
    await stands(page, 'after.md', /After \S+ later\.md/);

    // The next run of a recurring prompt that is switched on stands in the same picture.
    await request('/schedules', 'POST', {
      id: 'weekly-check',
      prompt: 'Check what changed this week.',
      settings: {
        version: 1,
        name: 'Weekly check',
        enabled: true,
        timezone: 'UTC',
        schedule: {type: 'daily', at: dailySchedule(now).start},
      },
    });
    await page.reload();
    await card(page, 'Weekly check').filter({hasText: 'Recurring'}).filter({hasText: at}).waitFor();
    await shots(page, 'chain-ahead', () => stands(page, 'Weekly check', at));

    // Run now instead starts one prompt at once, and the chain keeps waiting.
    await upload('now.md', '# Now\n\nRun only this file.');
    const started = page.waitForResponse(
      (reply) => reply.url().endsWith('/api/runs') && reply.request().method() === 'POST',
    );
    await button(page, 'Run now instead').click();
    const immediate = await (await started).json();
    await heading(page, immediate.id).waitFor();
    const run = await finished(immediate.id);
    assert.deepEqual(
      run.steps.map((step) => step.name),
      ['now.md'],
    );
    assert.deepEqual(await names(), ['later.md', 'other.md', 'after.md']);

    // Sixty prompts stay readable: the view takes in the ones at the front, not all of them.
    let last = '';
    for (let index = 3; index < 60; index += 1) {
      const {entry} = await request('/queue', 'POST', {
        name: `step-${String(index).padStart(2, '0')}.md`,
        content: `# Step ${index}\n\nOne of many.`,
        ...(index % 6 === 3 ? {new_chain: true} : {after: [last]}),
      });
      last = entry.id;
    }
    assert.equal((await names()).length, 60);
    await goto('prompts');
    await shots(page, 'chain-long', () => stands(page, 'later.md', at));
    await still(page);
    const front = await card(page, 'later.md').evaluate((element) => {
      const step = element.getBoundingClientRect();
      const canvas = element.closest('[data-flow-canvas]').getBoundingClientRect();
      return {
        width: step.width,
        inside:
          step.left >= canvas.left &&
          step.right <= canvas.right &&
          step.top >= canvas.top &&
          step.bottom <= canvas.bottom,
      };
    });
    assert.ok(front.inside, 'the first prompt ahead is outside the view');
    assert.ok(front.width >= 150, `a prompt of the long chain is ${front.width} px wide`);
    verify();
  } catch (error) {
    await printPageState(page);
    throw error;
  }
}

async function main() {
  const browser = await chromium.launch(
    process.env.NIGHTAGENT_CHROMIUM ? {executablePath: process.env.NIGHTAGENT_CHROMIUM} : {},
  );
  try {
    const service = {basePath: '', viewport: desktop, more};
    // Working hours of every day, the whole day: they are open during this script.
    const open = {days: everyDay, start: '00:00', stop_after: '', timezone: 'UTC'};
    await withService(browser, {...service, port: firstPort, schedule: open}, insideHours);
    // One moment decides the closed working hours and what the pages say of them.
    const now = new Date();
    await withService(
      browser,
      {...service, port: firstPort + 1, schedule: dailySchedule(now)},
      (running) => outsideHours(now, running),
    );
    console.log(
      'The chain started its prompts by itself inside working hours and waited outside them.',
    );
  } finally {
    await browser.close();
  }
}

main().catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
