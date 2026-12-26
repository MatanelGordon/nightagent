'use strict';

const assert = require('node:assert/strict');
const {readFileSync} = require('node:fs');
const http = require('node:http');
const path = require('node:path');
const test = require('node:test');
const {assertE2ERunners, expected} = require('./check-e2e-target.cjs');
const {helpers: chatHelpers} = require('./e2e-logs-chat.cjs');

const script = (name) => readFileSync(path.join(__dirname, name), 'utf8');

test('accepts every browser entry point exactly once', () => {
  assert.doesNotThrow(() => assertE2ERunners(expected.map((file) => `node ${file}`).join('\n')));
});

test('expects the rerun, notice and Sources workflows', () => {
  assert.ok(expected.includes('scripts/e2e-reruns.cjs'));
  assert.ok(expected.includes('scripts/e2e-notices.cjs'));
  assert.ok(expected.includes('scripts/e2e-sources.cjs'));
  assert.ok(expected.includes('scripts/e2e-queue-rule.cjs'));
  assert.ok(expected.includes('scripts/e2e-chain.cjs'));
  assert.equal(expected.length, 11);
});

test('rejects the round-one omission of every runner after the shell', () => {
  assert.throws(
    () => assertE2ERunners('node scripts/e2e-shell.cjs\n'),
    /scripts\/e2e-app-runs\.cjs.*expected once, found 0/,
  );
});

test('rejects duplicate browser runner lines', () => {
  const output = [...expected, expected[0]].map((file) => `node ${file}`).join('\n');
  assert.throws(() => assertE2ERunners(output), /scripts\/e2e-shell\.cjs.*expected once, found 2/);
});

test('compound text and Logs records use locators that include their child content', () => {
  const reruns = script('e2e-reruns.cjs');
  const logs = script('e2e-logs-uifix.cjs');
  assert.doesNotMatch(reruns, /getByText\('The chain is empty', \{exact: true\}\)/);
  assert.match(reruns, /\^The chain is empty · Add a prompt\$/);
  assert.doesNotMatch(logs, /getByText\(UI_SAFE, \{exact: true\}\)/);
  assert.match(logs, /const uiMessage = uiRow\.locator\('\.logs-message'\)/);
});

