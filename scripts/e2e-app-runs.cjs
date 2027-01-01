'use strict';

const assert = require('node:assert/strict');
const {spawn} = require('node:child_process');
const {appendFile, cp, mkdir, mkdtemp, rm, unlink, writeFile} = require('node:fs/promises');
const {homedir, tmpdir} = require('node:os');
const path = require('node:path');
const {launch} = require('./e2e-browser.cjs');
const {
  DOCUMENTATION_SCREENSHOT_STYLE,
  capture,
  checkCanvas,
} = require('./e2e-screenshot-support.cjs');
const {held, holdCommand, release} = require('./e2e-hold-support.cjs');
const {flowCardsFit} = require('./e2e-flow-card.cjs');
const {atRest} = require('./e2e-locator.cjs');
const {moreAction} = require('./e2e-step-actions.cjs');
const {endsWithin, limit, limitSetting} = require('./e2e-time.cjs');

const root = path.resolve(__dirname, '..');
const port = process.env.NIGHTAGENT_E2E_PORT || '18080';
const modelPort = process.env.NIGHTAGENT_E2E_VLLM_PORT || '18991';
const url = 'http://127.0.0.1:' + port;
const screenshots = process.env.NIGHTAGENT_SCREENSHOTS || path.join(root, 'docs', 'screenshots');
const timeout = limit(18000);
const sleep = (milliseconds) => new Promise((resolve) => setTimeout(resolve, milliseconds));

