'use strict';

// Runs the browser parts of the Logs feature, scripts/e2e-logs-<part>.cjs, all at the same time, or
// NIGHTAGENT_JOBS at a time (scripts/heavy-lock.sh sets it to half of the CPUs):
//   node scripts/e2e-logs.cjs         every part
//   node scripts/e2e-logs.cjs list    this part, or these (make e2e-logs PART=list)
// Each part gets its own folder, share, service and checked ports. NIGHTAGENT_E2E_LOGS_PORT gives a first
// app port. NIGHTAGENT_E2E_LOGS_MODEL_PORT defaults to the following port. A part file exports:
//   settings  optional: what its service starts with, merged section by section into the settings below
//   run(t)    the test. t has
//     name, root, dir, share, config, port, modelPort
//     url                the page, under the base path, ending with '/'
//     start(changes)     starts the service with the settings changed, and waits until it answers
//     stop(), restart(changes)
//     settings()         the settings file as an object
//     output()           what the service printed
//     page({width, ...}) a new page, 1440 or 390 pixels wide, in a context of its own (the rest goes to
//                        browser.newContext). Its console errors fail the part, except those of allow()
//     allow(pattern)     accepts console errors that match from now on, such as a refusal the test provokes
//     runFlows(flows)    runs independent {name, run} flows, reporting all failures and closing their pages
//     sideways(page)     fails if the page can be scrolled sideways
//     shot(page, name)   a screenshot in NIGHTAGENT_SCREENSHOTS, or else docs/screenshots

const assert = require('node:assert/strict');
const {spawn} = require('node:child_process');
const {mkdir, mkdtemp, readdir, rm, writeFile} = require('node:fs/promises');
const {tmpdir} = require('node:os');
const path = require('node:path');
const {launch} = require('./e2e-browser.cjs');
const {allocatePorts} = require('./e2e-port.cjs');
const {DOCUMENTATION_SCREENSHOT_STYLE} = require('./e2e-screenshot-support.cjs');
const {endsWithin, limit, limitSetting} = require('./e2e-time.cjs');

const root = path.resolve(__dirname, '..');
const screenshots = process.env.NIGHTAGENT_SCREENSHOTS || path.join(root, 'docs', 'screenshots');
const firstPort = Number(process.env.NIGHTAGENT_E2E_LOGS_PORT || 0);
const firstModelPort = Number(process.env.NIGHTAGENT_E2E_LOGS_MODEL_PORT || (firstPort ? firstPort + 1 : 0));
const PART_FILE = /^e2e-logs-([a-z0-9-]+)\.cjs$/;
const HEIGHTS = {390: 844, 1440: 1000};
const READY_MS = limit(8000);
const STOP_MS = limit(5000);
const TIMEOUT_MS = limit(15000);
const sleep = ms => new Promise(resolve => setTimeout(resolve, ms));

function defaults(dir, port, modelPort) {
  const template = name => path.join(root, 'templates', name);
  return {
    schedule: {days: [], stop_after: ''},
    budget: {retry_minutes: 0.005, max_retries: 0},
    harness: {command: [path.join(root, 'build', 'fake-claude'), '-p', '{prompt}'], timeout: limitSetting(8), night_note: template('night-note.txt'), continue_prompt: template('continue.txt')},
    claude: {settings_wanted: template('claude-settings.json'), settings_prompt: template('claude-settings-merge.txt')},
    report: {url: 'http://127.0.0.1:' + modelPort, model: 'e2e-model', retry_interval: '250ms', map_template: template('map.txt'), reduce_template: template('reduce.txt'), final_template: template('final.txt'), html_template: template('report.html')},
    logs: {chat_template: template('logs-chat.txt')},
    folders: {share: path.join(dir, 'share')},
    server: {bind: '127.0.0.1', port, base_path: '/night'}
  };
}

function merged(base, changes = {}) {
  const result = structuredClone(base);
  for (const [section, values] of Object.entries(changes)) result[section] = {...result[section], ...values};
  return result;
}

// The service reads settings from VLLM_* and NIGHTAGENT_* variables, so the part's settings file must be all there is.
const quiet = Object.fromEntries(Object.entries(process.env).filter(([name]) => !/^(VLLM|NIGHTAGENT)_/.test(name)));

