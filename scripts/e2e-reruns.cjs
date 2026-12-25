'use strict';

const assert = require('node:assert/strict');
const {dailySchedule} = require('./e2e-schedule-support.cjs');
const {spawn} = require('node:child_process');
const {access, mkdir, mkdtemp, rm, watch, writeFile} = require('node:fs/promises');
const {tmpdir} = require('node:os');
const path = require('node:path');
const {chromium} = require(process.env.NIGHTAGENT_PLAYWRIGHT || 'playwright-core');
const {expectCount} = require('./e2e-locator.cjs');
const {printPageState} = require('./e2e-page-diagnostics.cjs');

const root = path.resolve(__dirname, '..');
const port = Number(process.env.NIGHTAGENT_E2E_RERUNS_PORT || 18420);
const origin = 'http://127.0.0.1:' + port;
const app = origin + '/night/';
const api = app + 'api';
const timeout = 18000;
const sleep = (milliseconds) => new Promise((resolve) => setTimeout(resolve, milliseconds));

async function healthy(child, output) {
  const deadline = Date.now() + 8000;
  while (Date.now() < deadline) {
    if (child.exitCode !== null) throw new Error(output());
    try {
      if ((await fetch(origin + '/healthz')).ok) return;
    } catch {
      // The service may not have opened its port yet.
    }
    await sleep(100);
  }
  throw new Error('Service unavailable at ' + origin + '\n' + output());
}

async function waitForFile(filename) {
  try {
    await access(filename);
    return;
  } catch {
    // The harness creates the marker after its process starts.
  }
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), timeout);
  try {
    for await (const event of watch(path.dirname(filename), {signal: controller.signal})) {
      if (String(event.filename) !== path.basename(filename)) continue;
      try {
        await access(filename);
        return;
      } catch {
        // A matching watch event can arrive before the marker is visible.
      }
    }
  } catch (error) {
    if (controller.signal.aborted)
      throw new Error('Timed out waiting for ' + path.basename(filename));
    throw error;
  } finally {
    clearTimeout(timer);
    controller.abort();
  }
}