test('slow Logs questions wait for the first page request to reach the model', () => {
  const chat = script('e2e-logs-chat.cjs');
  const calls = script('e2e-logs-chat-calls.cjs');
  assert.match(chat, /async function waitForModelCall\(t, page, sent\)/);
  assert.match(chat, /await page\.waitForEvent\('request'/);
  assert.match(chat, /await modelCalls\(t, false\)/);
  assert.match(chat, /await waitForModelCall\(t, page, sent\)/);
  assert.match(calls, /await waitForModelCall\(t, first, sent\)/);
  assert.doesNotMatch(chat, /page\.chat\.requests\.length < 2/);
  assert.doesNotMatch(calls, /first\.chat\.requests\.length < 2/);
});

test('the model receipt helper observes the page request and the fake server call', async (t) => {
  let reads = 0;
  const server = http.createServer((request, response) => {
    assert.equal(request.url, '/calls');
    assert.equal(request.method, 'GET');
    response.setHeader('Content-Type', 'application/json');
    response.end(JSON.stringify(++reads === 1 ? [] : [{kind: 'action'}]));
  });
  await new Promise((resolve, reject) => {
    server.once('error', reject);
    server.listen(0, '127.0.0.1', resolve);
  });
  t.after(
    () =>
      new Promise((resolve, reject) =>
        server.close((error) => (error ? reject(error) : resolve())),
      ),
  );
  const page = {
    chat: {requests: []},
    waitForEvent: async (event, options) => {
      assert.equal(event, 'request');
      const request = {url: () => 'http://example.com/api/logs/chat'};
      assert.equal(options.predicate(request), true);
      page.chat.requests.push({request});
      return request;
    },
  };
  const address = server.address();
  assert.ok(address && typeof address === 'object');
  await chatHelpers.waitForModelCall({modelPort: address.port}, page, 0);
  assert.equal(reads, 2);
});

test('the second-tab refusal wait is armed before the question is sent', () => {
  const calls = script('e2e-logs-chat-calls.cjs');
  const armed = calls.indexOf('const refused = second.waitForResponse');
  const sent = calls.indexOf('const waiting = ask(second, WHY)', armed);
  const observed = calls.indexOf('await refused', sent);
  assert.ok(
    armed >= 0 && sent > armed && observed > sent,
    'the 409 response can arrive before its wait',
  );
});

test('the UI error flow expects safe text and rejects the private text from every loaded row', () => {
  const logs = script('e2e-logs-uifix.cjs');
  assert.match(logs, /const UI_PRIVATE = 'Browser-only filter record'/);
  assert.match(logs, /const UI_SAFE = 'Error in the page'/);
  assert.match(logs, /const uiRow = page\.locator\('\.logs-row'/);
  assert.match(logs, /logsDB\.query\('select \* from logs'/);
  assert.match(logs, /JSON\.stringify\(loadedRows\)\.includes\(UI_PRIVATE\)/);
  assert.doesNotMatch(logs, /hasText: UI_PRIVATE/);
});

test('the notice runner owns every requested desktop and phone screenshot', () => {
  const notices = script('e2e-notices.cjs');
  for (const name of [
    'add-prompt',
    'run-again',
    'runs-nothing-scheduled',
    'prompts-first-run',
    'notice',
    'models',
    'model-edit',
  ]) {
    assert.match(notices, new RegExp(`'${name}'`));
  }
  assert.match(notices, /name}-\$\{width === 390 \? 'phone' : 'desktop'\}/);
});

test('the chain runner takes each picture of the chain at desktop and phone width', () => {
  const chain = script('e2e-chain.cjs');
  for (const name of [
    'chain-empty',
    'chain-running',
    'chain-ahead',
    'chain-long',
    'add-when',
    'pick',
  ])
    assert.match(chain, new RegExp(`await shots\\(page, '${name}',`));
  // The prompts that wait for a step of a run, and the hours that close, are the second part of that runner.
  assert.match(chain, /require\('\.\/e2e-chain-links\.cjs'\)/);
  const links = script('e2e-chain-links.cjs');
  for (const name of ['pick-running', 'chain-blocked', 'chain-blocked-entry', 'chain-went-on'])
    assert.match(links, new RegExp(`await shots\\(page, '${name}',`));
  const support = script('e2e-chain-support.cjs');
  assert.match(support, /for \(const size of \[desktop, phone\]\)/);
  assert.match(support, /name}-\$\{size === phone \? 'phone' : 'desktop'\}/);
});

test('the hold harness is one file that the runners share', () => {
  for (const name of ['e2e-app-runs.cjs', 'e2e-reruns.cjs', 'e2e-chain.cjs']) {
    const runner = script(name);
    assert.match(runner, /require\('\.\/e2e-hold-support\.cjs'\)/);
    assert.doesNotMatch(runner, /\[HOLD:\(/, name + ' has a harness of its own');
  }
  assert.match(script('e2e-hold-support.cjs'), /e2e-hold-harness\.cjs/);
});

test('the working hours of the fixtures open hours from now, including across UTC midnight', () => {
  const {dailySchedule, opening} = require('./e2e-schedule-support.cjs');
  const now = new Date('2026-12-25T18:55:00Z');
  const schedule = dailySchedule(now);
  assert.equal(schedule.timezone, 'UTC');
  assert.equal(schedule.start, '06:30');
  // They are closed now, so a prompt that a script adds waits.
  assert.equal(schedule.stop_after, '07:30');
  assert.deepEqual(
    {...opening(now), date: opening(now).date.toISOString()},
    {date: '2026-12-26T06:30:00.000Z', weekday: 'Saturday', text: 'Sat 26 Dec 06:30'},
  );
  assert.equal(dailySchedule(new Date('2026-12-25T11:05:00Z')).stop_after, '00:30');
  assert.deepEqual(schedule.days, [
    'Sunday',
    'Monday',
    'Tuesday',
    'Wednesday',
    'Thursday',
    'Friday',
    'Saturday',
  ]);
});
