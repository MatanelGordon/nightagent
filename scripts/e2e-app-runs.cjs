'use strict';

const assert = require('node:assert/strict');
const {spawn} = require('node:child_process');
const {
  access,
  appendFile,
  cp,
  mkdir,
  mkdtemp,
  rm,
  unlink,
  watch,
  writeFile,
} = require('node:fs/promises');
const {homedir, tmpdir} = require('node:os');
const path = require('node:path');
const {chromium} = require(process.env.NIGHTAGENT_PLAYWRIGHT || 'playwright-core');
const {
  DOCUMENTATION_SCREENSHOT_STYLE,
  capture,
  checkCanvas,
} = require('./e2e-screenshot-support.cjs');

const root = path.resolve(__dirname, '..');
const port = process.env.NIGHTAGENT_E2E_PORT || '18080';
const modelPort = process.env.NIGHTAGENT_E2E_VLLM_PORT || '18991';
const url = 'http://127.0.0.1:' + port;
const screenshots = process.env.NIGHTAGENT_SCREENSHOTS || path.join(root, 'docs', 'screenshots');
const timeout = 18000;
const sleep = (milliseconds) => new Promise((resolve) => setTimeout(resolve, milliseconds));

async function waitForFile(filename) {
  try {
    await access(filename);
    return;
  } catch {
    // The file may not exist before the watcher starts.
  }
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), timeout);
  try {
    const events = watch(path.dirname(filename), {signal: controller.signal});
    try {
      await access(filename);
      return;
    } catch {
      // The file may still not exist after the watcher starts.
    }
    for await (const event of events) {
      if (String(event.filename) !== path.basename(filename)) continue;
      try {
        await access(filename);
        return;
      } catch {
        // A matching watch event can arrive before the file is visible.
      }
    }
  } catch (error) {
    if (controller.signal.aborted)
      throw new Error('Timed out waiting for ' + path.basename(filename));
    throw error;
  } finally {
    clearTimeout(timer);
    controller.abort();
  }
}

async function healthy(child, endpoint, lastOutput) {
  const end = Date.now() + 6000;
  while (Date.now() < end) {
    if (child.exitCode !== null) throw new Error(lastOutput());
    try {
      if ((await fetch(endpoint)).ok) return;
    } catch {
      // The service may not have opened its port yet.
    }
    await sleep(100);
  }
  throw new Error('Service unavailable at ' + endpoint + '\n' + lastOutput());
}

async function checkStep(page, runID) {
  const size = page.viewportSize();
  await page.setViewportSize({width: 1280, height: 900});
  const header = page.locator('[data-route=step] > header');
  const button = (name) => header.getByRole('button', {name, exact: true});
  await button('Regenerate report').waitFor();
  await page.evaluate(() => document.fonts.ready);
  const retry = await button('Retry').boundingBox();
  const report = await button('Regenerate report').boundingBox();
  assert.equal(retry.y, report.y, 'Retry and Regenerate report have different tops');
  for (const name of ['Retry', 'Rerun chain from here']) {
    // The note starts where the button is seen to start: its frame, or its icon when it has none.
    const starts = await button(name).evaluate((action) => {
      const words = document.createRange();
      words.selectNodeContents(action.nextElementSibling);
      const seen = action.classList.contains('btn-quiet') ? action.querySelector('svg') : action;
      return [seen, words].map((item) => item.getBoundingClientRect().x);
    });
    assert.ok(Math.abs(starts[0] - starts[1]) <= 1, name + ' and its note start at ' + starts);
  }
  const run = header.getByRole('link', {name: runID, exact: true});
  assert.equal(await run.evaluate((link) => link.getClientRects().length), 1, 'run name wraps');
  await capture(page, 'step-1280');
  await page.setViewportSize(size);
}

