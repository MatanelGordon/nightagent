'use strict';

// The browser helper of the QA pass on pull requests (docs/PR-QA.md). An agent calls it once per action,
// from any folder, and one Chrome stays open between the calls:
//   node scripts/pr-qa/browse.cjs start                     launch Chrome (serve.sh gives it the app)
//   node scripts/pr-qa/browse.cjs open [path]               open a page of the app: #settings, /night/#logs
//   node scripts/pr-qa/browse.cjs click <selector-or-text>  a CSS selector, else an accessible name, else text
//   node scripts/pr-qa/browse.cjs type <field> <text>       fill a field, found like click (a label works)
//   node scripts/pr-qa/browse.cjs press <key>               press a key: Enter, Escape, Tab, ArrowDown...
//   node scripts/pr-qa/browse.cjs text [selector]           print the visible text of the page or an element
//   node scripts/pr-qa/browse.cjs wait <text> [--timeout S] wait until the text shows (10 s by default)
//   node scripts/pr-qa/browse.cjs shot <name> [--width N]   full-page screenshot, 1440x900 or 390x844
//   node scripts/pr-qa/browse.cjs console                   console errors and CSP violations since start
//   node scripts/pr-qa/browse.cjs check                     objective checks of the current page
//   node scripts/pr-qa/browse.cjs stop                      close Chrome
// check reports sideways scrolling at 390 pixels, and the console errors, CSP violations, failed requests
// and requests to other hosts since the last open.
// It refuses arguments that hold a credential or 12 characters of one, so an agent that was talked into
// it cannot type a key into the app or a screenshot's name.
// Exit status: 0 done; 1 the page did not do it (nothing matches, a timeout, check found problems);
// 2 the helper could not run (wrong arguments, no browser, a credential in an argument).

// The functions given to page.evaluate run in the page, where these exist.
/* global document, window, requestAnimationFrame */

const {spawn} = require('node:child_process');
const {
  appendFileSync,
  existsSync,
  mkdirSync,
  openSync,
  readFileSync,
  rmSync,
  writeFileSync,
} = require('node:fs');
const path = require('node:path');
const {FILES, ROOT, readJson} = require('./state.cjs');
const {holdsPieceOfSecret, holdsSecret, withoutSecrets} = require('./secrets.cjs');

const TIMEOUT_MS = 10000;
const MAX_WAIT_S = 300;
const START_MS = 30000;
const POLL_MS = 200;
const SETTLE_MS = 3000;
const DESKTOP = 1440;
const PHONE = 390;
const HEIGHTS = {[DESKTOP]: 900, [PHONE]: 844};
const MIN_WIDTH = 320;
const MAX_WIDTH = 2560;
const MAX_TEXT = 8000;
const MAX_LISTED = 5;
const SHOT_NAME = /^[a-z0-9][a-z0-9-]{0,63}$/;
const KINDS = [
  ['console', 'console error'],
  ['csp', 'CSP violation'],
  ['request', 'failed request'],
  ['outside', 'request to another host'],
];

const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const fail = (status, message) => Object.assign(new Error(message), {status});
const relative = (file) => path.relative(ROOT, file);
const quote = (text) => JSON.stringify(text);

function appUrl() {
  const server = readJson(FILES.server);
  if (!server?.url)
    throw fail(
      2,
      'No app is running: scripts/pr-qa/serve.sh start writes ' + relative(FILES.server),
    );
  return new URL(server.url);
}

function readEvents() {
  if (!existsSync(FILES.events)) return [];
  return readFileSync(FILES.events, 'utf8')
    .split('\n')
    .filter(Boolean)
    .flatMap((line) => {
      try {
        return [JSON.parse(line)];
      } catch {
        return []; // a line the keeper is still writing
      }
    });
}

// The events of the current page: those after the last open.
function sinceOpen(events) {
  const last = events.findLastIndex((event) => event.kind === 'open');
  return events.slice(last + 1);
}

// grouped prints each different text once, with how often it came and on which page.
function grouped(events) {
  const counts = new Map();
  for (const event of events) {
    const key = event.text + '\n' + event.page;
    counts.set(key, (counts.get(key) || 0) + 1);
  }
  return [...counts].map(([key, count]) => {
    const [text, page] = key.split('\n');
    return '  ' + (count > 1 ? count + 'x ' : '') + text + (page ? '  (on ' + page + ')' : '');
  });
}

