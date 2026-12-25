'use strict';

const assert = require('node:assert/strict');
const {spawn} = require('node:child_process');
const {mkdir, mkdtemp, readFile, rm, writeFile} = require('node:fs/promises');
const {tmpdir} = require('node:os');
const path = require('node:path');
const {chromium} = require(process.env.NIGHTAGENT_PLAYWRIGHT || 'playwright-core');
const {DOCUMENTATION_SCREENSHOT_STYLE} = require('./e2e-screenshot-support.cjs');

const root = path.resolve(__dirname, '..');
const startPort = Number(process.env.NIGHTAGENT_E2E_HISTORY_PORT || 18120);
const screenshots = process.env.NIGHTAGENT_SCREENSHOTS || path.join(root, 'docs', 'screenshots');
const timeout = 18000;
const sleep = (milliseconds) => new Promise((resolve) => setTimeout(resolve, milliseconds));
const exact = Buffer.from(
  '---\r\nmodel: sonnet\r\n---\r\n# Keep these bytes\r\n\r\nTrailing spaces  \r\n',
);

async function healthy(child, endpoint, output) {
  const deadline = Date.now() + 8000;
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
  if (await Promise.race([exited.then(() => true), sleep(10000).then(() => false)])) return;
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
  const deadline = Date.now() + 30000;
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
          timeout: '8s',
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
      'History did not list every prompt the run took',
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

    await page.goto(address + '#prompts/history', {waitUntil: 'networkidle'});
    const table = page.getByRole('table', {name: 'Prompt history'});
    await table.waitFor();
    await table.getByText(runName, {exact: true}).waitFor();
    await table.getByText(otherName, {exact: true}).waitFor();
    assert.ok(
      await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth),
      `${basePath || '/'} history overflows at ${width}px`,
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

    await table.getByText(runName, {exact: true}).click();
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
      await notice.getByRole('link', {name: 'Open Waiting', exact: true}).getAttribute('href'),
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
      address + `#prompts/history/${encodeURIComponent(run.id)}/${encodeURIComponent(runName)}`,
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
  const browser = await chromium.launch(
    process.env.NIGHTAGENT_CHROMIUM ? {executablePath: process.env.NIGHTAGENT_CHROMIUM} : {},
  );
  try {
    let port = startPort;
    for (const basePath of ['', '/night']) {
      for (const width of [1440, 390]) await checkCombination(browser, basePath, width, port++);
    }
    console.log(
      'History listed, downloaded, restored and explained removed prompts under / and /night/ at 1440px and 390px.',
    );
  } finally {
    await browser.close();
  }
}

main().catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