async function healthy(child, endpoint, lastOutput) {
  const end = Date.now() + limit(6000);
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

// Retry and the three dots share one row: Retry at the left on a phone, the dots at the right end of the
// header. The menu stays inside the window, and a finger can hit its entries on a phone.
async function checkStepActions(page, header, width) {
  await page.setViewportSize({width, height: 900});
  const retry = header.getByRole('button', {name: 'Retry', exact: true});
  const dots = header.getByRole('button', {name: 'More actions', exact: true});
  const [head, first, last] = await atRest('the actions of the step at ' + width + ' px', () =>
    Promise.all([header, retry, dots].map((item) => item.boundingBox())),
  );
  const middle = (box) => box.y + box.height / 2;
  assert.ok(Math.abs(middle(first) - middle(last)) <= 1, 'Retry and the dots are on two rows');
  assert.ok(
    Math.abs(last.x + last.width - (head.x + head.width)) <= 1,
    'the dots are not at the end',
  );
  if (width < 620) assert.ok(Math.abs(first.x - head.x) <= 1, 'Retry does not start the row');
  assert.equal(await retry.getAttribute('title'), 'Runs now, in this run');
  assert.equal(
    await header.getByText('Runs now, in this run').count(),
    0,
    'a note under the button',
  );

  const entry = await moreAction(page, 'Open in Activity');
  const menu = page.getByRole('menu', {name: 'More actions', exact: true});
  const names = ['Rerun chain from here', 'Run again', 'Open in Activity'];
  assert.deepEqual(await menu.getByRole('menuitem').allInnerTexts(), names);
  const [box, ...entries] = await atRest('the menu of the step at ' + width + ' px', () =>
    Promise.all(
      [menu, ...names.map((name) => menu.getByRole('menuitem', {name, exact: true}))].map((item) =>
        item.boundingBox(),
      ),
    ),
  );
  assert.ok(box.x >= 0 && box.x + box.width <= width, 'the menu leaves the window at ' + width);
  if (width < 620)
    assert.ok(
      entries.every(({height}) => height >= 44),
      'an entry is lower than 44 px',
    );
  assert.equal(
    await entry.getAttribute('href'),
    // The address of a step may name its open tab; the one of its Activity does not.
    new URL(page.url()).hash
      .replace('#step/', '#activity/step/')
      .replace(/\/(answer|report|log)$/, ''),
  );
  await page.keyboard.press('Escape');
  await menu.waitFor({state: 'detached'});
  assert.ok(
    await dots.evaluate((button) => button === document.activeElement),
    'Escape lost the focus',
  );
}

async function checkStep(page, runID) {
  const size = page.viewportSize();
  const header = page.locator('[data-route=step] > header');
  await header.getByRole('button', {name: 'Retry', exact: true}).waitFor();
  await page.evaluate(() => document.fonts.ready);
  await checkStepActions(page, header, 390);
  await checkStepActions(page, header, 1280);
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
    const config = path.join(temp, 'nightagent.yaml');
    await writeFile(
      config,
      JSON.stringify({
        schedule: {days: [], stop_after: '', timezone: 'Asia/Tokyo'},
        recurring: {enabled: true, scripts_enabled: true, scan_interval: '1s'},
        budget: {retry_minutes: 0.005, max_retries: 0, exit_codes: null},
        harness: {
          command: holdCommand,
          timeout: limitSetting(30),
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
    browser = await launch();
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
    await goto('prompts');
    await heading('Prompts').waitFor();
    for (let end = Date.now() + limit(6000); statusCalls < 2 && Date.now() < end;) await sleep(100);
    assert.ok(statusCalls >= 2, `status did not poll (saw ${statusCalls} request)`);
    // A status request that never answers does not stop later polling.
    await page.route('**/api/status*', () => {}, {times: 1});
    const callsBeforeStall = statusCalls;
    for (
      let end = Date.now() + limit(6000);
      statusCalls < callsBeforeStall + 2 && Date.now() < end;
    )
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
    // Run now starts the waiting files outside the working hours, and the run shows on the chain.
    await page.getByRole('button', {name: 'Run now', exact: true}).click();
    const budgetLink = page.getByRole('link', {name: /1a-budget\.md/}).first();
    await budgetLink.waitFor();
    assert.equal(new URL(page.url()).hash, '#prompts');
    await held(temp, 'review', timeout);
    await page.locator('[data-chain-status]').getByRole('button', {name: 'Pause'}).waitFor();
    // The canvas of the chain fills its container; both canvases are as high as their rows need (see below).
    const chainCanvas = page.locator('[aria-label="Queue flow canvas"] [data-flow-canvas]');
    await chainCanvas.waitFor();
    const chainCanvasBox = await chainCanvas.boundingBox();
    const chainContainerBox = await chainCanvas.locator('..').boundingBox();
    assert.ok(chainCanvasBox && chainContainerBox, 'The canvas of the chain has no layout box');
    assert.ok(
      Math.abs(chainCanvasBox.width - chainContainerBox.width) <= 2,
      'The canvas of the chain does not fill its container',
    );
    await shot('chain-desktop');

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
      .getByRole('heading', {name: /The step has not finished|The report is being written/})
      .waitFor();
    const statusAfterRelease = page.waitForResponse(
      (response) => response.ok() && response.url().includes('/api/status'),
    );
    await release(temp, 'review');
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
    await page.getByRole('tab', {name: 'Output log'}).click();
    // The tab has an address: a reload keeps it, and another tab leaves the place on the page alone.
    // The tab a step opens on has no address of its own until another one was chosen.
    await page.getByRole('tab', {name: 'Answer'}).click();
    await page.waitForFunction(() => location.hash.endsWith('/answer'));
    await page.getByRole('tab', {name: 'Output log'}).click();
    await page.waitForFunction(() => location.hash.endsWith('/log'));
    await page.reload();
    await heading('1a-budget.md').waitFor();
    assert.equal(
      await page.getByRole('tab', {name: 'Output log'}).getAttribute('aria-selected'),
      'true',
      'a reload lost the tab',
    );
    const wide = page.viewportSize();
    await page.setViewportSize({width: wide.width, height: 240});
    await page.evaluate(() => window.scrollTo(0, 120));
    const place = await page.evaluate(() => window.scrollY);
    assert.ok(place > 0, 'the step page did not scroll');
    await page.getByRole('tab', {name: 'Answer'}).click();
    await page.waitForFunction(() => location.hash.endsWith('/answer'));
    await page.waitForTimeout(limit(300));
    assert.equal(await page.evaluate(() => window.scrollY), place, 'a tab change moved the page');
    await page.getByRole('tab', {name: 'Output log'}).click();
    await page.waitForFunction(() => location.hash.endsWith('/log'));
    await page.setViewportSize(wide);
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
    const stepRunAgain = await moreAction(page, 'Run again');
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
    await page.getByRole('tab', {name: 'Output log'}).click();
    const returnedLog = page.getByRole('log', {name: 'Log lines'});
    await returnedLog.getByText('Written after Back', {exact: true}).waitFor();
    assert.equal(
      (await returnedLog.textContent()).split('Written after Back').length,
      2,
      'the log shows a line twice',
    );

    await page.getByRole('link', {name: runID, exact: true}).first().click();
    await heading(runID).waitFor();
    assert.equal(await page.title(), `${runID} · Runs · NightAgent`);
    await page.getByRole('link', {name: 'Back to Runs'}).waitFor();
    await page.getByRole('list', {name: 'Legend'}).getByText('Done', {exact: true}).waitFor();
    await page
      .locator('[data-run-summary]')
      .getByText(/\d+ done/)
      .waitFor();
    const reportCells = await page
      .getByRole('table')
      .locator('tbody tr td:last-child')
      .allTextContents();
    assert.ok(reportCells.every((value) => value.trim() && value.trim() !== '—'));
    const runRoute = new URL(page.url()).hash.slice(1);
    const runCanvas = page.locator(`[aria-label="Run ${runID} flow canvas"] [data-flow-canvas]`);
    await runCanvas.waitFor();
    await page.waitForFunction(() => {
      const node = document.querySelector('[aria-label^="Run "] .svelte-flow__viewport');
      return node && new DOMMatrix(getComputedStyle(node).transform).a >= 1;
    });
    await checkCanvas(page, runCanvas, 'run-1280');
    const runCanvasBox = await runCanvas.boundingBox();
    assert.ok(runCanvasBox, 'Run canvas has no layout box');
    // A canvas is as high as its rows need, from 160 px up to its ceiling (Run 620 px, Queue 720 px): for the
    // same rows the Queue canvas is never lower than the Run canvas.
    assert.ok(
      runCanvasBox.height >= 160 && runCanvasBox.height <= 620,
      `The Run canvas is ${runCanvasBox.height} px high, outside 160 to 620 px`,
    );
    assert.ok(
      chainCanvasBox.height >= 160 && chainCanvasBox.height <= 720,
      `The canvas of the chain is ${chainCanvasBox.height} px high, outside 160 to 720 px`,
    );
    assert.ok(
      chainCanvasBox.height >= runCanvasBox.height,
      'The canvas of the chain is lower than the Run canvas',
    );
    // Between 620 and 799 px the zoom buttons are 44 px each: a canvas of one row (165 px by its rows) stays
    // high enough to hold them all.
    const beforeNarrow = page.viewportSize();
    await page.setViewportSize({width: 700, height: 900});
    const toolbar = await runCanvas.evaluate(async (canvas) => {
      const controls = canvas.querySelector('.svelte-flow__controls');
      if (!controls) return null;
      const height = canvas.style.height;
      canvas.style.height = '165px';
      await new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done)));
      const outer = canvas.getBoundingClientRect();
      const inner = controls.getBoundingClientRect();
      canvas.style.height = height;
      return {
        canvas: Math.round(outer.height),
        controls: Math.round(inner.height),
        inside: inner.top >= outer.top && inner.bottom <= outer.bottom,
      };
    });
    if (toolbar)
      assert.ok(
        toolbar.inside && toolbar.controls >= 4 * 44,
        `The zoom buttons are cut off in a one-row canvas at 700 px: ${JSON.stringify(toolbar)}`,
      );
    console.log('One-row canvas at 700 px: ' + JSON.stringify(toolbar));
    await page.setViewportSize(beforeNarrow);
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
    await flowCardsFit(page, 'the run page');
    await page.getByRole('button', {name: 'List'}).click();
    await page.getByRole('list', {name: `Run ${runID} as a list`}).waitFor();
    await shot('run-desktop');
    // The choice of List is kept in the browser; the rest of this script starts from each page's own choice.
    await page.evaluate(() => localStorage.removeItem('nightagent.flow.view.run'));

    // By run leads with the names of the prompts; the id of the run stands under them.
    await goto('runs');
    await heading('Runs').waitFor();
    const runRow = page
      .getByRole('table', {name: 'Runs', exact: true})
      .getByRole('row')
      .filter({has: page.getByText(runID, {exact: true})});
    const runLink = runRow.getByRole('link', {name: '1a-budget.md +3', exact: true});
    await runLink.waitFor();
    // Only the file name gives way on a narrow row: the count of the other prompts stays in its cell.
    const desktop = page.viewportSize();
    for (const width of [360, 390, 800]) {
      await page.setViewportSize({width, height: 900});
      const row = await runLink.evaluate((link) => {
        const [name, count] = link.children;
        const cell = link.closest('td').getBoundingClientRect();
        const box = count.getBoundingClientRect();
        const again = link.closest('tr').querySelector('button').getBoundingClientRect();
        const frame = link.closest('table').parentElement;
        // The line under the name: status, start, duration and trigger.
        // A long name without a space must break in it.
        const line = link.closest('td').querySelector('div');
        const long = document.createTextNode(' · weekly_dependency_audit_full_of_every_module');
        line.lastElementChild.append(long);
        const lineWidth = line.scrollWidth;
        long.remove();
        return {
          line: line.getBoundingClientRect().width > 0 && line.textContent,
          duration: link.closest('tr').children[2].textContent.trim(),
          lineWidth,
          cellWidth: link.closest('td').clientWidth,
          count: count.textContent.trim(),
          inside: box.width > 0 && box.left >= cell.left && box.right <= cell.right,
          cut: name.scrollWidth > name.clientWidth,
          ellipsis: getComputedStyle(name).textOverflow,
          name: Math.round(name.getBoundingClientRect().width),
          cell: Math.round(cell.width),
          again: Math.round(again.height),
          scroll: frame.scrollWidth - frame.clientWidth,
        };
      });
      console.log(`Runs row at ${width}px: ${JSON.stringify(row)}`);
      assert.equal(row.count, '+3', `the count of a run is missing at ${width}px`);
      assert.ok(row.inside, `the count of a run lies outside its cell at ${width}px`);
      assert.equal(row.ellipsis, 'ellipsis', `a cut name of a run has no ellipsis at ${width}px`);
      if (width >= 390) assert.ok(!row.cut, `1a-budget.md is cut at ${width}px`);
      assert.ok(row.again < 48, `Run again of a row breaks onto two lines at ${width}px`);
      assert.equal(row.scroll, 0, `Runs scrolls sideways at ${width}px`);
      assert.match(row.duration, /\d/, 'the run has no duration');
      assert.ok(
        String(row.line).includes(' · ' + row.duration + ' · '),
        `the duration ${row.duration} is not visible under the name at ${width}px: ${row.line}`,
      );
      assert.ok(
        row.lineWidth <= row.cellWidth,
        `a long schedule name leaves the first cell at ${width}px`,
      );
      assert.equal(
        await runLink.getAttribute('title'),
        '1a-budget.md, 2a-local-check.md, 3a-follow-up.md, 1b-review.md',
      );
    }
    await page.setViewportSize(desktop);
    // Run again of a row is the menu of the run page.
    await runRow.getByRole('button', {name: 'Run again', exact: true}).click();
    await page
      .getByRole('menu', {name: 'Run again'})
      .getByRole('menuitem', {name: 'All prompts'})
      .click();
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
    const reportRun = await (await context.request.get(url + '/night/api/runs/' + runID)).json();
    const reportStep = reportRun.steps.find((step) => step.name === '1a-budget.md');
    const localClock = (time) =>
      new Intl.DateTimeFormat('en-GB', {
        hour: '2-digit',
        minute: '2-digit',
        hourCycle: 'h23',
        timeZone: 'Asia/Tokyo',
      }).format(new Date(time)) + ' GMT+9';
    await goto('step/' + runID + '/1a-budget.md');
    await heading('1a-budget.md').waitFor();
    // The app shows the clock of the configured zone, as the report does below; the browser names the zone.
    await page
      .getByText(
        new RegExp(
          'ended ' + localClock(reportStep.finished).replace(' GMT+9', '') + ' GMT\\+9 after',
        ),
      )
      .waitFor();
    assert.equal(await page.getByRole('tab', {name: 'Details'}).count(), 0);
    await page
      .getByRole('complementary', {name: 'Step details'})
      .getByText('Usage-limit waits')
      .waitFor();
    await page.getByText('abc123 Make a file').waitFor();
    assert.match(
      await page.getByRole('link', {name: 'Diff', exact: true}).getAttribute('href'),
      /results\/.*1a-budget\.diff$/,
    );
    await page.unroute('**/api/status*');

    await goto('report/' + runID + '/1a-budget.md');
    const frame = page.frameLocator('iframe.document');
    await frame.getByRole('heading', {name: 'Overnight session summary'}).waitFor();
    await frame
      .getByRole('link', {name: 'Step details', exact: true})
      .first()
      .waitFor({state: 'hidden'});
    await frame.getByRole('link', {name: 'Answer', exact: true}).first().waitFor({state: 'hidden'});
    await page.locator('iframe.document').evaluate((node) => {
      const doc = node.contentDocument;
      const content = doc.createElement('div');
      content.style.height = '1000px';
      content.id = 'height-probe';
      doc.body.append(content);
    });
    await page.waitForFunction(() => {
      const node = document.querySelector('iframe.document');
      return node.clientHeight >= node.contentDocument.body.scrollHeight;
    });
    await page
      .locator('iframe.document')
      .evaluate((node) => node.contentDocument.getElementById('height-probe').remove());
    await frame
      .locator('.answer-block')
      .getByText('The simulated task completed successfully.', {exact: false})
      .first()
      .waitFor();
    const reportStarted = frame
      .locator('.details dt')
      .filter({hasText: /^Started$/})
      .locator('xpath=following-sibling::dd[1]');
    const reportFinished = frame
      .locator('.details dt')
      .filter({hasText: /^Finished$/})
      .locator('xpath=following-sibling::dd[1]');
    assert.ok((await reportStarted.textContent()).endsWith(localClock(reportStep.started)));
    assert.ok((await reportFinished.textContent()).endsWith(localClock(reportStep.finished)));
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
    // The answer is on the step page, also at its old address.
    const answer = page.getByRole('tabpanel', {name: 'Answer'});
    for (const open of [
      () => page.getByRole('link', {name: 'Step details', exact: true}).click(),
      () => goto('raw/' + runID + '/1a-budget.md'),
    ]) {
      await open();
      await page.waitForFunction(() => location.hash.startsWith('#step/'));
      await answer.getByText('The simulated task completed successfully.').waitFor();
    }

    await goto(viewerRoute);
    await page.getByRole('link', {name: 'Run summary'}).click();
    const summary = page.getByRole('tabpanel', {name: 'Run summary'});
    await summary.waitFor();
    assert.equal(new URL(page.url()).hash, `#run/${runID}/summary`);
    await page
      .locator('[data-run-summary]')
      .getByText(localClock(reportRun.started).replace(' GMT+9', ''), {exact: false})
      .first()
      .waitFor();
    await summary.getByRole('link', {name: 'Page', exact: true}).first().click();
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
    const reportTab = page.getByRole('link', {name: 'Report', exact: true});
    await reportTab.focus();
    await page.keyboard.press('Enter');
    await page.waitForFunction(
      () =>
        location.hash.endsWith('/report') &&
        document.activeElement ===
          document.querySelector('[data-view="report"][aria-current="page"]'),
    );

    // A missing answer says so once instead of being read again with every poll.
    await unlink(path.join(temp, 'share', 'results', runID, '1b-review.md'));
    let answerReads = 0;
    page.on('request', (request) => {
      if (request.url().includes('/results/')) answerReads++;
    });
    await goto('raw/' + runID + '/1b-review.md');
    await answer.getByText('does not exist').waitFor();
    for (let count = 0; count < 2; count++) {
      await page.waitForResponse(
        (response) => response.ok() && response.url().includes('/api/status'),
      );
    }
    assert.equal(answerReads, 1, 'a missing answer is read forever');
    errors.splice(0, errors.length, ...errors.filter((text) => !/status of 404/.test(text)));

    await page.setViewportSize({width: 390, height: 844});
    for (const [name, route] of [
      ['chain', 'prompts'],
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
      if (name === 'runs') {
        // The name of a run's row is a target of 44 px on a phone.
        const link = await page
          .getByRole('link', {name: '1a-budget.md +3', exact: true})
          .boundingBox();
        assert.ok(link.height >= 44, 'the link of a run is ' + link.height + ' px high at 390 px');
      }
      if (name === 'run') {
        // The foot of a card with a usage-limit wait: the links stay one line and the times are whole, inside
        // the card. The name of each step is a target of 44 px.
        const cards = await page.locator('[data-step-card]:visible').evaluateAll((all) =>
          all.map((card) => {
            const edge = card.getBoundingClientRect().right;
            const height = (element) => Math.round(element.getBoundingClientRect().height);
            return {
              step: card.querySelector('a').textContent,
              name: height(card.querySelector('a')),
              links: Math.max(...[...card.querySelectorAll('[data-step-links] a')].map(height)),
              inside: [...card.querySelectorAll('[data-step-links] *')].every(
                (part) => part.getBoundingClientRect().right <= edge + 0.5,
              ),
              times: card.querySelector('[data-step-times]').textContent,
            };
          }),
        );
        console.log('step cards at 390 px: ' + JSON.stringify(cards));
        assert.ok(
          cards.some((card) => /usage-limit wait/.test(card.times)),
          'no card with a usage-limit wait at 390 px',
        );
        for (const card of cards) {
          assert.ok(card.name >= 44, card.step + ': the name is ' + card.name + ' px high');
          assert.ok(
            card.links >= 44,
            card.step + ': a link of the foot is ' + card.links + ' px high',
          );
          assert.ok(card.inside, card.step + ': the foot runs past the card at 390 px');
        }
        // A phone keeps the list of steps alone: the switch between Flow and List is off the screen.
        assert.equal(
          await page.locator('[data-view-toggle]').first().isVisible(),
          false,
          'the Flow and List switch shows at 390 px',
        );
      }
      if (name === 'viewer') {
        // The header is a stack: the whole title, then the links, which wrap and are all inside the page.
        const header = await page.locator('[data-viewer-header]').evaluate((element) => {
          const title = element.querySelector('h1');
          const links = element.querySelector('[data-viewer-links]');
          return {
            cut: title.scrollWidth > title.clientWidth,
            under: links.getBoundingClientRect().top >= title.getBoundingClientRect().bottom,
            inside: [...links.children].every(
              (link) => link.getBoundingClientRect().right <= innerWidth,
            ),
          };
        });
        assert.deepEqual(
          header,
          {cut: false, under: true, inside: true},
          'report header at 390 px',
        );
      }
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
        await endsWithin(new Promise((resolve) => child.once('exit', resolve)), limit(3000));
      }
    }
    await rm(temp, {recursive: true, force: true});
  }
}

main().catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
