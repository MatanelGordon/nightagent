'use strict';

const assert = require('node:assert/strict');
const {spawn} = require('node:child_process');
const {mkdir, mkdtemp, rm, writeFile} = require('node:fs/promises');
const {tmpdir} = require('node:os');
const path = require('node:path');
const {launch} = require('./e2e-browser.cjs');
const {atRest, expectCount, until} = require('./e2e-locator.cjs');
const {dragTo, liesOverDrawer, movesToEveryCorner} = require('./e2e-message-box-support.cjs');
const {printPageState} = require('./e2e-page-diagnostics.cjs');
const {capture} = require('./e2e-screenshot-support.cjs');
const {moreAction} = require('./e2e-step-actions.cjs');
const {endsWithin, limit, limitSetting} = require('./e2e-time.cjs');

const root = path.resolve(__dirname, '..');
const port = Number(process.env.NIGHTAGENT_E2E_NOTICES_PORT || 18421);
const origin = `http://127.0.0.1:${port}`;
const app = origin + '/night/';
const api = app + 'api';
const screenshots = process.env.NIGHTAGENT_SCREENSHOTS || '';
const timeout = limit(18000);
const sleep = (milliseconds) => new Promise((resolve) => setTimeout(resolve, milliseconds));
const requiredShots = [
  'add-prompt',
  'run-again',
  'runs-nothing-scheduled',
  'prompts-first-run',
  'notice',
  'models',
  'model-edit',
];

