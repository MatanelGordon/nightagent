'use strict';

const assert = require('node:assert/strict');
const {readFileSync} = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const {assertE2ERunners, expected} = require('./check-e2e-target.cjs');

const script = (name) => readFileSync(path.join(__dirname, name), 'utf8');

test('accepts every browser entry point exactly once', () => {
  assert.doesNotThrow(() => assertE2ERunners(expected.map((file) => `node ${file}`).join('\n')));
});

test('expects the rerun, notice and Sources workflows', () => {
  assert.ok(expected.includes('scripts/e2e-reruns.cjs'));
  assert.ok(expected.includes('scripts/e2e-notices.cjs'));
  assert.ok(expected.includes('scripts/e2e-sources.cjs'));
  assert.equal(expected.length, 9);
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
  assert.doesNotMatch(reruns, /getByText\('Nothing is scheduled', \{exact: true\}\)/);
  assert.match(reruns, /\^Nothing is scheduled · Add a prompt\$/);
  assert.doesNotMatch(logs, /getByText\(UI_MESSAGE, \{exact: true\}\)/);
  assert.match(logs, /const uiMessage = page\.locator\('\.logs-message'\)/);
});

test('the notice runner owns every requested desktop and phone screenshot', () => {
  const notices = script('e2e-notices.cjs');
  for (const name of [
    'add-prompt',
    'run-again',
    'runs-nothing-scheduled',
    'tonight-first-run',
    'notice',
    'models',
    'model-edit',
  ]) {
    assert.match(notices, new RegExp(`'${name}'`));
  }
  assert.match(notices, /name}-\$\{width === 390 \? 'phone' : 'desktop'\}/);
});
