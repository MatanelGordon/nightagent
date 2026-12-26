'use strict';

const assert = require('node:assert/strict');
const test = require('node:test');
const {timeoutFrom, timeoutMessage} = require('./e2e-shell-support.cjs');
const {limit} = require('./e2e-time.cjs');

test('shell E2E timeout is CI-appropriate and configurable', () => {
  assert.equal(timeoutFrom(undefined), limit(30000));
  assert.equal(timeoutFrom('45000'), 45000);
  assert.throws(() => timeoutFrom('later'), /positive number/);
  assert.throws(() => timeoutFrom('0'), /positive number/);
});

test('shell E2E timeout diagnostics name the wait and last observed state', () => {
  const message = timeoutMessage(
    'run abc to finish',
    30000,
    'run: {"id":"abc","finished":""}\nservice output: queued',
  );
  assert.match(message, /Timed out after 30000 ms waiting for run abc to finish/);
  assert.match(message, /"finished":""/);
  assert.match(message, /service output: queued/);
});
