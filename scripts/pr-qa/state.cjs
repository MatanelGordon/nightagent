'use strict';

// Where the QA pass keeps its state (docs/PR-QA.md), shared by browse.cjs, keeper.cjs and report.cjs.
// All of it is build output under build/pr-qa, which git ignores.

const {readFileSync, renameSync, writeFileSync} = require('node:fs');
const path = require('node:path');

const ROOT = path.resolve(__dirname, '..', '..');
const STATE = path.join(ROOT, 'build', 'pr-qa');
// The pull request's files, which the agent reads: this checkout, or in CI a copy of the head that
// nothing runs (see pr-qa-report.yml).
const SOURCE = path.resolve(process.env.PR_QA_SOURCE || ROOT);
const FILES = {
  // The keeper's WebSocket endpoint and process id, written by "browse.cjs start".
  browser: path.join(STATE, 'browser.json'),
  // The app's address and login, written by serve.sh.
  server: path.join(STATE, 'server.json'),
  // What the keeper saw on the pages, one JSON object per line.
  events: path.join(STATE, 'events.jsonl'),
  log: path.join(STATE, 'browser.log'),
  shots: path.join(STATE, 'shots'),
};
// Chrome is downloaded next to the build output, not into the home folder.
const CHROME_CACHE = path.join(ROOT, 'build', 'pr-qa-chrome');

// readJson returns the parsed file, or null when it does not exist.
function readJson(file) {
  try {
    return JSON.parse(readFileSync(file, 'utf8'));
  } catch (error) {
    if (error.code === 'ENOENT') return null;
    throw new Error('Cannot read ' + path.relative(ROOT, file) + ': ' + error.message);
  }
}

// writeJson replaces the file at once, so a reader never sees half of it.
function writeJson(file, value) {
  const temporary = file + '.' + process.pid + '.tmp';
  writeFileSync(temporary, JSON.stringify(value, null, 2) + '\n', {mode: 0o600});
  renameSync(temporary, file);
}

module.exports = {CHROME_CACHE, FILES, ROOT, SOURCE, STATE, readJson, writeJson};
