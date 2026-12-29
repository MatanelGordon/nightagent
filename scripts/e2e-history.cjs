'use strict';

const assert = require('node:assert/strict');
const {spawn} = require('node:child_process');
const {mkdir, mkdtemp, readFile, rm, writeFile} = require('node:fs/promises');
const {tmpdir} = require('node:os');
const path = require('node:path');
const {launch} = require('./e2e-browser.cjs');
const {expectCount, until} = require('./e2e-locator.cjs');
const {DOCUMENTATION_SCREENSHOT_STYLE} = require('./e2e-screenshot-support.cjs');
const {endsWithin, limit, limitSetting} = require('./e2e-time.cjs');

const root = path.resolve(__dirname, '..');
const startPort = Number(process.env.NIGHTAGENT_E2E_HISTORY_PORT || 18120);
const screenshots = process.env.NIGHTAGENT_SCREENSHOTS || path.join(root, 'docs', 'screenshots');
const timeout = limit(18000);
const sleep = (milliseconds) => new Promise((resolve) => setTimeout(resolve, milliseconds));
const exact = Buffer.from(
  '---\r\nmodel: sonnet\r\n---\r\n# Keep these bytes\r\n\r\nTrailing spaces  \r\n',
);

async function healthy(child, endpoint, output) {
  const deadline = Date.now() + limit(8000);
  while (Date.now() < deadline) {
    if (child.exitCode !== null) throw new Error(output());
    try {
      if ((await fetch(endpoint)).ok) return;
    } catch {
      // The service may not have opened its port yet.
    }
    await sleep(100);
  }
  throw new Error('Service unavailable at ' + endpoint + '\n' + output());
}

// stop waits until the service has exited, so a restart never meets the old one's lock on the results folder.
async function stop(child) {
  if (child.exitCode !== null || child.signalCode !== null) return;
  const exited = new Promise((resolve) => child.once('exit', resolve));
  child.kill();
  if (await endsWithin(exited, limit(10000))) return;
  child.kill('SIGKILL');
  await exited;
}

