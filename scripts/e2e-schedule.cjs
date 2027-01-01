'use strict';

const assert = require('node:assert/strict');
const {atRest, until} = require('./e2e-locator.cjs');
const {checkCanvas} = require('./e2e-screenshot-support.cjs');
const {dailySchedule, opening, withService} = require('./e2e-schedule-support.cjs');
const {launch} = require('./e2e-browser.cjs');

const firstPort = Number(process.env.NIGHTAGENT_E2E_SCHEDULE_PORT || 18380);

async function runCase(browser, basePath, port) {
  const viewport = {width: 1440, height: 1000};
  // One moment decides the working hours and what the pages say of them.
  const now = new Date();
  const options = {basePath, port, schedule: dailySchedule(now), viewport};
  await withService(browser, options, async ({context, host, app, api}) => {
    const errors = [];
    const external = [];
    context.on('request', (request) => {
      if (!request.url().startsWith(host + '/') && !request.url().startsWith('data:'))
        external.push(request.url());
    });
    const page = await context.newPage();
    // The Queue opens as a List with three steps or fewer; this script looks at the Flow.
    await page.addInitScript(() => localStorage.setItem('nightagent.flow.view.queue', 'flow'));
    page.on('pageerror', (error) => errors.push(String(error)));
    page.on('console', (message) => {
      if (message.type() === 'error' && !/status of (409|412)/.test(message.text()))
        errors.push(message.text());
    });
    const queueRequest = (method, data) => context.request.fetch(api + '/queue', {method, data});
    const queueState = async () => await (await context.request.get(api + '/queue')).json();

    const seed = await queueRequest('POST', {
      name: 'baseline.md',
      content: '# Baseline\n\nAn existing chain.',
      new_chain: true,
    });
    assert.equal(seed.status(), 201, 'could not seed a baseline chain under ' + (basePath || '/'));
    // The working hours of this service are closed, so what is added here waits for them.
    const atTheOpening = `Starts ${opening(now).text}, when working hours begin.`;
    const chain = page.getByRole('tab', {name: /^Queue/});
    const whenItStarts = page.getByRole('status', {name: 'When it starts'});
    const addPrompt = page.getByRole('button', {name: 'Add to queue', exact: true});
    await page.goto(app + '#prompts');
    await page.getByRole('button', {name: /Details .* baseline\.md/}).waitFor();
    assert.equal(await chain.getAttribute('aria-selected'), 'true');

    async function openUpload(name, content) {
      await page.getByRole('button', {name: 'Add a prompt'}).click();
      await page.getByRole('heading', {name: 'Add a prompt'}).waitFor();
      await page.getByRole('button', {name: 'Upload', exact: true}).click();
      await page.getByText('Drop a Markdown file here').waitFor();
      await page
        .getByLabel('Choose a Markdown file')
        .setInputFiles({name, mimeType: 'text/markdown', buffer: Buffer.from(content)});
    }
    // The page says when the prompt starts before it is added, and the same afterwards.
    async function add(name, starts = atTheOpening) {
      await whenItStarts.filter({hasText: starts}).waitFor();
      const sentence = (await whenItStarts.innerText()).trim();
      await addPrompt.click();
      await page
        .getByRole('region', {name: 'Notices'})
        .getByText(`${name} was added. ${sentence}`, {exact: true})
        .waitFor();
      await page
        .getByRole('button', {name: new RegExp('Details .* ' + name.replace('.', '\\.'))})
        .waitFor();
    }

    await openUpload('right-now.md', '# Right now\n\nRun only this file.');
    const immediateResponse = page.waitForResponse(
      (reply) => reply.url().endsWith('/api/runs') && reply.request().method() === 'POST',
    );
    await page.getByRole('radio', {name: 'Run now', exact: true}).check();
    await page.getByRole('button', {name: 'Run now', exact: true}).click();
    const immediate = await (await immediateResponse).json();
    await page.getByRole('heading', {name: immediate.id, exact: true}).waitFor();
    await until('the run ' + immediate.id + ' to end every step', () =>
      page.evaluate(
        async ({endpoint, id}) => {
          const response = await fetch(endpoint + '/status?limit=5');
          const status = await response.json();
          const run = status.runs?.find((item) => item.id === id);
          return (
            run?.finished &&
            run.steps?.every((step) => !['queued', 'running'].includes(step.status))
          );
        },
        {endpoint: api, id: immediate.id},
      ),
    );
    const immediateRun = (
      await (await context.request.get(api + '/status?limit=5')).json()
    ).runs.find((run) => run.id === immediate.id);
    assert.ok(immediateRun, 'the immediate run disappeared from status');
    assert.deepEqual(
      immediateRun.steps.map((step) => step.name),
      ['right-now.md'],
    );
    const afterImmediate = await queueState();
    assert.deepEqual(
      afterImmediate.entries.map((entry) => entry.name),
      ['baseline.md'],
    );
    await page.goto(app + '#prompts');
    await page.getByRole('button', {name: /Details .* baseline\.md/}).waitFor();

    const whatItWaitsFor = page.getByRole('status', {name: 'What it waits for'});
    await openUpload('first.md', '# First\n\nA new chain.');
    await whatItWaitsFor.filter({hasText: 'Waits for nothing.'}).waitFor();
    await add('first.md');

    await openUpload('second.md', '# Second\n\nContinue first.');
    const pickFirst = page.getByRole('button', {name: /^Run after .* first\.md$/});
    await pickFirst.click();
    assert.equal(await pickFirst.getAttribute('aria-pressed'), 'true');
    assert.equal((await pickFirst.innerText()).trim(), 'Picked');
    await add('second.md', /^Starts after \S+ first\.md\.$/);

    await page.setViewportSize({width: 390, height: 844});
    await openUpload('join.md', '# Join\n\nCombine both answers.');
    await page.getByRole('button', {name: /Run after .* baseline\.md/}).click();
    await page.getByRole('button', {name: /Run after .* second\.md/}).click();
    await whatItWaitsFor.filter({hasText: /A join\. It waits for/}).waitFor();
    await whatItWaitsFor
      .filter({hasText: /new session given every one of their answers/})
      .waitFor();
    await add('join.md', /^Starts after \S+ baseline\.md and \S+ second\.md\.$/);
    assert.ok(
      await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth),
      'Add phone list overflowed under ' + (basePath || '/'),
    );

    let current = await queueState();
    const join = current.entries.find((entry) => entry.name === 'join.md');
    assert.equal(join.after.length, 2, 'the UI did not create a two-parent join');

    await page.setViewportSize({width: 1440, height: 1000});
    await page.reload();
    await page.locator('[data-flow-canvas]').waitFor();
    await page.waitForFunction(
      (expected) => document.querySelectorAll('.svelte-flow__edge').length === expected,
      join.after.length + 1,
    );
    await checkCanvas(page, page.locator('[data-flow-canvas]'), 'chain-1280');
    await page.setViewportSize({width: 1440, height: 480});
    const canvas = page.locator('[data-flow-canvas]');
    await canvas.hover({position: {x: 150, y: 80}});
    const beforeWheel = await page.evaluate(() => window.scrollY);
    const viewport = canvas.locator('.svelte-flow__viewport');
    const beforeZoom = await atRest('the canvas zoom', () => viewport.getAttribute('style'));
    await page.mouse.wheel(0, 180);
    await page.waitForFunction((before) => window.scrollY > before, beforeWheel);
    assert.equal(
      await viewport.getAttribute('style'),
      beforeZoom,
      'ordinary wheel zoomed the canvas',
    );
    await canvas.hover({position: {x: 150, y: 80}});
    await page.keyboard.down('Control');
    try {
      await page.mouse.wheel(0, -180);
      await until(
        'modifier wheel zoom',
        async () => (await viewport.getAttribute('style')) !== beforeZoom,
      );
    } finally {
      await page.keyboard.up('Control');
    }
    await page.setViewportSize({width: 1440, height: 1000});
    await page.reload();
    await canvas.waitFor();
    await page.getByRole('button', {name: `Details ${join.label} join.md`}).click();
    const detail = page.getByRole('dialog', {name: `${join.label} join.md`});
    await detail.getByLabel('Prompt text').fill('# Join edited\n\nCombine the answers carefully.');
    await detail.getByLabel('File name').fill('join-renamed.md');

    const changed = await queueRequest('POST', {
      name: 'intervening.md',
      content: '# Intervening\n\nChange the revision.',
      new_chain: true,
    });
    assert.equal(changed.status(), 201, 'could not change the chain between reads');
    await detail.getByRole('button', {name: 'Save changes'}).click();
    await detail
      .getByRole('alert')
      .getByText(/The queue changed while you were/)
      .waitFor();
    await page.waitForFunction(
      (element) => element.value === 'join-renamed.md',
      await detail.getByLabel('File name').elementHandle(),
    );
    await detail.getByRole('button', {name: 'Save changes'}).click();
    await until('join-renamed.md in the chain', () =>
      page.evaluate(
        async (endpoint) =>
          (await (await fetch(endpoint)).json()).entries.some(
            (entry) => entry.name === 'join-renamed.md',
          ),
        api + '/queue',
      ),
    );

    const renamedDetail = page.getByRole('dialog', {name: `${join.label} join-renamed.md`});
    await renamedDetail.getByRole('button', {name: 'Remove from the queue'}).click();
    const confirmation = renamedDetail.getByRole('alertdialog', {name: 'Remove join-renamed.md?'});
    await confirmation
      .getByText(/The steps after it will wait for what this one waited for/)
      .waitFor();
    await confirmation.getByRole('button', {name: 'Remove prompt'}).click();
    await renamedDetail.waitFor({state: 'detached'});
    current = await queueState();
    assert.equal(
      current.entries.some((entry) => entry.name === 'join-renamed.md'),
      false,
      'the removed prompt is still in the chain',
    );
    assert.ok(
      await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth),
      'The chain overflowed on a desktop under ' + (basePath || '/'),
    );
    assert.deepEqual(external, []);
    assert.deepEqual(errors, []);
  });
}

async function main() {
  const browser = await launch();
  try {
    await runCase(browser, '', firstPort);
    await runCase(browser, '/night', firstPort + 1);
    console.log('Adding prompts to the chain passed in the browser under / and /night/.');
  } finally {
    await browser.close();
  }
}

main().catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