async function connect() {
  const state = readJson(FILES.browser);
  if (!state)
    throw fail(2, 'The browser is not running. Start it with: node scripts/pr-qa/browse.cjs start');
  const puppeteer = require('puppeteer');
  let browser;
  try {
    browser = await puppeteer.connect({browserWSEndpoint: state.endpoint, defaultViewport: null});
  } catch (error) {
    throw fail(2, 'The browser does not answer (' + error.message + '). Run stop, then start.');
  }
  const page = (await browser.pages()).at(-1);
  if (!page) throw fail(2, 'The browser has no page open. Run stop, then start.');
  page.setDefaultTimeout(TIMEOUT_MS);
  return {browser, page};
}

// settle waits until the page is quiet: few requests in flight, fonts loaded, two frames drawn.
async function settle(page) {
  await page
    .waitForNetworkIdle({idleTime: 300, timeout: SETTLE_MS, concurrency: 2})
    .catch(() => {});
  await page
    .evaluate(async () => {
      await document.fonts.ready;
      await new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)));
    })
    .catch(() => {});
}

async function describe(handle) {
  return handle.evaluate((element) => {
    const name =
      element.getAttribute('aria-label') ||
      element.innerText ||
      element.value ||
      element.getAttribute('placeholder') ||
      '';
    const short = name.trim().replace(/\s+/g, ' ').slice(0, 60);
    return (
      element.tagName.toLowerCase() +
      (element.id ? '#' + element.id : '') +
      (short ? ' ' + JSON.stringify(short) : '')
    );
  });
}

async function firstVisible(page, selector) {
  let handles;
  try {
    handles = await page.$$(selector);
  } catch {
    return null; // not a valid selector of this kind
  }
  let found = null;
  for (const handle of handles) {
    if (!found && (await handle.isVisible())) found = handle;
    else await handle.dispose();
  }
  return found;
}

// find waits for a visible element: target as a CSS selector, else as an accessible name (a button's
// text, a field's label), else as text on the page.
async function find(page, target) {
  if (!target) throw fail(2, 'Say which element: a CSS selector or its text');
  const selectors = [
    target,
    '::-p-aria(' + quote(target) + ')',
    '::-p-text(' + quote(target) + ')',
  ];
  const deadline = Date.now() + TIMEOUT_MS;
  for (;;) {
    for (const selector of selectors) {
      const handle = await firstVisible(page, selector);
      if (handle) return handle;
    }
    if (Date.now() > deadline) break;
    await sleep(POLL_MS);
  }
  throw fail(
    1,
    'Nothing visible matches ' +
      quote(target) +
      ' as a CSS selector, an accessible name or a text.',
  );
}

// Each page command says when the page reported new problems, so the agent does not have to ask.
async function act(page, work) {
  const before = readEvents().length;
  const said = await work();
  await settle(page);
  await sleep(POLL_MS); // the keeper writes what it saw a moment later
  const fresh = readEvents()
    .slice(before)
    .filter((event) => event.kind !== 'open');
  console.log(said);
  if (fresh.length)
    console.log(
      'The page reported ' + fresh.length + ' new problem(s); run check or console to see them.',
    );
}

async function start() {
  if (readJson(FILES.browser)) {
    try {
      const {browser} = await connect();
      await browser.disconnect();
      console.log('The browser is already running.');
      return;
    } catch {
      rmSync(FILES.browser, {force: true}); // left by a browser that is gone
    }
  }
  // A new browser starts a new pass: the screenshots and events of the last one go.
  rmSync(FILES.shots, {recursive: true, force: true});
  mkdirSync(FILES.shots, {recursive: true});
  writeFileSync(FILES.events, '');
  const log = openSync(FILES.log, 'w');
  const keeper = spawn(process.execPath, [path.join(__dirname, 'keeper.cjs')], {
    cwd: ROOT,
    env: withoutSecrets(process.env),
    detached: true,
    stdio: ['ignore', log, log],
  });
  keeper.unref();
  const deadline = Date.now() + START_MS;
  while (Date.now() < deadline && keeper.exitCode === null) {
    if (readJson(FILES.browser)) {
      const server = readJson(FILES.server);
      console.log(
        'The browser is ready' + (server?.url ? ' for ' + server.url : '') + '. Next: open',
      );
      return;
    }
    await sleep(POLL_MS);
  }
  throw fail(
    2,
    'Chrome did not start. ' +
      relative(FILES.log) +
      ' says:\n' +
      readFileSync(FILES.log, 'utf8').slice(-2000),
  );
}

