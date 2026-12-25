'use strict';

const assert = require('node:assert/strict');
const {checkCanvas} = require('./e2e-screenshot-support.cjs');
const {dailySchedule, withService} = require('./e2e-schedule-support.cjs');
const {chromium} = require(process.env.NIGHTAGENT_PLAYWRIGHT || 'playwright-core');

const firstPort = Number(process.env.NIGHTAGENT_E2E_SCHEDULE_PORT || 18380);

async function runCase(browser, basePath, port) {
  const viewport = {width: 1440, height: 1000};
  const options = {basePath, port, schedule: dailySchedule(), viewport};
  await withService(browser, options, async ({context, host, app, api}) => {
    const errors = [];
    const external = [];
    context.on('request', (request) => {
      if (!request.url().startsWith(host + '/') && !request.url().startsWith('data:'))
        external.push(request.url());
    });
    const page = await context.newPage();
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
    await page.goto(app + '#prompts');
    await page.getByRole('heading', {name: 'Next run queue'}).waitFor();

    async function openUpload(name, content) {
      await page.getByRole('button', {name: 'Add a prompt'}).click();
      await page.getByRole('heading', {name: 'Add a prompt'}).waitFor();
      const when = page.getByRole('radiogroup', {name: 'When it runs'});
      await when.getByRole('radio', {name: 'Add to the next scheduled run', exact: true}).check();
      await page.getByText('Drop a Markdown file here').waitFor();
      await page
        .getByLabel('Choose a Markdown file')
        .setInputFiles({name, mimeType: 'text/markdown', buffer: Buffer.from(content)});
    }

    await openUpload('right-now.md', '# Right now\n\nRun only this file.');
    await page.getByRole('radio', {name: 'Run now', exact: true}).check();
    const immediateResponse = page.waitForResponse(
      (reply) => reply.url().endsWith('/api/runs') && reply.request().method() === 'POST',
    );
    await page.getByRole('button', {name: 'Run now', exact: true}).click();
    const immediate = await (await immediateResponse).json();
    await page.getByRole('heading', {name: immediate.id, exact: true}).waitFor();
    await page.waitForFunction(
      async ({endpoint, id}) => {
        const response = await fetch(endpoint + '/status?limit=5');
        const status = await response.json();
        const run = status.runs?.find((item) => item.id === id);
        return (
          run?.finished && run.steps?.every((step) => !['queued', 'running'].includes(step.status))
        );
      },
      {endpoint: api, id: immediate.id},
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
    await page.getByRole('heading', {name: 'Next run queue'}).waitFor();

    await openUpload('first.md', '# First\n\nA new chain.');
    await page.getByRole('switch', {name: 'New chain'}).click();
    await page
      .getByRole('status', {name: 'Schedule result'})
      .getByText(/starts a new chain/)
      .waitFor();
    await page.getByRole('button', {name: 'Schedule', exact: true}).click();
    await page.getByRole('button', {name: /Details .* first\.md/}).waitFor();

    await openUpload('second.md', '# Second\n\nContinue first.');
    const pickFirst = page.getByRole('button', {name: /^Run after .* first\.md$/});
    await pickFirst.click();
    assert.equal(await pickFirst.getAttribute('aria-pressed'), 'true');
    await page.getByRole('button', {name: 'Schedule', exact: true}).click();
    await page.getByRole('button', {name: /Details .* second\.md/}).waitFor();

    await page.setViewportSize({width: 390, height: 844});
    await openUpload('join.md', '# Join\n\nCombine both answers.');
    await page.getByRole('button', {name: /Run after .* baseline\.md/}).click();
    await page.getByRole('button', {name: /Run after .* second\.md/}).click();
    const joinSummary = page.getByRole('status', {name: 'Schedule result'});
    await joinSummary.getByText(/A join\. It waits for/).waitFor();
    await joinSummary.getByText(/new session given every one of their answers/).waitFor();
    await page.getByRole('button', {name: 'Schedule', exact: true}).click();
    await page.getByRole('button', {name: /Details .* join\.md/}).waitFor();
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
      (minimum) => document.querySelectorAll('.svelte-flow__edge').length >= minimum,
      join.after.length + 1,
    );
    await checkCanvas(page, page.locator('[data-flow-canvas]'), 'queue-1280');
    await page.getByRole('button', {name: `Details ${join.label} join.md`}).click();
    const detail = page.getByRole('dialog', {name: `${join.label} join.md`});
    await detail.getByLabel('Prompt text').fill('# Join edited\n\nCombine the answers carefully.');
    await detail.getByLabel('Queued file name').fill('join-renamed.md');

    const changed = await queueRequest('POST', {
      name: 'intervening.md',
      content: '# Intervening\n\nChange the revision.',
      new_chain: true,
    });
    assert.equal(changed.status(), 201, 'could not change the queue between reads');
    await detail.getByRole('button', {name: 'Save changes'}).click();
    await detail
      .getByRole('alert')
      .getByText(/The queue changed while you were choosing/)
      .waitFor();
    await page.waitForFunction(
      (element) => element.value === 'join-renamed.md',
      await detail.getByLabel('Queued file name').elementHandle(),
    );
    await detail.getByRole('button', {name: 'Save changes'}).click();
    await page.waitForFunction(
      async (endpoint) =>
        (await (await fetch(endpoint)).json()).entries.some(
          (entry) => entry.name === 'join-renamed.md',
        ),
      api + '/queue',
    );

    const renamedDetail = page.getByRole('dialog', {name: `${join.label} join-renamed.md`});
    await renamedDetail.getByRole('button', {name: 'Remove from queue'}).click();
    const confirmation = renamedDetail.getByRole('alertdialog', {name: 'Remove queued prompt'});
    await confirmation.getByText(/Its next step will wait for what this one waited for/).waitFor();
    await confirmation.getByRole('button', {name: 'Remove prompt'}).click();
    await renamedDetail.waitFor({state: 'detached'});
    current = await queueState();
    assert.equal(
      current.entries.some((entry) => entry.name === 'join-renamed.md'),
      false,
      'removed entry remains in the queue',
    );
    assert.ok(
      await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth),
      'Queue desktop overflowed under ' + (basePath || '/'),
    );
    assert.deepEqual(external, []);
    assert.deepEqual(errors, []);
  });
}

async function main() {
  const browser = await chromium.launch(
    process.env.NIGHTAGENT_CHROMIUM ? {executablePath: process.env.NIGHTAGENT_CHROMIUM} : {},
  );
  try {
    await runCase(browser, '', firstPort);
    await runCase(browser, '/night', firstPort + 1);
    console.log('Prompt scheduling browser workflows passed under / and /night/.');
  } finally {
    await browser.close();
  }
}

main().catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