async function main() {
  const temp = await mkdtemp(path.join(tmpdir(), 'nightagent-e2e-'));
  const children = [];
  let browser;
  const boot = (bin, args, extra = {}) => {
    let text = '';
    const child = spawn(path.join(root, 'build', bin), args, {
      cwd: root,
      env: {...process.env, ...extra},
      stdio: ['ignore', 'pipe', 'pipe'],
    });
    child.stdout.on('data', (chunk) => {
      text += chunk;
    });
    child.stderr.on('data', (chunk) => {
      text += chunk;
    });
    child.on('error', (error) => {
      text += error.message;
    });
    children.push(child);
    return [child, () => text];
  };

  try {
    await mkdir(path.join(temp, 'share', 'inbox'), {recursive: true});
    await mkdir(screenshots, {recursive: true});
    await cp(path.join(root, 'templates'), path.join(temp, 'templates'), {recursive: true});
    const holdHarness = path.join(temp, 'hold-harness.cjs');
    await writeFile(
      holdHarness,
      `'use strict';
const {existsSync, watch, writeFileSync} = require('node:fs');
const {spawn} = require('node:child_process');
const path = require('node:path');

(async () => {
  const [command, ...args] = process.argv.slice(2);
  const hold = /\\[HOLD:([^\\]]+)\\]/.exec(args.join(' '));
  if (hold) {
    const state = process.env.FAKE_CLAUDE_STATE;
    const release = path.join(state, hold[1] + '.release');
    writeFileSync(path.join(state, hold[1] + '.held'), '');
    if (!existsSync(release)) await new Promise(resolve => {
      const watcher = watch(state, (_event, filename) => {
        if (String(filename) === path.basename(release) && existsSync(release)) { watcher.close(); resolve(); }
      });
      if (existsSync(release)) { watcher.close(); resolve(); }
    });
  }
  const child = spawn(command, args, {stdio: 'inherit'});
  for (const signal of ['SIGINT', 'SIGTERM']) process.on(signal, () => child.kill(signal));
  child.on('exit', (code, signal) => signal ? process.kill(process.pid, signal) : process.exit(code ?? 1));
})().catch(error => { console.error(error); process.exit(1); });
`,
    );
    const config = path.join(temp, 'nightagent.yaml');
    await writeFile(
      config,
      JSON.stringify({
        schedule: {days: [], stop_after: ''},
        recurring: {enabled: true, scripts_enabled: true, scan_interval: '1s'},
        budget: {retry_minutes: 0.005, max_retries: 0, exit_codes: null},
        harness: {
          command: [
            process.execPath,
            holdHarness,
            path.join(root, 'build', 'fake-claude'),
            '-p',
            '{prompt}',
          ],
          timeout: '30s',
        },
        report: {url: 'http://127.0.0.1:' + modelPort, model: 'e2e-model', retry_interval: '250ms'},
        server: {bind: '127.0.0.1', port: Number(port), base_path: '/night'},
      }),
    );
    await writeFile(
      path.join(temp, 'share', 'inbox', '1a-budget.md'),
      '[BUDGET:1] [SLEEP:1s] Simulate an overnight step.',
    );
    await writeFile(
      path.join(temp, 'share', 'inbox', '2a-local-check.md'),
      '## Check\n\n**Review** the new prompt.',
    );
    await writeFile(
      path.join(temp, 'share', 'inbox', '3a-follow-up.md'),
      '[HTML] Run after the budget wait.',
    );
    await writeFile(
      path.join(temp, 'share', 'inbox', '1b-review.md'),
      '[HOLD:review] Run independently.',
    );

    const [model, modelOutput] = boot('fake-vllm', ['-address', '127.0.0.1:' + modelPort]);
    const [agent, output] = boot('nightagent', ['-config', config, 'serve'], {
      VLLM_URL: 'http://127.0.0.1:' + modelPort,
      VLLM_MODEL: 'e2e-model',
      FAKE_CLAUDE_STATE: temp,
    });
    await healthy(agent, url + '/healthz', output);
    browser = await chromium.launch(
      process.env.NIGHTAGENT_CHROMIUM ? {executablePath: process.env.NIGHTAGENT_CHROMIUM} : {},
    );
    const context = await browser.newContext({viewport: {width: 1440, height: 1000}});
    const errors = [];
    const external = [];
    context.on('request', (request) => {
      if (!request.url().startsWith(url + '/') && !request.url().startsWith('data:'))
        external.push(request.url());
    });
    const page = await context.newPage();
    page.on('pageerror', (error) => errors.push(String(error)));
    const expectedRefusal = /status of (404|409|412|422) /;
    page.on('console', (message) => {
      if (message.type() === 'error' && !expectedRefusal.test(message.text()))
        errors.push(message.text());
    });
    page.setDefaultTimeout(timeout);

    const goto = (route) => page.goto(url + '/night/' + (route ? '#' + route : ''));
    const heading = (name) => page.getByRole('heading', {name, exact: true}).first();
    const shot = async (name) => {
      await page.evaluate(async () => {
        await document.fonts.ready;
        window.scrollTo(0, 0);
      });
      for (const frame of page.frames()) {
        const text = await frame.evaluate(() => document.body.innerText);
        assert.ok(!text.includes(homedir()), name + ' shows the home folder');
      }
      await page.screenshot({
        path: path.join(screenshots, name + '.png'),
        fullPage: true,
        animations: 'disabled',
        style: DOCUMENTATION_SCREENSHOT_STYLE,
      });
    };

    let statusCalls = 0;
    page.on('request', (request) => {
      if (request.url().includes('/api/status')) statusCalls += 1;
    });
    await goto('tonight');
    await heading('Tonight').waitFor();
    for (let end = Date.now() + 6000; statusCalls < 2 && Date.now() < end;) await sleep(100);
    assert.ok(statusCalls >= 2, `status did not poll (saw ${statusCalls} request)`);
    // A status request that never answers does not stop later polling.
    await page.route('**/api/status*', () => {}, {times: 1});
    const callsBeforeStall = statusCalls;
    for (let end = Date.now() + 6000; statusCalls < callsBeforeStall + 2 && Date.now() < end;)
      await sleep(100);
    assert.ok(
      statusCalls >= callsBeforeStall + 2,
      'polling stopped behind one slow status request',
    );
    await page.unroute('**/api/status*');
    errors.splice(
      0,
      errors.length,
      ...errors.filter((text) => !/ERR_(ABORTED|TIMED_OUT|FAILED)/.test(text)),
    );
    await page.getByRole('button', {name: 'Run now', exact: true}).click();
    const budgetLink = page.getByRole('link', {name: /1a-budget\.md/}).first();
    await budgetLink.waitFor();
    await waitForFile(path.join(temp, 'review.held'));
    // Tonight canvas fills its container and is at least 100 px taller than the Run canvas.
    const tonightCanvas = page.locator(
      '[aria-label^="Tonight\'s run "][aria-label$=" flow canvas"] [data-flow-canvas]',
    );
    await tonightCanvas.waitFor();
    const tonightCanvasBox = await tonightCanvas.boundingBox();
    const tonightContainerBox = await tonightCanvas.locator('..').boundingBox();
    assert.ok(tonightCanvasBox && tonightContainerBox, 'Tonight canvas has no layout box');
    assert.ok(
      Math.abs(tonightCanvasBox.width - tonightContainerBox.width) <= 2,
      'Tonight canvas does not fill its container',
    );
    await shot('tonight-desktop');

    // Updating node text must leave the focused link in place.
    const reviewLink = page.getByRole('link', {name: /1b-review\.md/}).first();
    await reviewLink.focus();
    const reviewCard = reviewLink.locator('xpath=ancestor::article');
    const before = await reviewCard.innerText();
    await reviewLink.evaluate((element) => {
      window.watchedLink = element;
    });
    const waiting = await context.newPage();
    const runID = (await reviewLink.getAttribute('href')).split('/')[1];
    await waiting.goto(url + '/night/#report/' + runID + '/1b-review.md');
    await waiting
      .getByRole('heading', {name: /Nothing to show here|The report is being written/})
      .waitFor();
    const statusAfterRelease = page.waitForResponse(
      (response) => response.ok() && response.url().includes('/api/status'),
    );
    await writeFile(path.join(temp, 'review.release'), '');
    await statusAfterRelease;
    await page.waitForFunction(
      (text) => window.watchedLink.closest('article').innerText !== text,
      before,
    );
    assert.equal(
      await page.evaluate(
        () => document.activeElement === window.watchedLink && window.watchedLink.isConnected,
      ),
      true,
      'a live update dropped focus',
    );
    await waiting
      .frameLocator('iframe')
      .getByRole('heading', {name: 'Overnight session summary'})
      .waitFor();
    assert.equal(
      await waiting.evaluate(() => document.body.classList.contains('viewing')),
      true,
      'the report opened in the wrong layout',
    );
    await waiting.close();

    await budgetLink.click();
    await heading('1a-budget.md').waitFor();
    const log = page.getByRole('log', {name: 'Log lines'});
    await log
      .getByText(/Fake Claude started/)
      .first()
      .waitFor();
    const follow = page.getByRole('button', {name: 'Follow', exact: true});
    await follow.click();
    assert.equal(await follow.getAttribute('aria-pressed'), 'false');
    await page.getByRole('button', {name: 'Resume following'}).waitFor();
    await shot('step-desktop');
    await checkStep(page, runID);
    const stepRoute = new URL(page.url()).hash.slice(1);
    assert.equal(stepRoute.split('/')[1], runID);

    // Run again schedules a kept copy through Add; it is separate from Retry in place.
    const stepRunAgain = page.getByRole('link', {name: 'Run again', exact: true});
    assert.equal(
      await stepRunAgain.getAttribute('href'),
      '#prompts/add/history/' + runID + '/1a-budget.md',
    );
    await stepRunAgain.click();
    assert.equal(new URL(page.url()).hash, '#prompts/add/history/' + runID + '/1a-budget.md');
    await goto(stepRoute);
    await heading('1a-budget.md').waitFor();

    // Leaving while another route loads does not stop the stream, and the tail has no duplicates.
    await page.evaluate(() => {
      location.hash = '#runs';
    });
    await heading('Runs').waitFor();
    await page.goBack();
    await heading('1a-budget.md').waitFor();
    await appendFile(
      path.join(temp, 'share', 'results', runID, '.state', '1a-budget.md.log'),
      'Written after Back\n',
    );
    const returnedLog = page.getByRole('log', {name: 'Log lines'});
    await returnedLog.getByText('Written after Back', {exact: true}).waitFor();
    assert.equal(
      (await returnedLog.textContent()).split('Written after Back').length,
      2,
      'the log shows a line twice',
    );

    await page.getByRole('link', {name: runID, exact: true}).first().click();
    await heading(runID).waitFor();
    const runRoute = new URL(page.url()).hash.slice(1);
    const runCanvas = page.locator(`[aria-label="Run ${runID} flow canvas"] [data-flow-canvas]`);
    await runCanvas.waitFor();
    await checkCanvas(page, runCanvas, 'run-1280');
    const runCanvasBox = await runCanvas.boundingBox();
    assert.ok(runCanvasBox, 'Run canvas has no layout box');
    assert.ok(
      tonightCanvasBox.height >= runCanvasBox.height + 100,
      'Tonight canvas is not 100 px taller than the Run canvas',
    );
    await page.getByRole('button', {name: 'Run again', exact: true}).click();
    const runAgainMenu = page.getByRole('menu', {name: 'Run again'});
    await runAgainMenu.getByRole('menuitem', {name: 'All prompts'}).click();
    assert.equal(
      new URL(page.url()).hash,
      '#prompts/add/history/' +
        runID +
        '/1a-budget.md,2a-local-check.md,3a-follow-up.md,1b-review.md',
    );
    await goto(runRoute);
    await heading(runID).waitFor();
    await page.getByRole('button', {name: 'List'}).click();
    await page.getByRole('list', {name: `Run ${runID} as a list`}).waitFor();
    await shot('run-desktop');

    await goto('runs');
    await heading('Runs').waitFor();
    const runRow = page
      .getByRole('row')
      .filter({has: page.getByRole('link', {name: runID, exact: true})});
    await runRow.getByRole('link', {name: 'Run again', exact: true}).click();
    assert.equal(
      new URL(page.url()).hash,
      '#prompts/add/history/' +
        runID +
        '/1a-budget.md,2a-local-check.md,3a-follow-up.md,1b-review.md',
    );

    // Old run metadata remains visible after the machine-wide Git removal.
    await page.route('**/api/status*', async (request) => {
      const response = await request.fetch({headers: {accept: 'application/json'}});
      const body = await response.json();
      const old = body.runs
        .find((run) => run.id === runID)
        ?.steps.find((step) => step.name === '1a-budget.md');
      if (old) Object.assign(old, {commits: 'abc123 Make a file', diff: '1\t0\tmade.txt'});
      await request.fulfill({
        response,
        json: body,
        headers: {...response.headers(), etag: '"legacy"'},
      });
    });
    await goto('step/' + runID + '/1a-budget.md');
    await heading('1a-budget.md').waitFor();
    await page.getByRole('tab', {name: 'Details'}).click();
    await page.getByText('abc123 Make a file').waitFor();
    assert.match(
      await page.getByRole('link', {name: 'Diff', exact: true}).getAttribute('href'),
      /results\/.*1a-budget\.diff$/,
    );
    await page.unroute('**/api/status*');

    await goto('report/' + runID + '/1a-budget.md');
    const frame = page.frameLocator('iframe.document');
    await frame.getByRole('heading', {name: 'Overnight session summary'}).waitFor();
    const viewerRoute = new URL(page.url()).hash.slice(1);
    await shot('viewer-desktop');
    await shot('report-desktop');
    await page.evaluate(() => {
      const node = document.querySelector('iframe');
      let loads = 0;
      node.addEventListener('load', () => loads++);
      window.frameLoads = () => loads + (node.isConnected ? 0 : 100);
    });
    for (let count = 0; count < 2; count++) {
      await page.waitForResponse(
        (response) => response.ok() && response.url().includes('/api/status'),
      );
    }
    assert.equal(
      await page.evaluate(() => window.frameLoads()),
      0,
      'polling reloaded an unchanged report',
    );

    // Keyboard focus follows the equivalent control between documents and views.
    const next = page.getByRole('link', {name: 'Next', exact: true});
    if (await next.count()) {
      await next.focus();
      await page.keyboard.press('Enter');
      await page.waitForFunction(() => document.activeElement?.textContent?.trim() === 'Next');
    }
    const rawTab = page.getByRole('link', {name: 'Raw output', exact: true});
    await rawTab.focus();
    await page.keyboard.press('Enter');
    await page.waitForFunction(() => location.hash.startsWith('#raw/'));
    await page.waitForFunction(
      () =>
        document.activeElement === document.querySelector('[data-view="raw"][aria-current="page"]'),
    );
    await frame.getByText('The simulated task completed successfully.').waitFor();

    await page.getByRole('link', {name: 'Night overview'}).click();
    await frame
      .getByRole('navigation', {name: 'follow-up'})
      .getByRole('link', {name: 'Page', exact: true})
      .click();
    await page.waitForFunction(() => location.hash.startsWith('#page/'));
    await frame.getByText('Script ran').waitFor();
    await frame.getByText('API blocked').waitFor();
    errors.splice(
      0,
      errors.length,
      ...errors.filter(
        (text) =>
          !/Content Security Policy directive.*connect-src|Refused to connect|Fetch API cannot load/.test(
            text,
          ),
      ),
    );
    assert.equal(
      await page.evaluate(() => document.querySelector('iframe').contentDocument),
      null,
      'a generated page shares the app origin',
    );
    await shot('page-desktop');

    // A missing raw output reaches a stable empty document instead of reloading forever.
    await unlink(path.join(temp, 'share', 'results', runID, '1b-review.md'));
    await goto('raw/' + runID + '/1b-review.md');
    await frame.getByText('does not exist').waitFor();
    await page.evaluate(() => {
      const node = document.querySelector('iframe');
      let loads = 0;
      node.addEventListener('load', () => loads++);
      window.frameLoads = () => loads + (node.isConnected ? 0 : 100);
    });
    for (let count = 0; count < 2; count++) {
      await page.waitForResponse(
        (response) => response.ok() && response.url().includes('/api/status'),
      );
    }
    assert.equal(
      await page.evaluate(() => window.frameLoads()),
      0,
      'a missing output reloads forever',
    );
    errors.splice(0, errors.length, ...errors.filter((text) => !/status of 404/.test(text)));

    await page.setViewportSize({width: 390, height: 844});
    for (const [name, route] of [
      ['tonight', 'tonight'],
      ['runs', 'runs'],
      ['run', runRoute],
      ['step', stepRoute],
      ['viewer', viewerRoute],
    ]) {
      await goto(route);
      await page.locator('h1').first().waitFor();
      assert.ok(
        await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth),
        name + ' overflows at 390 px',
      );
      await shot(name + '-phone');
    }
    await goto(stepRoute);
    await heading('1a-budget.md').waitFor();
    await page.evaluate(() => {
      document.querySelector('h1').textContent =
        'update_project_dependencies_and_fix_login_in_all_services';
    });
    for (const width of [390, 640, 700, 800]) {
      await page.setViewportSize({width, height: 844});
      assert.ok(
        await page.evaluate(
          () =>
            document.documentElement.scrollWidth <= innerWidth &&
            document.querySelector('h1').scrollWidth <= document.querySelector('h1').clientWidth,
        ),
        'a long step name overflows at ' + width,
      );
    }

    assert.deepEqual(external, []);
    assert.deepEqual(errors, []);
    assert.equal(model.exitCode, null, modelOutput());
    console.log(
      'Run flow browser workflows passed at desktop and phone widths. No external requests.',
    );
  } finally {
    if (browser) await browser.close();
    for (const child of children) {
      if (child.exitCode === null) {
        child.kill();
        await Promise.race([new Promise((resolve) => child.once('exit', resolve)), sleep(3000)]);
      }
    }
    await rm(temp, {recursive: true, force: true});
  }
}

main().catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
