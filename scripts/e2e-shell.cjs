'use strict';

const assert = require('node:assert/strict');
const {spawn} = require('node:child_process');
const {mkdir, mkdtemp, rm, writeFile} = require('node:fs/promises');
const {tmpdir} = require('node:os');
const path = require('node:path');

const root = path.resolve(__dirname, '..');
const playwrightPath = process.env.NIGHTAGENT_PLAYWRIGHT || require.resolve('playwright-core', {
  paths: [path.resolve(root, '..', 'tools'), path.join(root, 'web')]
});
const {chromium} = require(playwrightPath);
const timeout = 15000;
const appPolicy = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; font-src 'self' data:; img-src 'self' data:; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'";
const routes = [
  ['', 'tonight', 'Tonight'], ['#tonight', 'tonight', 'Tonight'], ['#runs', 'runs', 'Runs'],
  ['#run/2026-12-21_2239', 'run', 'Run'], ['#step/2026-12-21_2239/1a-budget.md', 'step', 'Step'],
  ['#step/2026-12-21_2239/1a-budget.md/rerun', 'step', 'Step'],
  ['#report/2026-12-21_2239/1a-budget.md', 'report', 'Report'],
  ['#page/2026-12-21_2239/1a-budget.md', 'page', 'Page'],
  ['#raw/2026-12-21_2239/1a-budget.md', 'raw', 'Raw output'],
  ['#night/2026-12-21_2239', 'night', 'Night report'], ['#responses', 'responses', 'Reports'],
  ['#prompts', 'prompts', 'Prompts'], ['#schedules', 'schedules', 'Schedules'],
  ['#schedules/new', 'schedule-new', 'New schedule'],
  ['#schedules/release-watch', 'schedule', 'Schedule'],
  ['#schedules/release-watch/edit', 'schedule-edit', 'Edit schedule'],
  ['#settings', 'settings', 'Settings'], ['#logs', 'logs', 'Logs'],
  ['#logs/run/2026-12-21_2239', 'logs-run', 'Logs'],
  ['#logs/step/2026-12-21_2239/1a-budget.md', 'logs-step', 'Logs'],
  ['#unknown/address', 'tonight', 'Tonight']
];
const sleep = milliseconds => new Promise(resolve => setTimeout(resolve, milliseconds));

async function healthy(child, endpoint, output) {
  const deadline = Date.now() + 8000;
  while (Date.now() < deadline) {
    if (child.exitCode !== null) throw new Error(output());
    try { if ((await fetch(endpoint)).ok) return; } catch {}
    await sleep(100);
  }
  throw new Error('Service unavailable at ' + endpoint + '\n' + output());
}

async function checkBase(browser, temp, port, basePath) {
  const origin = 'http://127.0.0.1:' + port;
  const address = origin + (basePath ? basePath + '/' : '/');
  const config = path.join(temp, `nightagent-${port}.yaml`);
  await writeFile(config, JSON.stringify({
    schedule: {days: [], stop_after: ''},
    server: {bind: '127.0.0.1', port, base_path: basePath}
  }));
  let text = '';
  const child = spawn(path.join(root, 'build', 'nightagent'), ['-config', config, 'serve'], {
    cwd: root,
    stdio: ['ignore', 'pipe', 'pipe']
  });
  child.stdout.on('data', chunk => { text += chunk; });
  child.stderr.on('data', chunk => { text += chunk; });
  const output = () => text;
  try {
    await healthy(child, origin + '/healthz', output);
    const response = await fetch(address);
    assert.equal(response.status, 200, address + ' did not serve the shell');
    assert.equal(response.headers.get('content-security-policy'), appPolicy, address + ' did not use the app CSP');
    assert.equal(response.headers.get('cache-control'), 'no-cache', address + ' cached index.html');

    const context = await browser.newContext({viewport: {width: 1440, height: 900}});
    const failures = [];
    context.on('request', request => {
      const requestURL = request.url();
      if (!requestURL.startsWith(origin + '/') && !requestURL.startsWith('data:')) failures.push('outside request: ' + requestURL);
    });
    context.on('response', response => {
      if (response.status() >= 400) failures.push(`${response.status()} response: ${response.url()}`);
    });
    const page = await context.newPage();
    page.setDefaultTimeout(timeout);
    page.on('pageerror', error => failures.push('page error: ' + error));
    page.on('console', message => {
      if (message.type() === 'error') failures.push('console error: ' + message.text());
    });
    await page.addInitScript(() => {
      window.__nightagentCSP = [];
      document.addEventListener('securitypolicyviolation', event => {
        window.__nightagentCSP.push(`${event.violatedDirective}: ${event.blockedURI}`);
      });
    });

    for (const width of [1440, 390]) {
      await page.setViewportSize({width, height: width === 390 ? 844 : 900});
      for (const [hash, route, title] of routes) {
        await page.goto(address + hash, {waitUntil: 'networkidle'});
        await page.locator(`[data-route="${route}"]`).waitFor({state: 'attached'});
        assert.equal(await page.locator('[data-page-title]').innerText(), title, `${basePath || '/'} ${hash || '(empty)'}`);
        assert.equal(await page.title(), `${title} · NightAgent`);
        assert.deepEqual(await page.evaluate(() => window.__nightagentCSP), []);
        if (width === 390) {
          assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), `${basePath || '/'} ${hash || '(empty)'} overflows at 390px`);
        }
      }
    }
    assert.ok(await page.evaluate(() => document.fonts.check('13px Inter')), 'the local UI font did not load');
    await context.close();
    assert.deepEqual(failures, []);
  } finally {
    if (child.exitCode === null) {
      child.kill();
      await Promise.race([new Promise(resolve => child.once('exit', resolve)), sleep(3000)]);
    }
  }
}

async function main() {
  const temp = await mkdtemp(path.join(tmpdir(), 'nightagent-shell-'));
  let browser;
  try {
    await mkdir(path.join(temp, 'share'), {recursive: true});
    browser = await chromium.launch({
      ...(process.env.NIGHTAGENT_CHROMIUM ? {executablePath: process.env.NIGHTAGENT_CHROMIUM} : {})
    });
    await checkBase(browser, temp, Number(process.env.NIGHTAGENT_E2E_SHELL_PORT || 18082), '');
    await checkBase(browser, temp, Number(process.env.NIGHTAGENT_E2E_SHELL_BASE_PORT || 18083), '/night');
    console.log(`Shell loaded ${routes.length} routes at 1440px and 390px under / and /night/ with the real CSP and no outside requests.`);
  } finally {
    if (browser) await browser.close();
    await rm(temp, {recursive: true, force: true});
  }
}

main().catch(error => { console.error(error); process.exitCode = 1; });