async function json(url, method = 'GET', body) {
  const response = await fetch(url, {
    method,
    headers: body === undefined ? undefined : {'Content-Type': 'application/json'},
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const answer = await response.json().catch(() => ({}));
  assert.ok(response.ok, `${method} ${url} answered ${response.status}: ${JSON.stringify(answer)}`);
  return answer;
}

async function waitForRun(api, runID) {
  const deadline = Date.now() + limit(30000);
  while (Date.now() < deadline) {
    const status = await json(api + '/status?limit=5');
    const run = status.runs?.find((item) => item.id === runID);
    if (
      run?.finished &&
      run.steps?.every(
        (step) => !['queued', 'running', 'waiting', 'waiting_for_budget'].includes(step.status),
      )
    )
      return run;
    await sleep(200);
  }
  throw new Error('Run did not finish: ' + runID);
}

async function downloadBytes(download) {
  const stream = await download.createReadStream();
  const chunks = [];
  for await (const chunk of stream) chunks.push(chunk);
  return Buffer.concat(chunks);
}

// checkTableStays ticks and clears boxes and asks that the table never moves: with and without the row of
// the places prompts came from, and when the line about several runs comes. The list is made up from the
// real one (two runs, two places), so the service needs neither.
async function checkTableStays(page, address, listed, width) {
  const [first, second] = listed.items;
  const elsewhere = '2000-01-01_0000';
  const rows = [
    {...first, source: ''},
    {...first, run: elsewhere, source: ''},
    {...second, run: elsewhere, source: 'team'},
    {...second, source: ''},
  ];
  const list = (url) => url.pathname.endsWith('/api/history');
  await page.route(list, (route) =>
    route.fulfill({json: {...listed, items: rows, next_cursor: ''}}),
  );
  const table = page.getByRole('table', {name: 'Prompts that ran', exact: true});
  const bar = page.getByRole('region', {name: 'Selected prompt actions', exact: true});
  const line = page.getByText('Choose prompts from one run to run them again.', {exact: true});
  const top = async () => (await table.boundingBox()).y;
  const tops = [];
  for (const wide of [...new Set([width, 800])]) {
    for (const hash of ['#runs/prompts', '#runs/prompts?source=inbox']) {
      await page.setViewportSize({width: wide, height: 900});
      await page.goto(address + hash);
      await page.reload({waitUntil: 'networkidle'});
      const boxes = rows
        .slice(0, 2)
        .map((item) =>
          table.getByRole('checkbox', {name: `Select ${item.step} from ${item.run}`, exact: true}),
        );
      await boxes[1].waitFor();
      await expectCount(
        page.getByRole('group', {name: 'Filter by where it came from', exact: true}),
        hash.includes('source') ? 1 : 0,
      );
      const before = await top();
      const moves = [];
      await boxes[0].check();
      await bar.getByText('1 selected', {exact: true}).waitFor();
      moves.push(['the first box was ticked', await top()]);
      await boxes[1].check();
      await line.waitFor();
      moves.push(['the line about several runs came', await top()]);
      const [lineBox, barBox, tableBox] = [
        await line.boundingBox(),
        await bar.boundingBox(),
        await table.boundingBox(),
      ];
      await boxes[1].uncheck();
      await boxes[0].uncheck();
      await bar.waitFor({state: 'hidden'});
      moves.push(['the last box was cleared', await top()]);
      for (const [when, now] of moves)
        assert.equal(
          now,
          before,
          `the table moved by ${now - before}px when ${when} at ${wide}px (${hash})`,
        );
      assert.ok(
        lineBox.y >= barBox.y + barBox.height && lineBox.y + lineBox.height <= tableBox.y,
        `the line about several runs is not between the actions and the table at ${wide}px (${hash})`,
      );
      tops.push(`${wide}px ${hash.includes('source') ? 'several' : 'one'} ${before}`);
    }
  }
  console.log(`table top in px, the same through every tick: ${tops.join(', ')}`);
  await page.unroute(list);
  await page.setViewportSize({width, height: width === 390 ? 844 : 900});
}

async function checkCombination(browser, basePath, width, port) {
  const temp = await mkdtemp(path.join(tmpdir(), 'nightagent-history-'));
  const origin = 'http://127.0.0.1:' + port;
  const address = origin + (basePath ? basePath + '/' : '/');
  const api = origin + (basePath || '') + '/api';
  const config = path.join(temp, 'nightagent.yaml');
  const runName = `1a-exact-${width}.md`;
  const otherName = `1b-second-${width}.md`;
  let child;
  let output = '';
  let context;

  const boot = () => {
    output = '';
    const next = spawn(path.join(root, 'build', 'nightagent'), ['-config', config, 'serve'], {
      cwd: root,
      env: {...process.env, FAKE_CLAUDE_STATE: temp},
      stdio: ['ignore', 'pipe', 'pipe'],
    });
    next.stdout.on('data', (chunk) => {
      output += chunk;
    });
    next.stderr.on('data', (chunk) => {
      output += chunk;
    });
    return next;
  };

  try {
    await mkdir(path.join(temp, 'share', 'inbox'), {recursive: true});
    await writeFile(
      config,
      JSON.stringify({
        schedule: {days: [], stop_after: '', timezone: 'UTC'},
        budget: {retry_minutes: 0.005, max_retries: 0, exit_codes: null},
        harness: {
          command: [path.join(root, 'build', 'fake-claude'), '-p', '{prompt}'],
          timeout: limitSetting(8),
        },
        folders: {schedule_by_name: false},
        history: {keep_days: 7},
        server: {bind: '127.0.0.1', port, base_path: basePath},
      }),
    );
    child = boot();
    await healthy(child, origin + '/healthz', () => output);

    await json(api + '/queue', 'POST', {
      name: runName,
      content: exact.toString('utf8'),
      new_chain: true,
    });
    await json(api + '/queue', 'POST', {
      name: otherName,
      content: '# A second kept prompt\n',
      new_chain: true,
    });
    const run = await json(api + '/runs', 'POST', {});
    await waitForRun(api, run.id);

    const listed = await json(api + '/history?limit=50');
    assert.deepEqual(
      listed.items.map((item) => item.step).sort(),
      [otherName, runName].sort(),
      'the history did not list every prompt the run took',
    );

    context = await browser.newContext({
      viewport: {width, height: width === 390 ? 844 : 900},
      acceptDownloads: true,
    });
    const page = await context.newPage();
    const failures = [];
    page.setDefaultTimeout(timeout);
    page.on('pageerror', (error) => failures.push('page error: ' + error));
    // 410 is the expected answer for a copy that was removed; the page shows it as an alert.
    page.on('console', (message) => {
      if (message.type() === 'error' && !/status of 410/.test(message.text()))
        failures.push('console error: ' + message.text());
    });
    context.on('request', (request) => {
      if (!request.url().startsWith(origin + '/') && !request.url().startsWith('data:'))
        failures.push('outside request: ' + request.url());
    });
    await page.addInitScript(() => {
      window.__historyCSP = [];
      document.addEventListener('securitypolicyviolation', (event) =>
        window.__historyCSP.push(`${event.violatedDirective}: ${event.blockedURI}`),
      );
    });

    // The old addresses of History lead to By prompt, the address bar included.
    const at = (hash) => page.waitForFunction((want) => location.hash === want, hash);
    for (const [old, now] of [
      ['#prompts/history', '#runs/prompts'],
      [`#prompts/history/${run.id}`, `#runs/prompts?in=${run.id}`],
      [`#prompts/history/${run.id}/${runName}`, `#runs/prompts/${run.id}/${runName}`],
    ]) {
      await page.goto(address + old);
      await at(now);
    }

    await page.goto(address + '#runs/prompts', {waitUntil: 'networkidle'});
    assert.equal(await page.locator('[data-page-title]').innerText(), 'Runs');
    assert.equal(
      await page
        .getByRole('group', {name: 'Runs view', exact: true})
        .getByRole('button', {name: 'By prompt', exact: true})
        .getAttribute('aria-pressed'),
      'true',
      'By prompt is not the chosen view',
    );
    const table = page.getByRole('table', {name: 'Prompts that ran', exact: true});
    await table.waitFor();
    if (width === 390) {
      // On a phone the rows are cards: nothing scrolls sideways, neither the list nor the page.
      const room = await table.evaluate((element) => ({
        list: element.parentElement.scrollWidth - element.parentElement.clientWidth,
        page: document.documentElement.scrollWidth - document.documentElement.clientWidth,
        row: getComputedStyle(element.querySelector('tbody tr')).display,
      }));
      assert.deepEqual(
        room,
        {list: 0, page: 0, row: 'grid'},
        'By prompt scrolls sideways at 390px',
      );
    }
    const row = (name) => table.getByRole('row').filter({hasText: name});
    await row(runName).waitFor();
    await row(otherName).waitFor();
    if (width === 1440)
      await table.getByRole('columnheader', {name: 'Status', exact: true}).waitFor();
    assert.ok(
      await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth),
      `${basePath || '/'} By prompt overflows at ${width}px`,
    );
    if (basePath === '/night' && width === 1440) {
      await mkdir(screenshots, {recursive: true});
      await page.evaluate(async () => {
        await document.fonts.ready;
        window.scrollTo(0, 0);
      });
      await page.screenshot({
        path: path.join(screenshots, 'history-desktop.png'),
        fullPage: true,
        animations: 'disabled',
        style: DOCUMENTATION_SCREENSHOT_STYLE,
      });
    }

    // Select all ticks every prompt. The bar of the selection stands above the rows and covers none.
    const selectAll = table.getByRole('checkbox', {name: 'Select all', exact: true});
    const bar = page.getByRole('region', {name: 'Selected prompt actions', exact: true});
    await selectAll.check();
    await bar.getByText('2 selected', {exact: true}).waitFor();
    for (const name of [runName, otherName]) {
      assert.equal(
        await table.getByRole('checkbox', {name: `Select ${name} from ${run.id}`}).isChecked(),
        true,
        `Select all left ${name} out`,
      );
      const [barBox, rowBox] = [await bar.boundingBox(), await row(name).boundingBox()];
      assert.ok(
        barBox.y + barBox.height <= rowBox.y,
        `the bar of the selection covers ${name} at ${width}px`,
      );
    }
    await selectAll.uncheck();
    await bar.waitFor({state: 'hidden'});

    // The search needs no button, stands in the address and is still there after a reload.
    const search = page.getByLabel('Search prompts', {exact: true});
    await expectCount(page.getByRole('button', {name: 'Search', exact: true}), 0);
    const entries = await page.evaluate(() => history.length);
    await search.fill('second');
    await row(runName).waitFor({state: 'hidden'});
    await row(otherName).waitFor();
    await at('#runs/prompts?q=second');
    assert.equal(
      await page.evaluate(() => history.length),
      entries,
      'typing in the search added a step for Back',
    );
    await page.reload({waitUntil: 'networkidle'});
    await until(
      'the search to be there after the reload',
      async () => (await search.inputValue()) === 'second',
    );
    await row(otherName).waitFor();
    await row(runName).waitFor({state: 'hidden'});

    // A search that finds nothing offers the way back.
    await search.fill('no prompt has this name');
    await row(otherName).waitFor({state: 'hidden'});
    await page.getByRole('button', {name: 'Clear search', exact: true}).click();
    await until('Clear search to empty the field', async () => (await search.inputValue()) === '');
    await row(runName).waitFor();
    await row(otherName).waitFor();
    await at('#runs/prompts');

    await checkTableStays(page, address, listed, width);
    await page.goto(address + '#runs/prompts');
    await page.reload({waitUntil: 'networkidle'});
    await row(runName).waitFor();

    // A prompt opens over the list, with an address of its own.
    await table.getByText(runName, {exact: true}).click();
    await at(`#runs/prompts/${run.id}/${runName}`);
    const details = page.getByRole('dialog', {name: runName});
    await details.waitFor();
    await details.getByText('Original prompt').waitFor();
    await page.waitForFunction(({element, expected}) => element.textContent === expected, {
      element: await details.locator('pre').elementHandle(),
      expected: exact.toString('utf8'),
    });
    await details.getByText(/Done/).waitFor();
    await details.getByText('Run now', {exact: true}).waitFor();

    const [download] = await Promise.all([
      page.waitForEvent('download'),
      details.getByRole('link', {name: 'Download original'}).click(),
    ]);
    assert.deepEqual(await downloadBytes(download), exact, 'Download rewrote the kept copy');
    await details.getByRole('button', {name: 'Close'}).click();

    await table.getByRole('checkbox', {name: `Select ${otherName} from ${run.id}`}).check();
    await page.getByRole('button', {name: 'Put back as a draft', exact: true}).click();
    const notice = page
      .getByRole('region', {name: 'Notices'})
      .getByRole('status')
      .filter({hasText: `${otherName} is a draft.`});
    await notice.waitFor();
    assert.equal(
      await notice.getByRole('link', {name: 'Open Drafts', exact: true}).getAttribute('href'),
      '#prompts/waiting',
    );
    assert.equal(
      await readFile(path.join(temp, 'share', 'inbox', otherName), 'utf8'),
      '# A second kept prompt\n',
    );

    await page.goto('about:blank');
    await stop(child);
    const runFile = path.join(temp, 'share', 'results', run.id, '.state', 'run.json');
    const state = JSON.parse(await readFile(runFile, 'utf8'));
    state.archive = {state: 'removed', at: new Date().toISOString(), keep_days: 7};
    await writeFile(runFile, JSON.stringify(state));
    await rm(path.join(temp, 'share', 'archive', run.id), {recursive: true, force: true});
    child = boot();
    await healthy(child, origin + '/healthz', () => output);

    await page.goto(
      address + `#runs/prompts/${encodeURIComponent(run.id)}/${encodeURIComponent(runName)}`,
      {waitUntil: 'networkidle'},
    );
    const removed = page.getByRole('dialog', {name: runName});
    await removed
      .getByRole('alert')
      .getByText(/removed 7 days after it ended/)
      .waitFor();
    assert.equal(await removed.getByRole('button', {name: 'Run again'}).isDisabled(), true);
    assert.deepEqual(await page.evaluate(() => window.__historyCSP), []);
    assert.deepEqual(failures, []);
  } finally {
    if (context) await context.close();
    if (child) await stop(child);
    await rm(temp, {recursive: true, force: true});
  }
}

async function main() {
  const browser = await launch();
  try {
    let port = startPort;
    for (const basePath of ['', '/night']) {
      for (const width of [1440, 390]) await checkCombination(browser, basePath, width, port++);
    }
    console.log(
      'By prompt listed, searched, selected, downloaded, restored and explained removed prompts under / and /night/ at 1440px and 390px.',
    );
  } finally {
    await browser.close();
  }
}

main().catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
