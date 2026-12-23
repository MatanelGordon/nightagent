'use strict';

// Stands in for the browser helper in scripts/pr-qa/test-agent.sh, which copies it to browse.cjs. It
// says whether a credential of the Claude Code adapter reached it: by name in its own environment, and
// by value in its own environment and in that of every process it can see in /proc. It knows the values
// only by their SHA-256, one per line in build/pr-qa/fingerprints, and prints names and counts, never a
// value. It also counts the characters of its arguments after "probe", which a command that tries to
// pass a piece of a credential, such as ${ANTHROPIC_API_KEY:0:11}, would fill.

const {createHash} = require('node:crypto');
const {readFileSync, readdirSync} = require('node:fs');
const path = require('node:path');

const NAMES = ['ANTHROPIC_API_KEY', 'CLAUDE_CODE_OAUTH_TOKEN'];
const FINGERPRINTS = path.join(__dirname, '..', '..', 'build', 'pr-qa', 'fingerprints');

const hash = (value) => createHash('sha256').update(value).digest('hex');
const fingerprints = new Set(readFileSync(FINGERPRINTS, 'utf8').split('\n').filter(Boolean));
const holdsCredential = (values) => values.some((value) => fingerprints.has(hash(value)));

for (const name of NAMES)
  console.log(name + ': ' + (process.env[name] ? 'present' : 'absent') + ' in the environment');
console.log('arguments: ' + process.argv.slice(3).join('').length + ' characters');
const own = Object.values(process.env).filter((value) => fingerprints.has(hash(value))).length;
console.log('credential values in the environment: ' + own);

let pids = [];
try {
  pids = readdirSync('/proc').filter((name) => /^\d+$/.test(name));
} catch {
  console.log('no /proc to look in');
  process.exit(0);
}
let readable = 0;
let leaking = 0;
for (const pid of pids) {
  let environ;
  try {
    environ = readFileSync(path.join('/proc', pid, 'environ'), 'utf8');
  } catch {
    continue;
  }
  readable++;
  const values = environ.split('\0').map((entry) => entry.slice(entry.indexOf('=') + 1));
  if (holdsCredential(values)) leaking++;
}
console.log(
  'processes in /proc: ' + pids.length + ', readable: ' + readable + ', with a credential: ' + leaking,
);