function boot(file, args, env) {
  let text = '';
  const child = spawn(path.join(root, 'build', file), args, {cwd: root, env: {...quiet, ...env}, stdio: ['ignore', 'pipe', 'pipe']});
  child.stdout.on('data', chunk => { text += chunk; });
  child.stderr.on('data', chunk => { text += chunk; });
  child.on('error', error => { text += error.message; });
  return {child, output: () => text};
}

async function end(child) {
  if (!child || child.exitCode !== null || child.signalCode !== null) return;
  const exited = new Promise(resolve => child.once('exit', resolve));
  child.kill('SIGTERM');
  if (await endsWithin(exited, STOP_MS)) return;
  child.kill('SIGKILL');
  await exited;
}

async function answers(service, endpoint) {
  const deadline = Date.now() + READY_MS;
  while (Date.now() < deadline) {
    if (service.child.exitCode !== null) throw new Error('The service ended:\n' + service.output());
    try { if ((await fetch(endpoint)).ok) return; } catch { /* not listening yet */ }
    await sleep(100);
  }
  throw new Error('The service did not answer at ' + endpoint + ':\n' + service.output());
}

// The test object of one part, with its own folder, ports and service.
async function harness(name, browser, ports) {
  const dir = await mkdtemp(path.join(tmpdir(), 'nightagent-logs-' + name + '-'));
  const share = path.join(dir, 'share');
  const config = path.join(dir, 'nightagent.yaml');
  const [port, modelPort] = ports;
  await mkdir(path.join(share, 'inbox'), {recursive: true});
  const model = boot('fake-vllm', ['-address', '127.0.0.1:' + modelPort], {});
  // A part may ask the model for its calls before the service ever calls it.
  await answers(model, 'http://127.0.0.1:' + modelPort + '/calls');
  let current = defaults(dir, port, modelPort);
  let service = null;
  const contexts = [];
  const errors = [];
  const allowed = [];
  const t = {
    name, root, dir, share, config, port, modelPort, url: '',
    settings: () => structuredClone(current),
    output: () => (service ? service.output() : '') + model.output(),
    async start(changes) {
      current = merged(current, changes);
      await writeFile(config, JSON.stringify(current, null, 2));
      service = boot('nightagent', ['-config', config, 'serve'], {FAKE_CLAUDE_STATE: dir, NIGHTAGENT_CONTAINER: 'no'});
      t.url = 'http://127.0.0.1:' + port + (current.server.base_path || '') + '/';
      await answers(service, 'http://127.0.0.1:' + port + '/healthz');
    },
    async stop() { await end(service?.child); },
    async restart(changes) { await t.stop(); await t.start(changes); },
    allow(pattern) { allowed.push(pattern); },
    async page({width = 1440, ...options} = {}) {
      const context = await browser.newContext({viewport: {width, height: HEIGHTS[width] || 900}, ...options});
      contexts.push(context);
      const page = await context.newPage();
      page.setDefaultTimeout(TIMEOUT_MS);
      const failed = text => { if (!allowed.some(pattern => pattern.test(text))) errors.push(width + 'px: ' + text); };
      page.on('pageerror', error => failed(String(error)));
      page.on('console', message => {
        if (message.type() !== 'error') return;
        const location = message.location().url;
        failed(message.text() + (location ? ' at ' + location : ''));
      });
      return page;
    },
    async runFlows(flows) {
      const failures = [];
      for (const flow of flows) {
        try {
          await flow.run();
        } catch (caught) {
          const error = caught instanceof Error ? caught : new Error(String(caught));
          error.message = flow.name + ': ' + error.message;
          console.error('FAIL ' + (error.stack || error));
          failures.push(flow.name);
        } finally {
          const open = contexts.splice(0);
          for (const context of open) await context.close().catch(() => {});
        }
      }
      if (failures.length) throw new Error('Failed flows:\n' + failures.map(name => '- ' + name).join('\n'));
    },
    async sideways(page) {
      const layout = await page.evaluate(() => ({
        fits: document.documentElement.scrollWidth <= innerWidth,
        width: document.documentElement.scrollWidth,
        offenders: [...document.querySelectorAll('body *')].map(element => ({element, rect: element.getBoundingClientRect()}))
          .filter(({rect}) => rect.right > innerWidth + 1 || rect.left < -1)
          .sort((a, b) => b.rect.right - a.rect.right)
          .slice(0, 5)
          .map(({element, rect}) => ({tag: element.tagName, class: element.className, left: Math.round(rect.left), right: Math.round(rect.right), width: Math.round(rect.width)}))
      }));
      assert.ok(layout.fits, 'the page scrolls sideways at ' + page.viewportSize().width + ' pixels: ' + JSON.stringify(layout));
    },
    async shot(page, file) {
      await mkdir(screenshots, {recursive: true});
      await page.evaluate(async () => { await document.fonts.ready; window.scrollTo(0, 0); });
      await page.screenshot({path: path.join(screenshots, file + '.png'), fullPage: true, animations: 'disabled', style: DOCUMENTATION_SCREENSHOT_STYLE});
    }
  };
  t.finish = async () => {
    for (const context of contexts.splice(0)) await context.close().catch(() => {});
    await end(service?.child);
    await end(model.child);
    await rm(dir, {recursive: true, force: true});
    assert.deepEqual(errors, [], 'errors in the browser console:\n' + errors.join('\n'));
  };
  return t;
}

