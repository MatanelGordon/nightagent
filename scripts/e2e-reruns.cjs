'use strict';

const assert = require('node:assert/strict');
const {dailySchedule, opening} = require('./e2e-schedule-support.cjs');
const {held, holdCommand, release} = require('./e2e-hold-support.cjs');
const {spawn} = require('node:child_process');
const {mkdir, mkdtemp, rm, writeFile} = require('node:fs/promises');
const {tmpdir} = require('node:os');
const path = require('node:path');
const {launch} = require('./e2e-browser.cjs');
const {expectCount, until} = require('./e2e-locator.cjs');
const {printPageState} = require('./e2e-page-diagnostics.cjs');
const {moreAction} = require('./e2e-step-actions.cjs');
const {endsWithin, limit, limitSetting} = require('./e2e-time.cjs');

const root = path.resolve(__dirname, '..');
const port = Number(process.env.NIGHTAGENT_E2E_RERUNS_PORT || 18420);
const origin = 'http://127.0.0.1:' + port;
const app = origin + '/night/';
const api = app + 'api';
const timeout = limit(18000);
const sleep = (milliseconds) => new Promise((resolve) => setTimeout(resolve, milliseconds));

async function healthy(child, output) {
  const deadline = Date.now() + limit(8000);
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
  await until(
    'the run ' + id + ' to finish',
    () =>
      page.evaluate(
        async ({endpoint, runID}) => {
          const status = await (await fetch(endpoint)).json();
          const run = status.runs?.find((item) => item.id === runID);
          return run?.finished && !run.finished.startsWith('0001-') ? run : false;
        },
        {endpoint: api + '/status?limit=20', runID: id},
      ),
    limit(30000),
  );
}