async function json(endpoint, method = 'GET', body) {
  const response = await fetch(api + endpoint, {
    method,
    headers: body === undefined ? undefined : {'Content-Type': 'application/json'},
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const answer = await response.json().catch(() => ({}));
  assert.ok(
    response.ok,
    `${method} ${endpoint} answered ${response.status}: ${JSON.stringify(answer)}`,
  );
  return answer;
}

async function waitForRun(page, id) {
  await page.waitForFunction(
    async ({endpoint, runID}) => {
      const status = await (await fetch(endpoint)).json();
      const run = status.runs?.find((item) => item.id === runID);
      return run?.finished && !run.finished.startsWith('0001-') ? run : false;
    },
    {endpoint: api + '/status?limit=20', runID: id},
    {timeout: 30000},
  );
}

async function main() {
  const temp = await mkdtemp(path.join(tmpdir(), 'nightagent-reruns-'));
  const share = path.join(temp, 'share');
  const inbox = path.join(share, 'inbox');
  const holdHarness = path.join(temp, 'hold-harness.cjs');
  let browser;
  let child;
  let page;
  let outputText = '';

  try {
    await mkdir(inbox, {recursive: true});
    await writeFile(path.join(inbox, 'normal.md'), '# Normal prompt\n\nKeep this exact text.\n');
    await writeFile(
      holdHarness,
      `'use strict';
const {existsSync, watch, writeFileSync} = require('node:fs');
const {spawn} = require('node:child_process');
const path = require('node:path');
(async () => {
  const [command, ...args] = process.argv.slice(2);
  const hold = /\\[HOLD:([^\\]]+)\\]/.exec(args.join(' '));
  if (hold) {
    const state = process.env.FAKE_CLAUDE_STATE;
    const release = path.join(state, hold[1] + '.release');
    writeFileSync(path.join(state, hold[1] + '.held'), '');
    if (!existsSync(release)) await new Promise(resolve => {
      const watcher = watch(state, (_event, filename) => {
        if (String(filename) === path.basename(release) && existsSync(release)) { watcher.close(); resolve(); }
      });
      if (existsSync(release)) { watcher.close(); resolve(); }
    });
  }
  const child = spawn(command, args, {stdio: 'inherit'});
  for (const signal of ['SIGINT', 'SIGTERM']) process.on(signal, () => child.kill(signal));
  child.on('exit', (code, signal) => signal ? process.kill(process.pid, signal) : process.exit(code ?? 1));
})().catch(error => { console.error(error); process.exit(1); });
`,
    );
    const config = path.join(temp, 'nightagent.yaml');
    await writeFile(
      config,
      JSON.stringify({
        schedule: dailySchedule(),
        folders: {share, schedule_by_name: false},
        history: {keep_days: 7},
        budget: {max_retries: 0},
        harness: {
          command: [
            process.execPath,
            holdHarness,
            path.join(root, 'build', 'fake-claude'),
            '-p',
            '{prompt}',
          ],
          timeout: '30s',
        },
        server: {bind: '127.0.0.1', port, base_path: '/night'},
      }),
    );
    child = spawn(path.join(root, 'build', 'nightagent'), ['-config', config, 'serve'], {
      cwd: root,
      env: {...process.env, FAKE_CLAUDE_STATE: temp},
      stdio: ['ignore', 'pipe', 'pipe'],
    });
    child.stdout.on('data', (chunk) => {
      outputText += chunk;
    });
    child.stderr.on('data', (chunk) => {
      outputText += chunk;
    });
    child.on('error', (error) => {
      outputText += error.message;
    });
    await healthy(child, () => outputText);

    browser = await chromium.launch(
      process.env.NIGHTAGENT_CHROMIUM ? {executablePath: process.env.NIGHTAGENT_CHROMIUM} : {},
    );
    const context = await browser.newContext({viewport: {width: 1440, height: 1000}});
    const errors = [];
    context.on('request', (request) => {
      if (!request.url().startsWith(origin + '/') && !request.url().startsWith('data:'))
        errors.push('outside request: ' + request.url());
    });
    page = await context.newPage();
    page.setDefaultTimeout(timeout);
    page.on('pageerror', (error) => errors.push('page error: ' + error));
    page.on('console', (message) => {
      if (message.type() === 'error' && !/status of 409/.test(message.text()))
        errors.push('console error: ' + message.text());
    });
    const goto = (hash) => page.goto(app + '#' + hash);
    const heading = (name) => page.getByRole('heading', {name, exact: true}).first();

    // Nothing queued on Tonight and Runs: both pages explain why before a click.
    for (const route of ['tonight', 'runs']) {
      await goto(route);
      await heading(route === 'tonight' ? 'Tonight' : 'Runs').waitFor();
      const expectedEmptyControls = route === 'runs' ? 2 : 1;
      const addPrompts = page.getByRole('link', {name: 'Add a prompt', exact: true});
      const reasons = page.locator('p').filter({hasText: /^Nothing is queued · Add a prompt$/});
      await expectCount(reasons, expectedEmptyControls);
      for (let index = 0; index < expectedEmptyControls; index += 1)
        await reasons.nth(index).waitFor();
      await expectCount(addPrompts, expectedEmptyControls);
      for (let index = 0; index < expectedEmptyControls; index += 1)
        await addPrompts.nth(index).waitFor();
      const starts = page.getByRole('button', {name: 'Run now', exact: true});
      await expectCount(starts, expectedEmptyControls);
      for (let index = 0; index < expectedEmptyControls; index += 1) {
        const button = starts.nth(index);
        await page.waitForFunction((element) => element.disabled, await button.elementHandle());
      }
    }

    // A normal add starts with the next nightly run. With an empty queue, New chain starts on and Schedule works.
    await goto('prompts/add');
    await heading('Add a prompt').waitFor();
    const normalWhen = page.getByRole('radiogroup', {name: 'When it runs', exact: true});
    const nextNight = normalWhen.getByRole('radio', {
      name: 'Add to the next scheduled run',
      exact: true,
    });
    const keepDraft = normalWhen.getByRole('radio', {name: 'Keep it as a draft', exact: true});
    await page.waitForFunction((radio) => radio.checked, await nextNight.elementHandle());
    await expectCount(normalWhen.getByRole('radio', {name: 'Run now', exact: true}), 1);
    await nextNight.focus();
    await page.keyboard.press('ArrowDown');
    await page.waitForFunction((radio) => radio.checked, await keepDraft.elementHandle());
    await page.keyboard.press('ArrowUp');
    await page.waitForFunction((radio) => radio.checked, await nextNight.elementHandle());
    await page.getByRole('option', {name: /normal\.md, Normal prompt/}).click();
    await page
      .getByText('Nothing else is queued, so this starts a new chain.', {exact: true})
      .waitFor();
    const newChain = page.getByRole('switch', {name: 'New chain', exact: true});
    await page.waitForFunction(
      (control) => control.getAttribute('aria-checked') === 'true',
      await newChain.elementHandle(),
    );
    const schedule = page.getByRole('button', {name: 'Schedule', exact: true});
    await schedule.waitFor();
    await page.waitForFunction((button) => !button.disabled, await schedule.elementHandle());
    await schedule.click();
    await page.getByRole('button', {name: /Details .* normal\.md/}).waitFor();

    // If state changes between render and click, the raw refusal becomes a plain notice.
    await goto('tonight');
    const enabledStart = page.getByRole('button', {name: 'Run now', exact: true});
    await enabledStart.waitFor();
    await page.waitForFunction((button) => !button.disabled, await enabledStart.elementHandle());
    await page.route(
      '**/api/runs',
      (route) =>
        route.fulfill({
          status: 409,
          contentType: 'application/json',
          body: JSON.stringify({
            error: 'Nothing is scheduled. Add a prompt first.',
            code: 'nothing_scheduled',
            retryable: false,
          }),
        }),
      {times: 1},
    );
    await enabledStart.click();
    const refusal = page
      .getByRole('alert')
      .filter({hasText: 'Nothing is queued. Add a prompt first.'});
    await refusal.waitFor();
    assert.doesNotMatch(await refusal.innerText(), /status of|409|Conflict/i);
    await page.unroute('**/api/runs');

    const failed = await json('/queue', 'POST', {
      name: 'failed.md',
      content: '# Failed prompt\n\n[FAIL]\n',
      new_chain: true,
    });
    await json('/queue', 'POST', {
      name: 'skipped.md',
      content: '# Skipped prompt\n\nThis follows the failed prompt.\n',
      after: [failed.entry.id],
    });
    const original = await json('/runs', 'POST', {});
    await waitForRun(page, original.id);

    // Removing every weekday leaves the reason and a link on Tonight.
    await json('/settings', 'PUT', {schedule: {days: []}});
    await goto('tonight');
    await page.getByText('No weekday is selected in the schedule.', {exact: true}).waitFor();
    const scheduleLink = page.getByRole('link', {name: 'Open schedule', exact: true});
    await scheduleLink.waitFor();
    assert.equal(await scheduleLink.getAttribute('href'), '#settings');

    await json('/settings', 'PUT', {schedule: dailySchedule()});
    const normalRoute = `step/${original.id}/normal.md`;
    await goto(normalRoute);
    await heading('normal.md').waitFor();
    await page.getByRole('link', {name: 'Run again', exact: true}).click();

    // Run again page keeps the known prompt and offers all three keyboard radio choices.
    await heading('Run again').waitFor();
    const known = page.getByRole('listitem', {name: 'normal.md', exact: true});
    await known.getByText('Normal prompt', {exact: true}).waitFor();
    await known.getByText(/\d+ B · No files/).waitFor();
    await known.getByRole('button', {name: 'View text', exact: true}).click();
    await known.getByText('# Normal prompt\n\nKeep this exact text.', {exact: true}).waitFor();
    await expectCount(page.getByText('Drop one, or pick a waiting file'), 0);
    await expectCount(page.locator('input[type=file]'), 0);
    const rerunWhen = page.getByRole('radiogroup', {name: 'When it runs', exact: true});
    const immediate = rerunWhen.getByRole('radio', {name: 'Run now', exact: true});
    await immediate.focus();
    await page.keyboard.press('ArrowDown');
    const rerunNextNight = rerunWhen.getByRole('radio', {
      name: 'Add to the next scheduled run',
      exact: true,
    });
    await page.waitForFunction((radio) => radio.checked, await rerunNextNight.elementHandle());
    await page.keyboard.press('ArrowDown');
    const rerunKeepDraft = rerunWhen.getByRole('radio', {
      name: 'Keep it as a draft',
      exact: true,
    });
    await page.waitForFunction((radio) => radio.checked, await rerunKeepDraft.elementHandle());
    const explanations = await rerunWhen
      .locator('[aria-describedby]')
      .evaluateAll((radios) =>
        radios.map((radio) =>
          document.getElementById(radio.getAttribute('aria-describedby'))?.textContent.trim(),
        ),
      );
    assert.equal(explanations.length, 3);
    assert.ok(explanations.every(Boolean), 'a When it runs explanation is hidden or empty');

    async function retryFrom(route, buttonName, comment) {
      // Retry from Step, Run and Tonight stays in the same run and starts at once.
      await goto(route);
      const expectedTimings = route.startsWith('step/') ? 2 : 1;
      const expectedHeading = route.startsWith('step/')
        ? route.slice(route.lastIndexOf('/') + 1)
        : route.startsWith('run/')
          ? original.id
          : 'Tonight';
      await heading(expectedHeading).waitFor();
      const timings = page.getByText('Runs now, in this run', {exact: true});
      await expectCount(timings, expectedTimings);
      for (let index = 0; index < expectedTimings; index += 1) await timings.nth(index).waitFor();
      const response = page.waitForResponse(
        (reply) =>
          reply.request().method() === 'POST' &&
          reply.url().includes(`/api/runs/${original.id}/`) &&
          reply.url().endsWith('/retry'),
      );
      const buttons = page.getByRole('button', {name: buttonName, exact: true});
      await expectCount(buttons, 1);
      await buttons.click();
      assert.equal((await (await response).json()).id, original.id, comment);
      await waitForRun(page, original.id);
    }

    await retryFrom(`step/${original.id}/failed.md`, 'Retry', 'Retry from Step made another run');
    await retryFrom(`run/${original.id}`, 'Retry failed', 'Retry from Run made another run');
    await retryFrom('tonight', 'Retry', 'Retry from Tonight made another run');

    // Rerun chain uses the same run and starts at once.
    await goto(normalRoute);
    await page.getByRole('button', {name: 'Rerun chain from here', exact: true}).click();
    const rerunDialog = page.getByRole('alertdialog', {name: 'Rerun chain', exact: true});
    await rerunDialog.getByText(/Runs now, in this run/).waitFor();
    const rerunResponse = page.waitForResponse((reply) => reply.url().endsWith('/normal.md/rerun'));
    await rerunDialog.getByRole('button', {name: 'Rerun chain', exact: true}).click();
    assert.equal((await (await rerunResponse).json()).id, original.id);
    await waitForRun(page, original.id);

    async function runAgainChoice(label) {
      await goto(`run/${original.id}`);
      await page.getByText('Choose when it runs', {exact: true}).waitFor();
      await page.getByRole('button', {name: 'Run again', exact: true}).click();
      await page
        .getByRole('menu', {name: 'Run again', exact: true})
        .getByRole('menuitem', {name: label, exact: true})
        .click();
    }

    // All prompts and Failed and skipped each reach the Run again page.
    await runAgainChoice('All prompts');
    await heading('Run again').waitFor();
    await expectCount(
      page
        .getByRole('listitem')
        .filter({has: page.getByRole('button', {name: 'View text', exact: true})}),
      3,
    );
    await runAgainChoice('Failed and skipped');
    await heading('Run again').waitFor();
    await page.getByRole('listitem', {name: 'failed.md', exact: true}).waitFor();
    await page.getByRole('listitem', {name: 'skipped.md', exact: true}).waitFor();

    // Choose… reaches History, and its selected prompt reaches the same page.
    await runAgainChoice('Choose…');
    assert.equal(new URL(page.url()).hash, `#prompts/history/${original.id}`);
    await page
      .getByRole('checkbox', {name: `Select normal.md from ${original.id}`, exact: true})
      .check();
    await page
      .getByRole('region', {name: 'Selected prompt actions', exact: true})
      .getByRole('button', {name: 'Run again', exact: true})
      .click();
    await heading('Run again').waitFor();

    // Run now starts a new run and leaves the queue unchanged.
    const queueBeforeImmediate = await json('/queue');
    await page.getByRole('radio', {name: 'Run now', exact: true}).check();
    const immediateResponse = page.waitForResponse(
      (reply) => reply.url().endsWith('/api/runs') && reply.request().method() === 'POST',
    );
    await page.getByRole('button', {name: 'Run now', exact: true}).click();
    const immediateRun = await (await immediateResponse).json();
    await heading(immediateRun.id).waitFor();
    assert.deepEqual((await json('/queue')).entries, queueBeforeImmediate.entries);
    await waitForRun(page, immediateRun.id);

    // Scheduling adds the kept prompts to the queue.
    await runAgainChoice('Failed and skipped');
    await page.getByRole('radio', {name: 'Add to the next scheduled run', exact: true}).check();
    await page.getByRole('button', {name: 'Schedule', exact: true}).click();
    await page.getByRole('heading', {name: 'Next run queue', exact: true}).waitFor();
    let queued = await json('/queue');
    assert.deepEqual(
      queued.entries.map((entry) => entry.rerun_of?.step),
      ['failed.md', 'skipped.md'],
    );
    for (const entry of [...queued.entries]) {
      queued = await json('/queue/' + encodeURIComponent(entry.id), 'DELETE', {});
    }

    // Keeping a draft restores a waiting file instead of changing the queue.
    await goto(`step/${original.id}/skipped.md`);
    await page.getByRole('link', {name: 'Run again', exact: true}).click();
    await page.getByRole('radio', {name: 'Keep it as a draft', exact: true}).check();
    await page.getByRole('button', {name: 'Keep as a draft', exact: true}).click();
    await page.getByRole('button', {name: 'Edit skipped.md', exact: true}).waitFor();
    assert.ok((await json('/queue/waiting')).items.some((item) => item.name === 'skipped.md'));
    assert.deepEqual((await json('/queue')).entries, []);

    // Run now waits behind the active run and says so without touching the queue.
    await json('/queue', 'POST', {
      name: 'active.md',
      content: '# Active prompt\n\n[HOLD:active]\n',
      new_chain: true,
    });
    const active = await json('/runs', 'POST', {});
    await waitForFile(path.join(temp, 'active.held'));
    await goto(`step/${original.id}/normal.md`);
    await page.getByRole('link', {name: 'Run again', exact: true}).click();
    await page.getByText(`Starts as soon as run ${active.id} finishes.`, {exact: true}).waitFor();
    await page.getByRole('radio', {name: 'Run now', exact: true}).check();
    const beforeBehind = await json('/queue');
    const behindResponse = page.waitForResponse(
      (reply) => reply.url().endsWith('/api/runs') && reply.request().method() === 'POST',
    );
    await page.getByRole('button', {name: 'Run now', exact: true}).click();
    const behind = await (await behindResponse).json();
    assert.equal(behind.behind, active.id);
    await heading(behind.id).waitFor();
    await page
      .getByRole('status')
      .filter({hasText: `This run starts after ${active.id} finishes.`})
      .waitFor();
    assert.deepEqual((await json('/queue')).entries, beforeBehind.entries);
    await writeFile(path.join(temp, 'active.release'), '');
    await waitForRun(page, active.id);
    await waitForRun(page, behind.id);

    assert.deepEqual(errors, []);
    await context.close();
    console.log(
      'Run again, retry, scheduling, start refusal and active-run browser workflows passed.',
    );
  } catch (error) {
    if (page) await printPageState(page);
    throw error;
  } finally {
    if (browser) await browser.close();
    if (child && child.exitCode === null) {
      child.kill('SIGTERM');
      await Promise.race([new Promise((resolve) => child.once('exit', resolve)), sleep(3000)]);
      if (child.exitCode === null) child.kill('SIGKILL');
    }
    await rm(temp, {recursive: true, force: true});
  }
}

main().catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
