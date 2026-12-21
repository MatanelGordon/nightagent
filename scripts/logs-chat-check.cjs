'use strict';

// The ten questions of tests.md, section 6, against a real model server (A24). Run by hand:
//   make build && VLLM_URL=http://host:8000 VLLM_MODEL=name node scripts/logs-chat-check.cjs
// Optional: VLLM_TOKEN, VLLM_CONTEXT (report.context_window, default 32768), NIGHTAGENT_CHECK_PORT,
// NIGHTAGENT_PLAYWRIGHT (the folder of playwright-core), and LOGS_CHAT_ROUTED=1, which serves the range
// from testdata/logs/range.jsonl instead of the service's reader.
// It copies testdata/logs/night to a temporary share, starts build/nightagent on it, opens the Logs page
// in Chromium over the night, asks each question in a new chat and prints the answer, the calls and the
// tokens, and whether the planted fact was found. A person decides the rest: at least eight right, none
// invented, a median of at most 30,000 tokens. It ends with 1 when the facts or the tokens fall short.

const {spawn} = require('node:child_process');
const {cp, mkdtemp, rm, writeFile} = require('node:fs/promises');
const net = require('node:net');
const {tmpdir} = require('node:os');
const path = require('node:path');
const {chromium} = require(process.env.NIGHTAGENT_PLAYWRIGHT || 'playwright-core');
const {fixture} = require('./e2e-logs-chat.cjs');

const root = path.resolve(__dirname, '..');
const RANGE = {from: Date.parse('2026-12-18T06:00:00Z'), to: Date.parse('2026-12-19T06:00:00Z')}; // 08:00 to 08:00 in Asia/Jerusalem
const QUESTION_MS = 10 * 60 * 1000;
const READY_MS = 15000;
const RIGHT = 8;
const MEDIAN_TOKENS = 30000;

// The questions and the facts planted in the night (tests.md, section 6).
const QUESTIONS = [
  ['Why did 02a-refactor fail?', /legacy-cart/i],
  ['Which step took the longest?', /03b-docs/i],
  ['How much time was lost waiting for usage limits?', /\b10\s*min/i],
  ['Did the nightly run start on time?', /\b3\s*s(ec(ond)?s?)?\b/i],
  ['Why did the schedule weekly-audit not run?', /time ?limit|timed? ?out/i],
  ['Were there problems with the model server?', /503[\s\S]*\b7\b|\b7\b[\s\S]*503|seven/i],
  ['What did the agent change in 01a-tests?', /cart\.test\.js/i],
  ['Show me every Git error.', /diff[\s\S]*(kept|worktree)|(kept|worktree)[\s\S]*diff/i],
  ['How many tokens did the reports use?', /48,?210/],
  ['Did anyone fail to log in?', /\bno\b|\bnone\b|nobody|no one/i]
];

const sleep = ms => new Promise(resolve => setTimeout(resolve, ms));

// A port that nothing listens on: the one asked for, or any. Another service on
// it would answer in place of this one.
function freePort(wanted = 0) {
  return new Promise((resolve, reject) => {
    const server = net.createServer();
    server.on('error', error => reject(new Error('Port ' + wanted + ' is taken: ' + error.message)));
    server.listen(wanted, '127.0.0.1', () => {
      const {port} = server.address();
      server.close(() => resolve(port));
    });
  });
}

async function service(dir, port) {
  const share = path.join(dir, 'share');
  await cp(path.join(root, 'testdata', 'logs', 'night'), share, {recursive: true});
  const config = path.join(dir, 'nightagent.yaml');
  await writeFile(config, JSON.stringify({
    schedule: {days: [], stop_after: '', timezone: 'Asia/Jerusalem'},
    harness: {command: [path.join(root, 'build', 'fake-claude'), '-p', '{prompt}']},
    report: {url: process.env.VLLM_URL, model: process.env.VLLM_MODEL, token: process.env.VLLM_TOKEN || '', context_window: Number(process.env.VLLM_CONTEXT || 32768)},
    logs: {keep_days: 0, step_keep_days: 0, chat_template: path.join(root, 'templates', 'logs-chat.txt')},
    folders: {share},
    server: {bind: '127.0.0.1', port}
  }, null, 2));
  // The service reads settings from VLLM_* and NIGHTAGENT_* variables, so the file must be all there is.
  const env = Object.fromEntries(Object.entries(process.env).filter(([name]) => !/^(VLLM|NIGHTAGENT)_/.test(name)));
  let output = '';
  const child = spawn(path.join(root, 'build', 'nightagent'), ['-config', config, 'serve'], {cwd: root, env, stdio: ['ignore', 'pipe', 'pipe']});
  child.stdout.on('data', chunk => { output += chunk; });
  child.stderr.on('data', chunk => { output += chunk; });
  for (const deadline = Date.now() + READY_MS; ; await sleep(100)) {
    if (child.exitCode !== null) throw new Error('The service ended:\n' + output);
    try { if ((await fetch('http://127.0.0.1:' + port + '/healthz')).ok) return child; } catch { /* not listening yet */ }
    if (Date.now() > deadline) throw new Error('The service did not answer:\n' + output);
  }
}

