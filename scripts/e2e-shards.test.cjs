'use strict';

const assert = require('node:assert/strict');
const {spawnSync} = require('node:child_process');
const {existsSync, readFileSync, readdirSync} = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const {playwrightPath} = require('./e2e-browser.cjs');
const {chosen, testsOf} = require('./e2e-run.cjs');
const shards = require('./e2e-shards.cjs');

const root = path.resolve(__dirname, '..');
const files = readdirSync(__dirname).filter((file) => /^(e2e|logs)-.*\.cjs$/.test(file));
const sources = new Map(
  files
    .filter((file) => !file.endsWith('.test.cjs'))
    .map((file) => [file, readFileSync(path.join(__dirname, file), 'utf8')]),
);

test('every browser test is in one shard, and only there', () => {
  const parts = [...sources.keys()].flatMap((file) => /^e2e-logs-(.+)\.cjs$/.exec(file)?.[1] ?? []);
  assert.deepEqual(shards.flatMap(({logs}) => logs).sort(), parts.sort());
  // A script that starts the browser is a test of its own.
  const runners = ['e2e-browser.cjs', 'e2e-run.cjs', 'e2e-logs.cjs'];
  const scripts = [...sources]
    .filter(([file, text]) => file.startsWith('e2e-') && text.includes('e2e-browser.cjs'))
    .map(([file]) => file)
    .filter((file) => !runners.includes(file))
    .map((file) => file.slice('e2e-'.length, -'.cjs'.length));
  assert.deepEqual(shards.flatMap((shard) => shard.scripts).sort(), scripts.sort());
});

test('a shard is one of the list, and no shard means all of them', () => {
  assert.deepEqual(chosen(''), shards.flatMap(testsOf));
  assert.deepEqual(chosen(`1/${shards.length}`), testsOf(shards[0]));
  assert.throws(() => chosen(`1/${shards.length + 1}`), /has \d+ shards/);
  for (const wrong of ['0/5', '6/5', '2', 'two/5'])
    assert.throws(() => chosen(wrong), /Write it as/);
});

test('make e2e and the CI matrix run the whole list', () => {
  const make = spawnSync('make', ['--no-print-directory', '-n', 'e2e', 'SHARD=2/5'], {
    cwd: root,
    encoding: 'utf8',
  });
  assert.equal(make.status, 0, make.stderr);
  assert.match(make.stdout, /heavy-lock\.sh -- \S*node scripts\/e2e-run\.cjs 2\/5$/m);
  const file = path.join(root, '.github', 'workflows', 'tests.yml');
  if (!existsSync(file)) return; // the development zip has no workflows
  const workflow = readFileSync(file, 'utf8');
  const numbers = shards.map((_, index) => index + 1).join(', ');
  assert.ok(workflow.includes(`shard: [${numbers}]`), `the matrix is not [${numbers}]`);
  assert.ok(workflow.includes(`make e2e SHARD=\${{ matrix.shard }}/${shards.length}`));
});

test('Playwright is found in one place, from any folder', () => {
  const own = [...sources]
    .filter(([file]) => file !== 'e2e-browser.cjs')
    .filter(([, text]) => /require\([^)]*playwright|chromium\.launch/i.test(text))
    .map(([file]) => file);
  assert.deepEqual(own, [], 'these start the browser without launch() of e2e-browser.cjs');
  const missing = path.join(root, 'no-such-folder');
  assert.throws(() => playwrightPath({}, missing), /no playwright-core\. Run make chromium/);
  assert.throws(
    () => playwrightPath({NIGHTAGENT_PLAYWRIGHT: missing}),
    /NIGHTAGENT_PLAYWRIGHT is .*no-such-folder/,
  );
});

test('every time limit goes through limit() of e2e-time.cjs', () => {
  const bare = /setDefaultTimeout\(\d|\btimeout: ('\d|\d{3})|Date\.now\(\) \+ \d{4}|\btimeout = \d/;
  const found = [...sources]
    .filter(([file]) => file !== 'logs-chat-check.cjs') // asks a real model, by hand
    .flatMap(([file, text]) =>
      text.split('\n').flatMap((line, at) => (bare.test(line) ? `${file}:${at + 1}` : [])),
    );
  assert.deepEqual(found, []);
});
