'use strict';

const assert = require('node:assert/strict');
const {spawn} = require('node:child_process');
const {mkdir, mkdtemp, rm, writeFile} = require('node:fs/promises');
const {homedir, tmpdir} = require('node:os');
const path = require('node:path');
const {chromium} = require(process.env.NIGHTAGENT_PLAYWRIGHT || 'playwright-core');
const {expectCount} = require('./e2e-locator.cjs');
const {printPageState} = require('./e2e-page-diagnostics.cjs');
const {DOCUMENTATION_SCREENSHOT_STYLE} = require('./e2e-screenshot-support.cjs');

const root = path.resolve(__dirname, '..');
const port = Number(process.env.NIGHTAGENT_E2E_NOTICES_PORT || 18421);
const origin = `http://127.0.0.1:${port}`;
const app = origin + '/night/';
const api = app + 'api';
const screenshots = process.env.NIGHTAGENT_SCREENSHOTS || '';
const timeout = 18000;
const sleep = (milliseconds) => new Promise((resolve) => setTimeout(resolve, milliseconds));
const requiredShots = [
  'add-prompt',
  'run-again',
  'runs-nothing-scheduled',
  'tonight-first-run',
  'notice',
  'models',
  'model-edit',
];

async function healthy(child, output) {
  const deadline = Date.now() + 8000;
  while (Date.now() < deadline) {
    if (child.exitCode !== null) throw new Error(output());
    try {
      if ((await fetch(origin + '/healthz')).ok) return;
    } catch {
      // The service may not have opened its port yet.
    }
    await sleep(100);
  }
  throw new Error('Service unavailable at ' + origin + '\n' + output());
}