// The Logs page over the night, with the chat in front.
async function nightPage(browser, port) {
  const page = await (await browser.newContext({viewport: {width: 1440, height: 1000}})).newPage();
  page.on('pageerror', error => console.error('page error: ' + error));
  if (process.env.LOGS_CHAT_ROUTED) {
    const night = fixture.fixtureNight();
    await page.route(url => url.pathname.endsWith('/api/logs/range'), route => route.fulfill({status: 200, contentType: 'application/x-ndjson', body: fixture.rangeAnswer(night, new URL(route.request().url()))}));
  }
  await page.goto('http://127.0.0.1:' + port + '/#logs');
  await page.waitForFunction(() => logsPage.info?.chat && !logsDB.state.loading, undefined, {timeout: READY_MS});
  const chat = await page.evaluate(() => logsPage.info.chat);
  if (!chat.ready) throw new Error('The chat is not ready: ' + chat.reason);
  const loaded = await page.evaluate(range => logsPage.load({...range, app: true, steps: [], allSteps: false}), RANGE);
  if (!loaded.rows) throw new Error('No rows of the night were loaded: ' + JSON.stringify(loaded) + '. Is the reader of page-reader there? LOGS_CHAT_ROUTED=1 serves range.jsonl instead.');
  return page;
}

async function ask(page, question) {
  // Ask floats and starts closed on a wide screen.
  const launcher = page.locator('[data-log="open-ask"]');
  if (await launcher.isVisible()) await launcher.click();
  await page.locator('[data-chat="new"]').click();
  await page.locator('#chat-question').fill(question);
  await page.locator('[data-chat="ask"]').click();
  await page.waitForFunction(() => document.querySelector('.chat-entry .chat-usage')?.textContent && document.querySelector('[data-chat="stop"]').hidden, undefined, {timeout: QUESTION_MS});
  return page.evaluate(() => {
    const entry = document.querySelector('.chat-entry');
    const problem = entry.querySelector('.chat-problem');
    return {answer: entry.querySelector('.chat-answer').innerText, steps: [...entry.querySelectorAll('.chat-step summary')].map(item => item.textContent),
      queries: [...entry.querySelectorAll('.chat-query')].map(item => item.dataset.chatQuery), problem: problem.hidden ? '' : problem.textContent, usage: entry.querySelector('.chat-usage').textContent};
  });
}

const counted = (usage, word) => Number(((new RegExp('([\\d,]+) ' + word)).exec(usage) || [0, '0'])[1].replace(/,/g, ''));
const indent = text => text.trim().split('\n').map(line => '    ' + line).join('\n');

async function main() {
  if (!process.env.VLLM_URL || !process.env.VLLM_MODEL) {
    console.error('Usage: VLLM_URL=http://host:8000 VLLM_MODEL=name node scripts/logs-chat-check.cjs (after make build)');
    process.exitCode = 2;
    return;
  }
  const dir = await mkdtemp(path.join(tmpdir(), 'nightagent-chat-check-'));
  const port = await freePort(Number(process.env.NIGHTAGENT_CHECK_PORT) || 0);
  let child = null;
  let browser = null;
  try {
    child = await service(dir, port);
    browser = await chromium.launch(process.env.NIGHTAGENT_CHROMIUM ? {executablePath: process.env.NIGHTAGENT_CHROMIUM} : {});
    const page = await nightPage(browser, port);
    const results = [];
    for (const [i, [question, fact]] of QUESTIONS.entries()) {
      const started = Date.now();
      const got = await ask(page, question);
      const found = fact.test(got.answer);
      results.push({found, tokens: counted(got.usage, 'tokens'), calls: counted(got.usage, 'calls')});
      console.log('\n' + (i + 1) + '. ' + question + '\n  fact ' + (found ? 'found' : 'NOT found') + ' · ' + got.usage + ' · ' + Math.round((Date.now() - started) / 1000) + ' s');
      console.log('  steps: ' + (got.steps.join(' | ') || 'none'));
      if (got.problem) console.log('  problem: ' + got.problem);
      console.log('  answer:\n' + indent(got.answer || '(none)'));
      for (const sql of got.queries) console.log('  query:\n' + indent(sql));
    }
    const tokens = results.map(item => item.tokens).sort((a, b) => a - b);
    const median = (tokens[(tokens.length - 1) >> 1] + tokens[tokens.length >> 1]) / 2;
    const right = results.filter(item => item.found).length;
    console.log('\nFacts found: ' + right + ' of ' + results.length + ' (A24 needs ' + RIGHT + ', and none invented: read the answers).' +
      '\nMedian tokens: ' + median.toLocaleString('en-US') + ' (at most ' + MEDIAN_TOKENS.toLocaleString('en-US') + '). Most calls of one question: ' + Math.max(...results.map(item => item.calls)) + '.');
    if (right < RIGHT || median > MEDIAN_TOKENS) process.exitCode = 1;
  } finally {
    await browser?.close();
    if (child && child.exitCode === null) {
      const exited = new Promise(resolve => child.once('exit', resolve));
      child.kill('SIGTERM');
      await exited;
    }
    await rm(dir, {recursive: true, force: true});
  }
}

main().catch(error => { console.error(error.message); process.exitCode = 1; });
