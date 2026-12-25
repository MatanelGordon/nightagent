'use strict';

const {spawn} = require('node:child_process');
const {cp, mkdir, mkdtemp, rm, writeFile} = require('node:fs/promises');
const {tmpdir} = require('node:os');
const path = require('node:path');
const {endsWithin, limit, limitSetting} = require('./e2e-time.cjs');

const root = path.resolve(__dirname, '..');
const sleep = (milliseconds) => new Promise((resolve) => setTimeout(resolve, milliseconds));

async function healthy(child, endpoint, output) {
  const end = Date.now() + limit(10000);
  while (Date.now() < end) {
    if (child.exitCode !== null) throw new Error(output());
    try {
      if ((await fetch(endpoint)).ok) return;
    } catch {
      // The service may not have opened its port yet.
    }
    await sleep(100);
  }
  throw new Error('Service unavailable at ' + endpoint + '\n' + output());
}

async function stop(child) {
  if (!child || child.exitCode !== null) return;
  child.kill('SIGTERM');
  await endsWithin(new Promise((resolve) => child.once('exit', resolve)), limit(3000));
  if (child.exitCode === null) child.kill('SIGKILL');
}

// UTC also makes the next day unambiguous when the start crosses midnight.
function dailySchedule(now = new Date()) {
  const hour = String((now.getUTCHours() + 12) % 24).padStart(2, '0');
  return {
    days: ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday'],
    start: hour + ':30',
    stop_after: '',
    timezone: 'UTC',
  };
}

async function withService(browser, {basePath, port, schedule, viewport}, run) {
  const temp = await mkdtemp(path.join(tmpdir(), 'nightagent-schedule-e2e-'));
  const host = 'http://127.0.0.1:' + port;
  const app = host + (basePath ? basePath + '/' : '/');
  const api = host + basePath + '/api';
  let child;
  let context;
  let output = '';
  try {
    await mkdir(path.join(temp, 'share', 'inbox'), {recursive: true});
    await cp(path.join(root, 'templates'), path.join(temp, 'templates'), {recursive: true});
    const config = path.join(temp, 'nightagent.yaml');
    await writeFile(
      config,
      JSON.stringify({
        schedule,
        folders: {schedule_by_name: false},
        harness: {
          command: [path.join(root, 'build', 'fake-claude'), '-p', '{prompt}'],
          timeout: limitSetting(8),
        },
        server: {bind: '127.0.0.1', port, base_path: basePath},
      }),
    );
    child = spawn(path.join(root, 'build', 'nightagent'), ['-config', config, 'serve'], {
      cwd: root,
      env: {...process.env, FAKE_CLAUDE_STATE: temp},
      stdio: ['ignore', 'pipe', 'pipe'],
    });
    child.stdout.on('data', (chunk) => {
      output += chunk;
    });
    child.stderr.on('data', (chunk) => {
      output += chunk;
    });
    child.on('error', (error) => {
      output += error.message;
    });
    await healthy(child, host + '/healthz', () => output);

    context = await browser.newContext({locale: 'en-US', viewport});
    context.setDefaultTimeout(limit(18000));
    await run({context, host, app, api});
  } finally {
    if (context) await context.close();
    await stop(child);
    await rm(temp, {recursive: true, force: true});
  }
}

module.exports = {dailySchedule, withService};