async function main() {
  const temp = await mkdtemp(path.join(tmpdir(), 'nightagent-reruns-'));
  const share = path.join(temp, 'share');
  const inbox = path.join(share, 'inbox');
  let browser;
  let child;
  let page;
  let outputText = '';
  // One moment decides the working hours and what the pages say of them. They are closed during this script.
  const startedAt = new Date();
  const atTheOpening = `Starts ${opening(startedAt).text}, when working hours begin.`;

  try {
    await mkdir(inbox, {recursive: true});
    await writeFile(path.join(inbox, 'normal.md'), '# Normal prompt\n\nKeep this exact text.\n');
    const config = path.join(temp, 'nightagent.yaml');
    await writeFile(
      config,
      JSON.stringify({
        schedule: dailySchedule(startedAt),
        folders: {share, schedule_by_name: false},
        history: {keep_days: 7},
        budget: {max_retries: 0},
        harness: {
          command: holdCommand,
          timeout: limitSetting(30),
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

    browser = await launch();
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
    const goto = async (hash) => {
      const wasRerun = await page
        .getByRole('heading', {name: 'Run again', exact: true})
        .isVisible();
      await page.goto(app + '#' + hash);
      if (wasRerun)
        await page
          .getByRole('alertdialog', {name: 'Discard unsaved prompt changes?'})
          .getByRole('button', {name: 'Discard and leave'})
          .click();
    };
    const heading = (name) => page.getByRole('heading', {name, exact: true}).first();

    // An empty chain: Runs explains twice why nothing starts before a click, and Prompts says how a prompt gets there.
    await goto('runs');
    await heading('Runs').waitFor();
    const expectedEmptyControls = 2;
    const addPrompts = page.getByRole('link', {name: 'Add a prompt', exact: true});
    const reasons = page.locator('p').filter({hasText: /^The queue is empty · Add a prompt$/});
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
    // The old address of Tonight leads to Prompts, which opens on the chain.
    await goto('tonight');
    await heading('The queue is empty').waitFor();
    assert.equal(new URL(page.url()).hash, '#prompts');
    await page
      .getByText('Add a prompt. In working hours it starts by itself.', {exact: true})
      .waitFor();
    await expectCount(starts, 0);

    // A normal add waits for the working hours. Without a pick the prompt waits for nothing and Add to queue works.
    const whenItStarts = page.getByRole('status', {name: 'When it starts', exact: true});
    const runNowChoice = page.getByRole('radio', {name: 'Run now', exact: true});
    const draftChoice = page.getByRole('radio', {name: 'Save draft', exact: true});
    const addPrompt = page.getByRole('button', {name: 'Add to queue', exact: true});
    // Each of the two other choices says what it does.
    async function explained() {
      for (const choice of [runNowChoice, draftChoice]) {
        await choice.waitFor();
        const explanation = await choice.evaluate((element) =>
          document.getElementById(element.getAttribute('aria-describedby'))?.textContent.trim(),
        );
        assert.ok(explanation, 'a choice of When it runs has no explanation');
      }
    }
    await goto('prompts/add');
    await heading('Add a prompt').waitFor();
    await expectCount(page.getByRole('radio'), 2);
    await page.getByRole('button', {name: 'Drafts/Shares'}).click();
    await page.getByRole('option', {name: /normal\.md, Normal prompt/}).click();
    const dependency = page.getByRole('region', {name: 'What it waits for', exact: true});
    assert.ok((await dependency.boundingBox()).height <= 60);
    assert.equal(await dependency.locator('[data-flow-canvas]').count(), 0);
    await page
      .getByRole('status', {name: 'What it waits for', exact: true})
      .filter({hasText: 'Waits for nothing.'})
      .waitFor();
    await expectCount(page.getByRole('switch', {name: 'New chain', exact: true}), 0);
    await whenItStarts.filter({hasText: atTheOpening}).waitFor();
    await explained();
    await page.waitForFunction((button) => !button.disabled, await addPrompt.elementHandle());
    await addPrompt.click();
    await page.getByRole('button', {name: /Details .* normal\.md/}).waitFor();

    // If state changes between render and click, the raw refusal becomes a plain notice.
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
            error: 'The chain is empty. Add a prompt first.',
            code: 'nothing_scheduled',
            retryable: false,
          }),
        }),
      {times: 1},
    );
    await enabledStart.click();
    const refusal = page
      .getByRole('alert')
      .filter({hasText: 'The queue is empty. Add a prompt first.'});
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

    // Removing every weekday leaves the reason and a link on the chain.
    await json('/settings', 'PUT', {schedule: {days: []}});
    await goto('prompts');
    const noHours = page
      .getByRole('status')
      .filter({hasText: 'No weekday is chosen for the working hours.'});
    await noHours.waitFor();
    const settingsLink = noHours.getByRole('link', {name: 'Open settings', exact: true});
    assert.equal(await settingsLink.getAttribute('href'), '#settings');

    await json('/settings', 'PUT', {schedule: dailySchedule(startedAt)});
    const normalRoute = `step/${original.id}/normal.md`;
    await goto(normalRoute);
    await heading('normal.md').waitFor();
    await (await moreAction(page, 'Run again')).click();

    // Run again page keeps the known prompt, says when it starts and offers the two other choices.
    await heading('Run again').waitFor();
    const known = page.getByRole('listitem', {name: 'normal.md', exact: true});
    await known.getByText('Normal prompt', {exact: true}).waitFor();
    await known.getByText(/\d+ B · No files/).waitFor();
    await known.getByRole('button', {name: 'View text', exact: true}).click();
    await known.getByText('# Normal prompt\n\nKeep this exact text.', {exact: true}).waitFor();
    await expectCount(page.getByText('Drop one, or pick a waiting file'), 0);
    await expectCount(page.locator('input[type=file]'), 0);
    await whenItStarts.filter({hasText: atTheOpening}).waitFor();
    await explained();

    async function retryFrom(route, buttonName, comment) {
      // Retry from Step, Run and the chain stays in the same run and starts at once.
      await goto(route);
      // The step page says it in the tooltip of its button, the others in a line under theirs.
      const expectedTimings = route.startsWith('step/') ? 0 : 1;
      const expectedHeading = route.startsWith('step/')
        ? route.slice(route.lastIndexOf('/') + 1)
        : route.startsWith('run/')
          ? original.id
          : 'Prompts';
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
      if (!expectedTimings)
        assert.equal(await buttons.getAttribute('title'), 'Runs now, in this run', comment);
      await buttons.click();
      assert.equal((await (await response).json()).id, original.id, comment);
      await waitForRun(page, original.id);
    }

    await retryFrom(`step/${original.id}/failed.md`, 'Retry', 'Retry from Step made another run');
    await retryFrom(`run/${original.id}`, 'Retry failed', 'Retry from Run made another run');
    await retryFrom('prompts', 'Retry', 'Retry from the chain made another run');

    // Rerun chain uses the same run and starts at once.
    await goto(normalRoute);
    await (await moreAction(page, 'Rerun chain from here')).click();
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

    // Run now starts a new run and leaves the chain unchanged.
    const queueBeforeImmediate = await json('/queue');
    const immediateResponse = page.waitForResponse(
      (reply) => reply.url().endsWith('/api/runs') && reply.request().method() === 'POST',
    );
    await runNowChoice.check();
    await page.getByRole('button', {name: 'Run now', exact: true}).click();
    const immediateRun = await (await immediateResponse).json();
    await heading(immediateRun.id).waitFor();
    assert.deepEqual((await json('/queue')).entries, queueBeforeImmediate.entries);
    await waitForRun(page, immediateRun.id);

    // Add to queue adds the kept prompts to the chain, and says for both when they start.
    await runAgainChoice('Failed and skipped');
    await whenItStarts.filter({hasText: atTheOpening}).waitFor();
    await addPrompt.click();
    await page
      .getByRole('region', {name: 'Notices'})
      .getByText(`2 prompts were added. ${atTheOpening}`, {exact: true})
      .waitFor();
    await page.getByRole('button', {name: /Details .* failed\.md/}).waitFor();
    let queued = await json('/queue');
    assert.deepEqual(
      queued.entries.map((entry) => entry.rerun_of?.step),
      ['failed.md', 'skipped.md'],
    );
    for (const entry of [...queued.entries]) {
      queued = await json('/queue/' + encodeURIComponent(entry.id), 'DELETE', {});
    }

    // Keeping a draft restores a waiting file instead of changing the chain.
    await goto(`step/${original.id}/skipped.md`);
    await (await moreAction(page, 'Run again')).click();
    await page.waitForFunction((button) => !button.disabled, await draftChoice.elementHandle());
    await draftChoice.check();
    await page.getByRole('button', {name: 'Save draft', exact: true}).click();
    await page.getByRole('button', {name: 'Edit skipped.md', exact: true}).waitFor();
    assert.ok((await json('/queue/waiting')).items.some((item) => item.name === 'skipped.md'));
    assert.deepEqual((await json('/queue')).entries, []);

    // Run now waits behind the active run and says so without touching the chain.
    await json('/queue', 'POST', {
      name: 'active.md',
      content: '# Active prompt\n\n[HOLD:active]\n',
      new_chain: true,
    });
    const active = await json('/runs', 'POST', {});
    await held(temp, 'active', timeout);
    await goto(`step/${original.id}/normal.md`);
    await (await moreAction(page, 'Run again')).click();
    await page.getByText(`Starts as soon as run ${active.id} finishes.`, {exact: true}).waitFor();
    const beforeBehind = await json('/queue');
    const behindResponse = page.waitForResponse(
      (reply) => reply.url().endsWith('/api/runs') && reply.request().method() === 'POST',
    );
    await runNowChoice.check();
    await page.getByRole('button', {name: 'Run now', exact: true}).click();
    const behind = await (await behindResponse).json();
    assert.equal(behind.behind, active.id);
    await heading(behind.id).waitFor();
    await page
      .getByRole('status')
      .filter({hasText: `This run starts after ${active.id} finishes.`})
      .waitFor();
    assert.deepEqual((await json('/queue')).entries, beforeBehind.entries);
    await release(temp, 'active');
    await waitForRun(page, active.id);
    await waitForRun(page, behind.id);

    assert.deepEqual(errors, []);
    await context.close();
    console.log(
      'Run again, retry, adding to the chain, start refusal and active-run browser workflows passed.',
    );
  } catch (error) {
    if (page) await printPageState(page);
    throw error;
  } finally {
    if (browser) await browser.close();
    if (child && child.exitCode === null) {
      const exited = new Promise((resolve) => child.once('exit', resolve));
      child.kill('SIGTERM');
      if (!(await endsWithin(exited, limit(3000)))) child.kill('SIGKILL');
    }
    await rm(temp, {recursive: true, force: true});
  }
}

main().catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
