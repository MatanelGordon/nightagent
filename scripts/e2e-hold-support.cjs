'use strict';

const {access, watch, writeFile} = require('node:fs/promises');
const path = require('node:path');
const {limit} = require('./e2e-time.cjs');

const root = path.resolve(__dirname, '..');

// The harness command of a configuration whose prompts can say [HOLD:name]. The service needs
// FAKE_CLAUDE_STATE: the folder of the markers.
const holdCommand = [
  process.execPath,
  path.join(__dirname, 'e2e-hold-harness.cjs'),
  path.join(root, 'build', 'fake-claude'),
  '-p',
  '{prompt}',
];

async function waitForFile(filename, timeout) {
  try {
    await access(filename);
    return;
  } catch {
    // The file may not exist before the watcher starts.
  }
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), timeout);
  try {
    const events = watch(path.dirname(filename), {signal: controller.signal});
    try {
      await access(filename);
      return;
    } catch {
      // The file may still not exist after the watcher starts.
    }
    for await (const event of events) {
      if (String(event.filename) !== path.basename(filename)) continue;
      try {
        await access(filename);
        return;
      } catch {
        // A matching watch event can arrive before the file is visible.
      }
    }
  } catch (error) {
    if (controller.signal.aborted)
      throw new Error('Timed out waiting for ' + path.basename(filename), {cause: error});
    throw error;
  } finally {
    clearTimeout(timer);
    controller.abort();
  }
}

// held answers when the step with [HOLD:name] has started; release lets it go on.
const held = (state, name, timeout = limit(18000)) =>
  waitForFile(path.join(state, name + '.held'), timeout);
const release = (state, name) => writeFile(path.join(state, name + '.release'), '');

module.exports = {holdCommand, held, release};
