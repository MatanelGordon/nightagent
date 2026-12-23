'use strict';

const assert = require('node:assert/strict');
const test = require('node:test');
const {assertE2ERunners, expected} = require('./check-e2e-target.cjs');

test('accepts all six browser entry points exactly once', () => {
  assert.doesNotThrow(() => assertE2ERunners(expected.map((file) => `node ${file}`).join('\n')));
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
