'use strict';

// Runs the browser tests of scripts/e2e-shards.cjs, all of them or one shard:
//   node scripts/e2e-run.cjs         every shard in turn (make e2e)
//   node scripts/e2e-run.cjs 2/5     the second of five (make e2e SHARD=2/5)
// A test that fails does not stop the others. The end lists every result, and the
// exit status is 1 when one failed. A failed test leaves pictures and texts of its
// open pages in build/e2e-failures/<test>, or in NIGHTAGENT_E2E_FAILURES.

const {spawn} = require('node:child_process');
const {appendFileSync, rmSync} = require('node:fs');
const path = require('node:path');
const {endsWithin, limit} = require('./e2e-time.cjs');
const {playwrightPath} = require('./e2e-browser.cjs');
const shards = require('./e2e-shards.cjs');

const root = path.resolve(__dirname, '..');
const failures = path.resolve(
  process.env.NIGHTAGENT_E2E_FAILURES || path.join(root, 'build', 'e2e-failures'),
);
// A test that hangs is stopped, so the tests after it still run.
const TEST_MS = limit(240000);

// The tests of a shard: a name, and the command line for node.
function testsOf({scripts, logs}) {
  const tests = scripts.map((name) => ({name, args: [`e2e-${name}.cjs`]}));
  if (logs.length) tests.push({name: `logs ${logs.join(' ')}`, args: ['e2e-logs.cjs', ...logs]});
  return tests;
}

// The tests for "2/5", or all of them without a shard.
function chosen(shard, list = shards) {
  if (!shard) return list.flatMap(testsOf);
  const [, number, of] = /^(\d+)\/(\d+)$/.exec(shard) || [];
  if (!number || Number(number) < 1 || Number(number) > Number(of)) {
    throw new Error(`SHARD is ${shard}. Write it as 1/${list.length}.`);
  }
  if (Number(of) !== list.length) {
    throw new Error(
      `SHARD is ${shard}, but scripts/e2e-shards.cjs has ${list.length} shards. ` +
        'Change the matrix in .github/workflows/tests.yml with the list.',
    );
  }
  return testsOf(list[number - 1]);
}

let running;

// A test starts services and a browser, so it gets a process group of its own.
function kill(signal) {
  try {
    if (running) process.kill(-running.pid, signal);
  } catch (error) {
    if (error.code !== 'ESRCH') throw error;
  }
}

async function run(test) {
  const folder = path.join(failures, test.name.replaceAll(' ', '-'));
  rmSync(folder, {recursive: true, force: true});
  console.log(`\n=== ${test.name}`);
  const began = Date.now();
  running = spawn(process.execPath, [path.join(__dirname, test.args[0]), ...test.args.slice(1)], {
    cwd: root,
    env: {...process.env, NIGHTAGENT_E2E_FAILURES: folder},
    stdio: 'inherit',
    detached: true,
  });
  let status = null;
  const ended = new Promise((resolve) => {
    running.once('error', (error) => resolve(console.error(error.message)));
    running.once('exit', (code) => resolve((status = code)));
  });
  if (!(await endsWithin(ended, TEST_MS))) {
    console.error(`${test.name} did not end within ${TEST_MS / 1000} seconds, so it was stopped.`);
    kill('SIGKILL');
    await ended;
  }
  const passed = status === 0;
  // The pages that a test which passed left open are no failures.
  if (passed) rmSync(folder, {recursive: true, force: true});
  const seconds = (Date.now() - began) / 1000;
  console.log(`=== ${passed ? 'PASS' : 'FAIL'} ${test.name} (${seconds.toFixed(1)} s)`);
  return {name: test.name, passed, seconds};
}

function report(results, shard) {
  const title = shard ? `Browser tests, shard ${shard}` : 'Browser tests';
  const verdict = ({passed}) => (passed ? 'PASS' : 'FAIL');
  console.log(`\n${title}`);
  for (const result of results) {
    console.log(`${verdict(result)} ${result.seconds.toFixed(1).padStart(6)} s  ${result.name}`);
  }
  if (!process.env.GITHUB_STEP_SUMMARY) return;
  const rows = results.map(
    (result) => `| ${result.name} | ${verdict(result)} | ${result.seconds.toFixed(1)} |`,
  );
  appendFileSync(
    process.env.GITHUB_STEP_SUMMARY,
    [`## ${title}`, '', '| Test | Result | Seconds |', '| --- | --- | ---: |', ...rows, ''].join(
      '\n',
    ),
  );
}

async function main() {
  const shard = process.argv[2] || '';
  const tests = chosen(shard);
  playwrightPath(); // says what to do when Playwright is missing, before the first test
  for (const signal of ['SIGINT', 'SIGTERM']) {
    process.once(signal, () => {
      kill('SIGTERM');
      process.exit(1);
    });
  }
  const results = [];
  for (const test of tests) results.push(await run(test));
  report(results, shard);
  const failed = results.filter(({passed}) => !passed);
  if (!failed.length) return;
  console.error(`${failed.length} of ${results.length} browser tests failed: see ${failures}`);
  process.exitCode = 1;
}

if (require.main === module) {
  main().catch((error) => {
    console.error(error.message);
    process.exitCode = 1;
  });
}

module.exports = {chosen, testsOf};