async function request(endpoint, method = 'GET', body) {
  const response = await fetch(api + endpoint, {
    method,
    headers: body === undefined ? undefined : {'Content-Type': 'application/json'},
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const answer = await response.json().catch(() => ({}));
  assert.ok(
    response.ok,
    `${method} ${endpoint} answered ${response.status}: ${JSON.stringify(answer)}`,
  );
  return answer;
}

async function waitForRun(page, id) {
  await page.waitForFunction(
    async ({endpoint, runID}) => {
      const status = await (await fetch(endpoint)).json();
      const run = status.runs?.find((item) => item.id === runID);
      return run?.finished && !run.finished.startsWith('0001-');
    },
    {endpoint: api + '/status?limit=20', runID: id},
    {timeout: 30000},
  );
}

function waitForResponses(page, predicate, count) {
  return new Promise((resolve) => {
    let seen = 0;
    const watch = (response) => {
      if (!predicate(response) || ++seen < count) return;
      page.off('response', watch);
      resolve();
    };
    page.on('response', watch);
  });
}

async function main() {
  const temp = await mkdtemp(path.join(tmpdir(), 'nightagent-notices-'));
  const share = path.join(temp, 'share');
  let browser;
  let child;
  let page;
  let output = '';

  try {
    await mkdir(path.join(share, 'inbox'), {recursive: true});
    if (screenshots) await mkdir(screenshots, {recursive: true});
    const config = path.join(temp, 'nightagent.yaml');
    await writeFile(
      config,
      JSON.stringify({
        schedule: {days: [], stop_after: '', timezone: 'UTC'},
        folders: {share, schedule_by_name: false},
        budget: {max_retries: 0},
        harness: {
          command: [path.join(root, 'build', 'fake-claude'), '-p', '{prompt}'],
          timeout: '20s',
        },
        models: [
          {
            id: 'night-model',
            kind: 'openai',
            name: 'Night model',
            url: 'http://model.invalid',
            model: 'review/model',
            context_window: 64000,
            reserved_output: 4096,
            reasoning_effort: '',
            temperature: 0.2,
            request_timeout: '2m',
            chars_per_token: 3,
            uses: ['logs'],
          },
        ],
        server: {bind: '127.0.0.1', port, base_path: '/night'},
      }),
    );
    child = spawn(path.join(root, 'build', 'nightagent'), ['-config', config, 'serve'], {
      cwd: root,
      env: process.env,
      stdio: ['ignore', 'pipe', 'pipe'],
    });
    child.stdout.on('data', (chunk) => {
      output += chunk;
    });
    child.stderr.on('data', (chunk) => {
      output += chunk;
    });
    child.on('error', (error) => {
      output += error.message;
    });
    await healthy(child, () => output);

    browser = await chromium.launch(
      process.env.NIGHTAGENT_CHROMIUM ? {executablePath: process.env.NIGHTAGENT_CHROMIUM} : {},
    );
    const context = await browser.newContext({viewport: {width: 1440, height: 1000}});
    const errors = [];
    context.on('request', (browserRequest) => {
      if (
        !browserRequest.url().startsWith(origin + '/') &&
        !browserRequest.url().startsWith('data:')
      )
        errors.push('outside request: ' + browserRequest.url());
    });
    page = await context.newPage();
    page.setDefaultTimeout(timeout);
    page.on('pageerror', (error) => errors.push('page error: ' + error));
    page.on('console', (message) => {
      if (message.type() === 'error' && !/status of (409|503)/.test(message.text()))
        errors.push('console error: ' + message.text());
    });
    const goto = (route) => page.goto(app + '#' + route);
    const heading = (name) => page.getByRole('heading', {name, exact: true}).first();
    const shot = async (name, width, height) => {
      if (!screenshots) return;
      await page.setViewportSize({width, height});
      await page.evaluate(async () => {
        await document.fonts.ready;
        window.scrollTo(0, 0);
      });
      const text = await page.locator('body').innerText();
      assert.ok(!text.includes(homedir()), name + ' shows the home folder');
      await page.screenshot({
        path: path.join(screenshots, `${name}-${width === 390 ? 'phone' : 'desktop'}.png`),
        fullPage: true,
        animations: 'disabled',
        style: DOCUMENTATION_SCREENSHOT_STYLE,
      });
    };
    const shotPair = async (name) => {
      assert.ok(requiredShots.includes(name), 'unknown documentation screenshot: ' + name);
      await shot(name, 1440, 1000);
      await shot(name, 390, 844);
      await page.setViewportSize({width: 1440, height: 1000});
    };

    await goto('prompts/add');
    await heading('Add a prompt').waitFor();
    await shotPair('add-prompt');

    await goto('runs');
    await heading('Runs').waitFor();
    const expectedEmptyControls = 2;
    const addPrompts = page.getByRole('link', {name: 'Add a prompt', exact: true});
    const reasons = page.locator('p').filter({hasText: /^Nothing is scheduled · Add a prompt$/});
    await expectCount(reasons, expectedEmptyControls);
    for (let index = 0; index < expectedEmptyControls; index += 1)
      await reasons.nth(index).waitFor();
    await expectCount(addPrompts, expectedEmptyControls);
    for (let index = 0; index < expectedEmptyControls; index += 1)
      await addPrompts.nth(index).waitFor();
    const starts = page.getByRole('button', {name: 'Run now', exact: true});
    await expectCount(starts, expectedEmptyControls);
    for (let index = 0; index < expectedEmptyControls; index += 1) {
      const button = starts.nth(index);
      await page.waitForFunction((element) => element.disabled, await button.elementHandle());
    }
    await shotPair('runs-nothing-scheduled');

    await goto('tonight');
    await heading('Tonight').waitFor();
    await page.getByText('Ready for the first run', {exact: true}).waitFor();
    await shotPair('tonight-first-run');

    await request('/queue', 'POST', {
      name: 'review.md',
      content: '# Review the release\n\n[FAIL]\n',
      new_chain: true,
    });
    const run = await request('/runs', 'POST', {});
    await waitForRun(page, run.id);
    await goto(`step/${encodeURIComponent(run.id)}/review.md`);
    await heading('review.md').waitFor();
    await page.getByRole('link', {name: 'Run again', exact: true}).click();
    await heading('Run again').waitFor();
    await shotPair('run-again');

    await goto('tonight');
    await heading('Tonight').waitFor();
    const tonight = page.locator('[data-route=tonight]');
    const retries = page.getByRole('button', {name: 'Retry', exact: true});
    await expectCount(retries, 1);
    await page.locator('[data-flow-canvas]').waitFor();
    await page.evaluate(async () => {
      await document.fonts.ready;
      await new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)));
    });
    const before = await tonight.boundingBox();
    assert.ok(before, 'Tonight has no content box');

    const firstFailedPoll = page.waitForResponse(
      (response) => response.url().includes('/api/status') && response.status() === 503,
    );
    await page.route('**/api/status*', async (route) => {
      await route.fulfill({
        status: 503,
        contentType: 'application/json',
        body: JSON.stringify({error: 'Status is unavailable for this browser check.'}),
      });
    });
    await firstFailedPoll;
    const pollNotice = page
      .getByRole('alert')
      .filter({hasText: 'Tonight could not be updated. Try again or check the Logs page.'});
    await pollNotice.waitFor();
    assert.deepEqual(await tonight.boundingBox(), before, 'the first failed poll moved Tonight');
    const secondFailedPoll = page.waitForResponse(
      (response) => response.url().includes('/api/status') && response.status() === 503,
    );
    await secondFailedPoll;
    await pollNotice.waitFor();
    assert.deepEqual(await tonight.boundingBox(), before, 'repeated failed polls moved Tonight');

    const recovered = page.waitForResponse(
      (response) => response.url().includes('/api/status') && response.status() === 200,
    );
    await page.unroute('**/api/status*');
    await recovered;
    await pollNotice.waitFor({state: 'detached'});
    assert.deepEqual(await tonight.boundingBox(), before, 'poll recovery moved Tonight');

    const retryPath = `/api/runs/${run.id}/review.md/retry`;
    await page.route(
      (url) => url.pathname.endsWith(retryPath),
      (route) =>
        route.fulfill({
          status: 409,
          contentType: 'application/json',
          body: JSON.stringify({
            error: 'The retry was refused for this browser check.',
            code: 'retry_refused',
            retryable: false,
          }),
        }),
      {times: 1},
    );
    await retries.click();
    const actionNotice = page
      .getByRole('alert')
      .filter({hasText: 'The step could not be retried. Try again or check the Logs page.'});
    await actionNotice.waitFor();
    await actionNotice
      .getByText('The retry was refused for this browser check.', {exact: true})
      .waitFor();
    await page.getByText('Service online', {exact: true}).waitFor();
    await shotPair('notice');
    const successfulPolls = waitForResponses(
      page,
      (response) => response.url().includes('/api/status') && response.status() === 200,
      2,
    );
    await successfulPolls;
    await actionNotice.waitFor();
    await actionNotice.getByRole('button', {name: 'Dismiss message', exact: true}).click();
    await actionNotice.waitFor({state: 'detached'});

    await goto('settings/models');
    await heading('LLM models').waitFor();
    await page.getByRole('list', {name: 'LLM models', exact: true}).waitFor();
    await shotPair('models');
    await page.getByRole('button', {name: 'Edit Night model', exact: true}).click();
    await page.getByRole('dialog', {name: 'Edit Night model', exact: true}).waitFor();
    await shotPair('model-edit');

    assert.deepEqual(errors, []);
    await context.close();
    console.log('Notice persistence, stable layout and documentation screenshot workflows passed.');
  } catch (error) {
    if (page) await printPageState(page);
    throw error;
  } finally {
    if (browser) await browser.close();
    if (child && child.exitCode === null) {
      child.kill('SIGTERM');
      await Promise.race([new Promise((resolve) => child.once('exit', resolve)), sleep(3000)]);
      if (child.exitCode === null) child.kill('SIGKILL');
    }
    await rm(temp, {recursive: true, force: true});
  }
}

main().catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
