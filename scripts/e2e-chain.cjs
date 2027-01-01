'use strict';

// The chain: a prompt that can run, runs. Inside the working hours it starts by itself, and the next one after
// it; outside them the pages say when they open, and Run now starts one prompt at once. The prompts
// that wait for a step of a run, and the hours that close, are in e2e-chain-links.cjs.

const assert = require('node:assert/strict');
const {launch} = require('./e2e-browser.cjs');
const {closingTime, linked} = require('./e2e-chain-links.cjs');
const {
  button,
  card,
  desktop,
  heading,
  helpers,
  hours,
  phone,
  role,
  runLink,
  settled,
  shots,
  stands,
  watch,
  whenItStarts,
} = require('./e2e-chain-support.cjs');
const {held, holdCommand, release} = require('./e2e-hold-support.cjs');
const {atRest} = require('./e2e-locator.cjs');
const {printPageState} = require('./e2e-page-diagnostics.cjs');
const {dailySchedule, opening, withService} = require('./e2e-schedule-support.cjs');
const {limit, limitSetting} = require('./e2e-time.cjs');

const firstPort = Number(process.env.NIGHTAGENT_E2E_CHAIN_PORT || 18423);
const everyDay = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday'];
// A held step counts against the time limit of the harness, so the limit is long. A step that fails is not
// tried again, so a script sees the failure at once.
const more = {
  harness: {command: holdCommand, timeout: limitSetting(90)},
  budget: {max_retries: 0},
  recurring: {enabled: true},
};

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
  return atRest(
    'the chain',
    async () => {
      const now = await placed(page);
      return now.same && now;
    },
    limit(5000),
  );
}