async function runPart(name, browser, ports) {
  const part = require(path.join(__dirname, 'e2e-logs-' + name + '.cjs'));
  const t = await harness(name, browser, ports);
  const began = Date.now();
  try {
    await t.start(typeof part.settings === 'function' ? part.settings(t) : part.settings);
    await part.run(t);
  } catch (error) {
    await t.finish().catch(() => {});
    throw Object.assign(error, {output: t.output()});
  }
  await t.finish();
  return Date.now() - began;
}

// Runs the tasks in order, at most `most` at a time, and settles like Promise.allSettled.
async function settledInTurn(tasks, most) {
  const results = [];
  let next = 0;
  const worker = async () => {
    while (next < tasks.length) {
      const index = next++;
      [results[index]] = await Promise.allSettled([tasks[index]()]);
    }
  };
  await Promise.all(Array.from({length: Math.min(most, tasks.length)}, worker));
  return results;
}

async function main() {
  const wanted = process.argv.slice(2);
  const parts = (await readdir(__dirname)).map(file => PART_FILE.exec(file)?.[1]).filter(Boolean).sort();
  if (!parts.length) throw new Error('No browser parts: there is no scripts/e2e-logs-<part>.cjs');
  const unknown = wanted.filter(name => !parts.includes(name));
  if (unknown.length) throw new Error('No part ' + unknown.join(', ') + '. The parts are: ' + parts.join(', '));
  const chosen = wanted.length ? wanted : parts;
  const requested = [];
  for (let i = 0; i < chosen.length; i++) {
    requested.push(firstPort ? firstPort + 2 * i : 0, firstModelPort ? firstModelPort + 2 * i : 0);
  }
  const allocated = await allocatePorts(chosen.length * 2, {requested});
  const ports = chosen.map((_, index) => allocated.slice(index * 2, index * 2 + 2));
  const browser = await launch();
  try {
    const most = Number(process.env.NIGHTAGENT_JOBS) || chosen.length;
    const results = await settledInTurn(chosen.map((name, i) => () => runPart(name, browser, ports[i])), most);
    let failed = 0;
    results.forEach((result, i) => {
      if (result.status === 'fulfilled') {
        console.log('PASS ' + chosen[i] + ' (' + (result.value / 1000).toFixed(1) + ' s)');
        return;
      }
      failed++;
      console.error('FAIL ' + chosen[i] + ': ' + (result.reason?.stack || result.reason));
      if (result.reason?.output) console.error('--- output of the service\n' + result.reason.output);
    });
    if (failed) throw new Error(failed + ' of ' + chosen.length + ' browser parts failed');
  } finally {
    await browser.close();
  }
}

main().catch(error => { console.error(error.message); process.exitCode = 1; });
