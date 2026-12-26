'use strict';

const {spawnSync} = require('node:child_process');
const path = require('node:path');

const expected = [
  'scripts/e2e-shell.cjs',
  'scripts/e2e-app-runs.cjs',
  'scripts/e2e-reruns.cjs',
  'scripts/e2e-notices.cjs',
  'scripts/e2e-app-prepare.cjs',
  'scripts/e2e-history.cjs',
  'scripts/e2e-schedule.cjs',
  'scripts/e2e-queue-rule.cjs',
  'scripts/e2e-chain.cjs',
  'scripts/e2e-logs.cjs',
  'scripts/e2e-sources.cjs',
];

function assertE2ERunners(output) {
  const lines = output.split(/\r?\n/);
  for (const file of expected) {
    const count = lines.filter((line) => line.trim().split(/\s+/).includes(file)).length;
    if (count !== 1) throw new Error(`${file}: expected once, found ${count} in make -n e2e`);
  }
}

function main() {
  const root = path.resolve(__dirname, '..');
  const result = spawnSync(
    process.env.NIGHTAGENT_MAKE || 'make',
    ['--no-print-directory', '-n', 'e2e'],
    {
      cwd: root,
      encoding: 'utf8',
    },
  );
  if (result.status !== 0)
    throw new Error(result.stderr || result.stdout || `make -n e2e exited ${result.status}`);
  assertE2ERunners(result.stdout);
  console.log(`make e2e contains all ${expected.length} browser entry points exactly once.`);
}

if (require.main === module) main();

module.exports = {assertE2ERunners, expected};