async function open(page, target = '') {
  const base = appUrl();
  const url = new URL(target, base);
  if (url.origin !== base.origin)
    throw fail(2, 'open opens pages of the app only, such as ' + base.pathname + '#settings');
  appendFileSync(
    FILES.events,
    JSON.stringify({time: new Date().toISOString(), kind: 'open', page: url.href}) + '\n',
  );
  let status = 0;
  await act(page, async () => {
    let response;
    try {
      response = await page.goto(url.href, {waitUntil: 'load', timeout: TIMEOUT_MS});
    } catch (error) {
      throw fail(1, 'Could not open ' + url.href + ': ' + error.message);
    }
    status = response ? response.status() : 0;
    const heading = await page
      .$eval('h1, h2', (element) => element.innerText.trim())
      .catch(() => '');
    const answered = status ? ' (HTTP ' + status + ')' : '';
    return (
      'Opened ' +
      url.href +
      answered +
      ', title ' +
      quote(await page.title()) +
      (heading ? ', heading ' + quote(heading) : '')
    );
  });
  if (status >= 400) throw fail(1, 'The page answered HTTP ' + status);
}

async function click(page, target) {
  const handle = await find(page, target);
  const name = await describe(handle);
  const isDisabled = await handle.evaluate(
    (element) => element.disabled === true || element.getAttribute('aria-disabled') === 'true',
  );
  if (isDisabled) throw fail(1, 'The ' + name + ' is disabled');
  await act(page, async () => {
    await handle.click();
    return 'Clicked ' + name;
  });
}

async function type(page, target, text) {
  if (text === undefined) throw fail(2, 'Say what to type: type <field> <text>');
  const handle = await find(page, target);
  const name = await describe(handle);
  await act(page, async () => {
    await handle.asLocator().setTimeout(TIMEOUT_MS).fill(text);
    return 'Filled ' + name + ' with ' + text.length + ' character(s)';
  });
}

async function press(page, key) {
  if (!key) throw fail(2, 'Say which key: press Enter');
  await act(page, async () => {
    try {
      await page.keyboard.press(key);
    } catch (error) {
      throw fail(2, 'Cannot press ' + quote(key) + ': ' + error.message);
    }
    return 'Pressed ' + key;
  });
}

async function text(page, target) {
  const handle = target ? await find(page, target) : await page.$('body');
  const shown = handle ? await handle.evaluate((element) => element.innerText) : '';
  const cut =
    shown.length > MAX_TEXT ? '\n(cut: ' + (shown.length - MAX_TEXT) + ' more characters)' : '';
  console.log(shown.slice(0, MAX_TEXT) + cut);
}

async function wait(page, wanted, seconds = TIMEOUT_MS / 1000) {
  if (!wanted) throw fail(2, 'Say which text to wait for: wait <text>');
  if (!(seconds > 0 && seconds <= MAX_WAIT_S))
    throw fail(2, '--timeout takes 1 to ' + MAX_WAIT_S + ' seconds');
  try {
    await page.waitForFunction(
      (t) => document.body?.innerText.includes(t),
      {timeout: seconds * 1000, polling: POLL_MS},
      wanted,
    );
  } catch {
    throw fail(1, quote(wanted) + ' did not show within ' + seconds + ' s');
  }
  console.log(quote(wanted) + ' shows');
}

async function shot(page, name, width = DESKTOP) {
  if (!SHOT_NAME.test(name || ''))
    throw fail(
      2,
      'Name the screenshot with lower-case letters, digits and dashes, such as settings-phone',
    );
  if (!(Number.isInteger(width) && width >= MIN_WIDTH && width <= MAX_WIDTH))
    throw fail(2, '--width takes ' + MIN_WIDTH + ' to ' + MAX_WIDTH + ' pixels');
  const height = HEIGHTS[width] || HEIGHTS[DESKTOP];
  const file = path.join(FILES.shots, name + '.png');
  mkdirSync(FILES.shots, {recursive: true});
  await page.setViewport({width, height});
  try {
    await settle(page);
    const full = await page.evaluate(() => document.documentElement.scrollHeight);
    await page.screenshot({path: file, fullPage: true});
    console.log(
      'Saved ' +
        relative(file) +
        ': ' +
        width +
        'x' +
        height +
        ' screen, ' +
        full +
        ' px of page. Look at it by reading the file.',
    );
  } finally {
    await page.setViewport(null);
  }
}

function showConsole() {
  const events = readEvents().filter((event) => event.kind === 'console' || event.kind === 'csp');
  if (!events.length) {
    console.log('No console errors or CSP violations since start.');
    return;
  }
  console.log(events.length + ' console error(s) and CSP violation(s) since start:');
  for (const line of grouped(events)) console.log(line);
}