async function insideHours(service) {
  const {context, host, app, state} = service;
  const verify = watch(context, host);
  const page = await context.newPage();
  // The Queue opens as a List with three steps or fewer; this script looks at the Flow.
  await page.addInitScript(() => localStorage.setItem('nightagent.flow.view.queue', 'flow'));
  const {request, goto, names, finished, upload, add} = helpers(service, page);
  try {
    // Prompts is the first page, and the old address of Tonight leads to it.
    await page.goto(app);
    await page.locator('[data-route=prompts]').waitFor();
    await heading(page, 'The queue is empty').waitFor();
    await goto('tonight');
    await page.waitForURL(app + '#prompts');
    await heading(page, 'The queue is empty').waitFor();
    assert.equal(await role(page, 'link', 'Tonight').count(), 0, 'Tonight is still in the menu');

    // Inside the working hours nothing is to be started by hand.
    await hours(page)
      .filter({hasText: /^Queued prompts start immediately/})
      .waitFor();
    assert.equal(await button(page, 'Run now').count(), 0, 'Run now shows inside working hours');
    await shots(page, 'chain-empty', () => heading(page, 'The queue is empty').waitFor());

    // The page shows no place to drop a file until a file is dragged over it.
    const overlay = page.locator('[data-drop-overlay]');
    const drag = (type) =>
      page.locator('[data-route=prompts]').evaluate((target, type) => {
        const dataTransfer = new DataTransfer();
        dataTransfer.items.add(new File(['# Dragged'], 'dragged.md', {type: 'text/markdown'}));
        target.dispatchEvent(new DragEvent(type, {dataTransfer, bubbles: true, cancelable: true}));
      }, type);
    assert.equal(await overlay.count(), 0, 'the drop overlay shows at rest');
    assert.equal(
      await page.locator('[data-route=prompts] input[type=file]').count(),
      0,
      'the Queue still has a drop zone of its own',
    );
    await drag('dragenter');
    await overlay.waitFor();
    await drag('dragleave');
    await overlay.waitFor({state: 'detached'});

    // A prompt that is added starts by itself.
    await upload('first.md', '# First\n\n[HOLD:first]\n');
    await whenItStarts(page).filter({hasText: 'Starts right away.'}).waitFor();
    assert.equal(
      await page.getByRole('radio', {name: 'Run now', exact: true}).count(),
      0,
      'Run now shows where the prompt starts by itself',
    );
    assert.equal(
      await page.getByRole('radio').count(),
      2,
      'the add form should offer queue and draft choices inside working hours',
    );
    await add('first.md', 'Starts right away.');
    await held(state, 'first');
    await runLink(page).waitFor();
    const first = decodeURIComponent((await runLink(page).getAttribute('href')).slice(5));
    await stands(page, 'first.md', /Running since/);
    await page.getByRole('tab', {name: /^Queue\s*1$/}).waitFor();
    // One step stands in a low band on the page's own ground, not in a grey hall.
    const ground = await page.locator('[data-flow-canvas]').evaluate((canvas) => {
      const colour = (element) => getComputedStyle(element).backgroundColor;
      const dots = canvas.querySelector('.svelte-flow__background');
      return {
        height: canvas.offsetHeight,
        flow: colour(canvas.querySelector('.svelte-flow')),
        dots: dots ? colour(dots) : '',
        page: colour(document.body),
      };
    });
    console.log('flow canvas with one step:', JSON.stringify(ground));
    assert.ok(ground.height <= 200, `one step has a canvas ${ground.height} px high`);
    assert.equal(ground.flow, ground.page, 'the flow canvas is not on the ground of the page');
    assert.ok(
      ['', 'rgba(0, 0, 0, 0)', ground.page].includes(ground.dots),
      `the dots of the canvas are on ${ground.dots}`,
    );
    assert.deepEqual(await names(), [], 'the prompt that runs is still ahead in the chain');
    for (const control of ['Pause', 'Stop'])
      await button(page.locator('[data-chain-status]'), control).waitFor();
    const progress = page.getByRole('progressbar', {name: 'Steps finished'});
    assert.ok(
      Number(await progress.getAttribute('aria-valuenow')) <
        Number(await progress.getAttribute('aria-valuemax')),
    );
    assert.ok(
      await progress
        .locator('[data-finished]')
        .evaluate((element) => element.offsetWidth < element.parentElement.offsetWidth),
    );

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

    // Every Tab stop inside the canvas can be seen: none is an empty box.
    const empty = await page
      .locator('[data-flow-canvas]')
      .first()
      .evaluate((canvas) =>
        [...canvas.querySelectorAll('a[href], button, input, select, textarea, [tabindex]')]
          .filter((element) => element.tabIndex >= 0 && !element.disabled)
          // What is not drawn at all takes no focus.
          .filter((element) => element.checkVisibility())
          .filter((element) => {
            const box = element.getBoundingClientRect();
            return box.width === 0 || box.height === 0;
          })
          .map((element) => element.outerHTML.slice(0, 160)),
      );
    assert.deepEqual(empty, [], 'the canvas has a Tab stop that shows nothing');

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
      .filter({hasText: /^Queued prompts start immediately/})
      .waitFor();
    await role(hours(page), 'link', second.id).waitFor();
    await stands(page, 'second.md', /Done/);
    await card(page, 'second.md').getByText('## Summary', {exact: true}).waitFor();
    await card(page, 'second.md')
      .getByText(/Writing report…|Report ready|Report failed|No report/)
      .waitFor();
    await role(page, 'region', 'Notices')
      .getByRole('status')
      .filter({hasText: 'second.md finished'})
      .getByRole('link', {name: 'View answer'})
      .waitFor();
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
  // The Queue opens as a List with three steps or fewer; this script looks at the Flow.
  await page.addInitScript(() => localStorage.setItem('nightagent.flow.view.queue', 'flow'));
  const {request, goto, names, finished, upload, add} = helpers(service, page);
  const {text: at} = opening(now);
  try {
    // Outside the working hours the pages say when they open, and a prompt waits for that.
    await goto('prompts');
    await hours(page)
      .filter({hasText: `Queued prompts start ${at}.`})
      .waitFor();
    await upload('later.md', '# Later\n\nWait for the working hours.');
    const atTheOpening = `Starts ${at}, when working hours begin.`;
    await whenItStarts(page).filter({hasText: atTheOpening}).waitFor();
    await page.getByRole('radio', {name: 'Run now', exact: true}).waitFor();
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
    // The graph is drawn again for the chosen file; the answer of the service says that it is there.
    await whenItStarts(page).filter({hasText: 'Starts'}).waitFor();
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
    await card(page, 'Weekly check').filter({hasText: 'Schedule'}).filter({hasText: at}).waitFor();
    await shots(page, 'chain-ahead', () => stands(page, 'Weekly check', at));

    // Run now starts one prompt at once, and the chain keeps waiting.
    await upload('now.md', '# Now\n\nRun only this file.');
    const started = page.waitForResponse(
      (reply) => reply.url().endsWith('/api/runs') && reply.request().method() === 'POST',
    );
    await page.getByRole('radio', {name: 'Run now', exact: true}).check();
    await button(page, 'Run now').click();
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
  const browser = await launch();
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
    await withService(browser, {...service, port: firstPort + 2, schedule: open}, linked);
    await closingTime(browser, {...service, port: firstPort + 3});
    console.log(
      'The chain started its prompts by itself inside working hours, waited outside them, waited for steps of runs and took back what the closing hours left.',
    );
  } finally {
    await browser.close();
  }
}

main().catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
