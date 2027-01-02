'use strict';

// What the parts of the Moon browser test share: the list of checks with its summary, the fixtures, and the
// small questions about the page that several flows ask. It starts no browser: e2e-moon.cjs does, and passes
// the pages in.

const {spawn} = require('node:child_process');
const {cp} = require('node:fs/promises');
const path = require('node:path');
const {until} = require('./e2e-locator.cjs');
const {limit} = require('./e2e-time.cjs');

const desktop = {width: 1440, height: 900};
const phone = {width: 390, height: 844};

// A check that the app fails is a finding: it stays in the list, is marked, and makes the test fail. The others
// go on, so one run shows everything that is wrong.
function checks() {
  const results = [];
  async function check(name, run) {
    try {
      await run();
      results.push({name, ok: true});
      console.log(`  ok    ${name}`);
    } catch (error) {
      const why = String(error && error.message ? error.message : error).split('\n')[0];
      results.push({name, ok: false, why});
      console.log(`  FAIL  ${name}\n        ${why}`);
    }
  }
  function summary() {
    const failed = results.filter((result) => !result.ok);
    console.log(
      `\nMoon mode: ${results.length - failed.length} checks passed, ${failed.length} failed.`,
    );
    for (const result of failed) console.log(`  FINDING ${result.name}: ${result.why}`);
    return failed.length === 0;
  }
  return {check, summary, results};
}

// The model that writes the reports: without one a report stays queued for good. run gets the settings that name it.
// The system chooses the port, and fake-vllm says which one it is.
async function withModel(run) {
  const file = path.join(__dirname, '..', 'build', 'fake-vllm');
  const child = spawn(file, ['-address', '127.0.0.1:0'], {stdio: ['ignore', 'pipe', 'inherit']});
  try {
    const address = await new Promise((resolve, reject) => {
      child.once('error', reject);
      child.once('exit', (code) => reject(new Error(`fake-vllm ended with ${code}`)));
      child.stdout.once('data', (chunk) => resolve(String(chunk).trim()));
    });
    return await run({url: 'http://' + address, model: 'e2e-model', retry_interval: '250ms'});
  } finally {
    child.kill();
  }
}

// A run with two steps that has ended, each with its report, and prompts in the queue and in the drafts, so that the pages have
// something to show. The fake agent of the fixtures does the work.
async function seed(service) {
  const {context, api} = service;
  const call = async (endpoint, method = 'GET', data) => {
    const reply = await context.request.fetch(api + endpoint, {method, data});
    if (!reply.ok()) throw new Error(`${method} ${endpoint} answered ${reply.status()}`);
    return reply.json();
  };
  // The themes of the release, so that Settings has more than one look to choose.
  await cp(path.join(__dirname, '..', 'themes'), path.join(service.state, 'themes'), {
    recursive: true,
  });
  await call('/queue', 'POST', {name: 'first.md', content: '# First', new_chain: true});
  await call('/queue', 'POST', {name: 'second.md', content: '# Second', new_chain: true});
  const run = await call('/runs', 'POST', {});
  await until(
    'the seeded run to finish, with a report of each step',
    async () => {
      const found = (await call('/status?limit=20')).runs?.find((item) => item.id === run.id);
      const finished = found?.finished && !found.finished.startsWith('0001-');
      return finished && found.steps.every((step) => step.report === 'ready');
    },
    limit(30000),
  );
  await call('/queue', 'POST', {name: 'waits.md', content: '# Waits', new_chain: true});
  return {call, run: run.id};
}

// Where the browser is, as the three parts of the address.
const where = (page) =>
  page.evaluate(() => ({
    search: location.search,
    hash: location.hash,
    params: Object.fromEntries(new URLSearchParams(location.search)),
  }));

const layer = (page, id) => page.locator(id ? `[data-moon-page="${id}"]` : '[data-moon-page]');
const moon = (page, id) => page.locator(`[data-moon="${id}"]`);
const onMoon = (page, id) =>
  page.evaluate((want) => document.activeElement?.dataset?.moon === want, id);
const titleFocused = (page) =>
  page.evaluate(() => document.activeElement?.id === 'moon-page-title');

// A visit from the start: the address, then the home or the page it names.
async function visit(page, app, query = '', hash = '') {
  await page.goto('about:blank');
  await page.goto(app + '?ui=moon' + query + hash);
  await page.locator('.moon-home, [data-moon-page]').first().waitFor({state: 'attached'});
}

const sideways = (page) => page.evaluate(() => document.documentElement.scrollWidth > innerWidth);

// The boxes of the things a finger has to hit, as "name: width x height" for each that is too small.
async function small(page, selector, least = 44) {
  return page.evaluate(
    ({selector, least}) =>
      [...document.querySelectorAll(selector)]
        .filter((element) => element.getClientRects().length)
        .map((element) => [element, element.getBoundingClientRect()])
        .filter(([, box]) => box.width < least - 0.5 || box.height < least - 0.5)
        .map(
          ([element, box]) =>
            `${element.dataset.moon || element.className || element.tagName}: ${Math.round(box.width)}x${Math.round(box.height)}`,
        ),
    {selector, least},
  );
}

const pause = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

module.exports = {
  checks,
  desktop,
  layer,
  moon,
  onMoon,
  pause,
  phone,
  seed,
  sideways,
  small,
  titleFocused,
  visit,
  where,
  withModel,
};