// sideways measures the page at the given width and names the elements that stick out on the right.
async function sideways(page, width) {
  await page.setViewport({width, height: HEIGHTS[width] || HEIGHTS[DESKTOP]});
  try {
    await settle(page);
    return await page.evaluate((listed) => {
      const view = window.innerWidth;
      const scroll = document.documentElement.scrollWidth;
      if (scroll <= view) return null;
      const sticksOut = (element) => element.getBoundingClientRect().right > view + 1;
      const name = (element) =>
        element.tagName.toLowerCase() +
        (element.id ? '#' + element.id : '') +
        [...element.classList].map((c) => '.' + c).join('');
      const elements = [...document.querySelectorAll('body *')].filter(
        (element) => sticksOut(element) && ![...element.children].some(sticksOut),
      );
      const wide = elements
        .slice(0, listed)
        .map(
          (element) =>
            name(element) + ' ends at ' + Math.round(element.getBoundingClientRect().right) + ' px',
        );
      return {view, scroll, wide};
    }, MAX_LISTED);
  } finally {
    await page.setViewport(null);
  }
}

async function check(page) {
  const lines = [];
  const wide = await sideways(page, PHONE);
  if (wide) {
    lines.push(
      'The page scrolls sideways at ' +
        PHONE +
        ' px: it is ' +
        wide.scroll +
        ' px wide. Widest parts:',
    );
    lines.push(...wide.wide.map((part) => '  ' + part));
  }
  const events = sinceOpen(readEvents());
  for (const [kind, label] of KINDS) {
    const found = events.filter((event) => event.kind === kind);
    if (!found.length) continue;
    lines.push(found.length + ' ' + label + '(s):');
    lines.push(...grouped(found));
  }
  console.log('Checked ' + page.url() + ' since it was opened:');
  if (!lines.length) {
    console.log(
      '  no sideways scrolling at ' +
        PHONE +
        ' px, no console errors, CSP violations, failed requests or requests to other hosts',
    );
    return;
  }
  console.log(lines.join('\n'));
  throw fail(1, 'check found problems');
}

async function stop() {
  const state = readJson(FILES.browser);
  if (!state) {
    console.log('The browser is not running.');
    return;
  }
  try {
    const {browser} = await connect();
    await browser.close();
  } catch {
    try {
      process.kill(state.pid, 'SIGTERM');
    } catch {
      // already gone
    }
  }
  rmSync(FILES.browser, {force: true});
  console.log('The browser is closed.');
}

// options takes "--name value" pairs out of the arguments, so the rest are the words of the command.
function options(args) {
  const words = [];
  const values = {};
  for (let i = 0; i < args.length; i++) {
    const flag = /^--(width|timeout)$/.exec(args[i]);
    if (!flag) {
      words.push(args[i]);
      continue;
    }
    values[flag[1]] = Number(args[i + 1]);
    i++;
  }
  return {words, values};
}

function usage() {
  const lines = readFileSync(__filename, 'utf8').split('\n').slice(2);
  return lines
    .slice(
      0,
      lines.findIndex((line) => !line.startsWith('//')),
    )
    .map((line) => line.slice(3))
    .join('\n');
}

const PAGE_COMMANDS = {
  open: (page, words) => open(page, words[0]),
  click: (page, words) => click(page, words.join(' ')),
  type: (page, words) =>
    type(page, words[0], words.length < 2 ? undefined : words.slice(1).join(' ')),
  press: (page, words) => press(page, words[0]),
  text: (page, words) => text(page, words.join(' ')),
  wait: (page, words, values) => wait(page, words.join(' '), values.timeout),
  shot: (page, words, values) => shot(page, words[0], values.width),
  check: (page) => check(page),
};

async function main() {
  const [command, ...args] = process.argv.slice(2);
  if (args.some((arg) => holdsSecret(arg) || holdsPieceOfSecret(arg)))
    throw fail(2, 'Refused: an argument holds a credential, which must not reach the page.');
  if (command === 'start') return start();
  if (command === 'stop') return stop();
  if (command === 'console') return showConsole();
  const run = PAGE_COMMANDS[command];
  if (!run) throw fail(2, usage());
  const {words, values} = options(args);
  const {browser, page} = await connect();
  try {
    await run(page, words, values);
  } finally {
    await browser.disconnect();
  }
}

main().catch((error) => {
  console.error(error.status ? error.message : error.stack || String(error));
  process.exitCode = error.status || 2;
});
