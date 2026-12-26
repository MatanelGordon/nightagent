'use strict';

// A harness for the browser scripts, in front of the real one: a prompt that contains [HOLD:name] writes
// name.held into FAKE_CLAUDE_STATE and starts only when name.release is there. So a script decides how long a
// step runs, without waiting for a clock. See e2e-hold-support.cjs.
const {existsSync, watch, writeFileSync} = require('node:fs');
const {spawn} = require('node:child_process');
const path = require('node:path');

(async () => {
  const [command, ...args] = process.argv.slice(2);
  const hold = /\[HOLD:([^\]]+)\]/.exec(args.join(' '));
  if (hold) {
    const state = process.env.FAKE_CLAUDE_STATE;
    const release = path.join(state, hold[1] + '.release');
    writeFileSync(path.join(state, hold[1] + '.held'), '');
    if (!existsSync(release))
      await new Promise((resolve) => {
        const watcher = watch(state, (_event, filename) => {
          if (String(filename) === path.basename(release) && existsSync(release)) {
            watcher.close();
            resolve();
          }
        });
        if (existsSync(release)) {
          watcher.close();
          resolve();
        }
      });
  }
  const child = spawn(command, args, {stdio: 'inherit'});
  for (const signal of ['SIGINT', 'SIGTERM']) process.on(signal, () => child.kill(signal));
  child.on('exit', (code, signal) =>
    signal ? process.kill(process.pid, signal) : process.exit(code ?? 1),
  );
})().catch((error) => {
  console.error(error);
  process.exit(1);
});
