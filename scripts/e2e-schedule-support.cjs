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

// Working hours of one hour that open about twelve hours from now, so a script works outside them: a prompt it
// adds waits. UTC also makes the next day unambiguous when the start crosses midnight.
function dailySchedule(now = new Date()) {
  const hour = (ahead) => String((now.getUTCHours() + ahead) % 24).padStart(2, '0');
  return {
    days: ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday'],
    start: hour(12) + ':30',
    stop_after: hour(13) + ':30',
    timezone: 'UTC',
  };
}

// opening says when working hours that start at start open next, as the pages write it: "Sun 27 Dec 06:30 UTC".
function opening(now = new Date(), start = dailySchedule(now).start) {
  const date = new Date(now.toISOString().slice(0, 10) + 'T' + start + ':00Z');
  if (date <= now) date.setUTCDate(date.getUTCDate() + 1);
  const part = (options) => date.toLocaleString('en-US', {timeZone: 'UTC', ...options});
  return {
    date,
    weekday: part({weekday: 'long'}),
    text: `${part({weekday: 'short'})} ${date.getUTCDate()} ${part({month: 'short'})} ${start} UTC`,
  };
}

// more: settings beside the ones here, merged into them section by section. run also gets state: the folder
// where the fake agent keeps its files.
async function withService(browser, {basePath, port, schedule, viewport, more = {}}, run) {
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
    const settings = {
      schedule,
      folders: {schedule_by_name: false},
      harness: {
        command: [path.join(root, 'build', 'fake-claude'), '-p', '{prompt}'],
        timeout: limitSetting(8),
      },
      server: {bind: '127.0.0.1', port, base_path: basePath},
    };
    for (const [section, values] of Object.entries(more))
      settings[section] = {...settings[section], ...values};
    await writeFile(config, JSON.stringify(settings));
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
    await run({context, host, app, api, state: temp});
  } finally {
    if (context) await context.close();
    await stop(child);
    await rm(temp, {recursive: true, force: true});
  }
}

module.exports = {dailySchedule, opening, withService};