async function healthy(child, output) {
  const deadline = Date.now() + limit(8000);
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
  await until(
    'the run ' + id + ' to finish',
    () =>
      page.evaluate(
        async ({endpoint, runID}) => {
          const status = await (await fetch(endpoint)).json();
          const run = status.runs?.find((item) => item.id === runID);
          return run?.finished && !run.finished.startsWith('0001-');
        },
        {endpoint: api + '/status?limit=20', runID: id},
      ),
    limit(30000),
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

// On a phone the buttons of a prompt sheet stay at its lower edge, and a message box opens above them,
// with room for the three that may follow it.
async function standsAboveSave(page, name) {
  await request('/queue', 'POST', {name, content: '# Check the phone\n', new_chain: true});
  await page.setViewportSize({width: 390, height: 844});
  await page.goto(app + '#prompts');
  // A real reload: a box that was moved is remembered until the page is loaded again.
  await page.reload();
  await page.getByRole('heading', {name: 'Prompts', exact: true}).first().waitFor();
  await page
    .getByRole('button', {name: new RegExp('^Details \\S+ ' + name.replace('.', '\\.') + '$')})
    .click();
  const sheet = page.getByRole('dialog', {
    name: new RegExp('^\\S+ ' + name.replace('.', '\\.') + '$'),
  });
  await sheet.waitFor();
  const failedPoll = page.waitForResponse(
    (response) => response.url().includes('/api/status') && response.status() === 503,
  );
  await page.route(/\/api\/status/, (route) =>
    route.fulfill({
      status: 503,
      contentType: 'application/json',
      body: JSON.stringify({error: 'Status is unavailable for this browser check.'}),
    }),
  );
  await failedPoll;
  const notice = page.getByRole('alert').filter({
    hasText: 'Prompt timing could not be updated. Try again or check the Activity page.',
  });
  await notice.waitFor();
  const save = sheet.getByRole('button', {name: 'Save changes', exact: true});
  const seen = await atRest('the message box and the Save button', async () => {
    const box = await notice.boundingBox();
    const button = await save.boundingBox();
    const bar = await sheet.locator('[data-notice-floor]').boundingBox();
    return box && button && bar && {box, button, bar};
  });
  await page.unroute(/\/api\/status/);
  const {box, button, bar} = seen;
  const window = await page.evaluate(() => ({width: innerWidth, height: innerHeight}));
  assert.ok(
    button.x >= 0 &&
      button.y >= 0 &&
      button.x + button.width <= window.width &&
      button.y + button.height <= window.height,
    'Save changes is not wholly in the window: ' + JSON.stringify({button, window}),
  );
  assert.equal(bar.y + bar.height, window.height, 'the bar does not reach the lower edge');
  for (const following of [0, 1, 2, 3]) {
    const end = box.y + box.height + following * 32;
    assert.ok(
      end <= button.y,
      `the message box ${following} steps down ends at ${end}, below the top of Save changes at ${button.y}`,
    );
  }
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
    const config = path.join(temp, 'nightagent.yaml');
    await writeFile(
      config,
      JSON.stringify({
        schedule: {days: [], stop_after: '', timezone: 'UTC'},
        folders: {share, schedule_by_name: false},
        budget: {max_retries: 0},
        harness: {
          command: [path.join(root, 'build', 'fake-claude'), '-p', '{prompt}'],
          timeout: limitSetting(20),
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

    browser = await launch();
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
    // The Queue opens as a List with three steps or fewer; this script looks at the Flow.
    await page.addInitScript(() => localStorage.setItem('nightagent.flow.view.queue', 'flow'));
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
      await capture(page, `${name}-${width === 390 ? 'phone' : 'desktop'}`);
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
    // Runs only lists what ran: the line about the queue and Run now are on Prompts, not here.
    const starts = page.getByRole('button', {name: 'Run now', exact: true});
    const reasons = page.locator('p').filter({hasText: /^The queue is empty · Add a prompt$/});
    await heading('No runs yet').waitFor();
    await expectCount(starts, 0);
    await expectCount(reasons, 0);
    assert.equal(
      await page.getByRole('link', {name: 'Open Prompts', exact: true}).getAttribute('href'),
      '#prompts',
    );
    await shotPair('runs-nothing-scheduled');

    await goto('prompts');
    await heading('The queue is empty').waitFor();
    await page
      .getByText('Add a prompt. In working hours it starts by itself.', {exact: true})
      .waitFor();
    await shotPair('prompts-first-run');

    await request('/queue', 'POST', {
      name: 'review.md',
      content: '# Review the release\n\n[FAIL]\n',
      new_chain: true,
    });
    const run = await request('/runs', 'POST', {});
    await waitForRun(page, run.id);
    await goto(`step/${encodeURIComponent(run.id)}/review.md`);
    await heading('review.md').waitFor();
    await (await moreAction(page, 'Run again')).click();
    await heading('Run again').waitFor();
    await shotPair('run-again');

    await goto('prompts');
    await heading('Prompts').waitFor();
    const prompts = page.locator('[data-route=prompts]');
    const retries = page.getByRole('button', {name: 'Retry', exact: true});
    await expectCount(retries, 1);
    await page.locator('[data-flow-canvas]').waitFor();
    await page.evaluate(async () => {
      await document.fonts.ready;
      await new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)));
    });
    const before = await prompts.boundingBox();
    assert.ok(before, 'Prompts has no content box');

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
    const pollNotice = page.getByRole('alert').filter({
      hasText: 'Prompt timing could not be updated. Try again or check the Activity page.',
    });
    await pollNotice.waitFor();
    assert.deepEqual(await prompts.boundingBox(), before, 'the first failed poll moved Prompts');
    const secondFailedPoll = page.waitForResponse(
      (response) => response.url().includes('/api/status') && response.status() === 503,
    );
    await secondFailedPoll;
    await pollNotice.waitFor();
    assert.deepEqual(await prompts.boundingBox(), before, 'repeated failed polls moved Prompts');

    const recovered = page.waitForResponse(
      (response) => response.url().includes('/api/status') && response.status() === 200,
    );
    await page.unroute('**/api/status*');
    await recovered;
    await pollNotice.waitFor({state: 'detached'});
    assert.deepEqual(await prompts.boundingBox(), before, 'poll recovery moved Prompts');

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
      .filter({hasText: 'The step could not be retried. Try again or check the Activity page.'});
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
    await movesToEveryCorner(page, actionNotice);
    await page.setViewportSize({width: 1440, height: 1000});
    await dragTo(page, actionNotice, 1439, 999);

    await goto('settings/models');
    await page.getByRole('button', {name: 'Edit Night model', exact: true}).click();
    await liesOverDrawer(
      page,
      actionNotice,
      page.getByRole('dialog', {name: 'Edit Night model', exact: true}),
    );
    await heading('LLM models').waitFor();
    await page.getByRole('list', {name: 'LLM models', exact: true}).waitFor();
    await shotPair('models');
    await page.getByRole('button', {name: 'Edit Night model', exact: true}).click();
    await page.getByRole('dialog', {name: 'Edit Night model', exact: true}).waitFor();
    await shotPair('model-edit');

    await standsAboveSave(page, 'phone-check.md');

    assert.deepEqual(errors, []);
    await context.close();
    console.log(
      'Notice persistence, the moving message box, stable layout and documentation screenshot workflows passed.',
    );
  } catch (error) {
    if (page) await printPageState(page);
    throw error;
  } finally {
    if (browser) await browser.close();
    if (child && child.exitCode === null) {
      const exited = new Promise((resolve) => child.once('exit', resolve));
      child.kill('SIGTERM');
      if (!(await endsWithin(exited, limit(3000)))) child.kill('SIGKILL');
    }
    await rm(temp, {recursive: true, force: true});
  }
}

main().catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
