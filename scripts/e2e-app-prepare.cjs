'use strict';

const assert = require('node:assert/strict');
const {spawn} = require('node:child_process');
const {cp, mkdir, mkdtemp, readFile, rm, writeFile} = require('node:fs/promises');
const {homedir, tmpdir} = require('node:os');
const path = require('node:path');
const {launch} = require('./e2e-browser.cjs');
const {checkEditorFrame} = require('./e2e-editor-support.cjs');
const {expectCount} = require('./e2e-locator.cjs');
const {desktopSchedules, phoneSchedules} = require('./e2e-schedules.cjs');
const {inputsSchedules, inputsEditor, inputsSettings} = require('./e2e-inputs.cjs');
const {DOCUMENTATION_SCREENSHOT_STYLE} = require('./e2e-screenshot-support.cjs');
const {endsWithin, limit, limitSetting} = require('./e2e-time.cjs');

const root = path.resolve(__dirname, '..');
const port = process.env.NIGHTAGENT_E2E_PORT || '18080';
const modelPort = process.env.NIGHTAGENT_E2E_VLLM_PORT || '18991';
const url = 'http://127.0.0.1:' + port;
const screenshots = process.env.NIGHTAGENT_SCREENSHOTS || path.join(root, 'docs', 'screenshots');
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const MODEL_SETTING_KEYS = [
  'report.url',
  'report.model',
  'report.token',
  'report.context_window',
  'report.reserved_output',
  'report.reasoning_effort',
  'report.temperature',
  'report.request_timeout',
  'report.chars_per_token',
];

async function healthy(child, endpoint, output) {
  const end = Date.now() + limit(8000);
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

async function main() {
  const temp = await mkdtemp(path.join(tmpdir(), 'nightagent-e2e-'));
  const children = [];
  let browser;
  const boot = (bin, args, extra = {}) => {
    let text = '';
    const child = spawn(path.join(root, 'build', bin), args, {
      cwd: root,
      env: {...process.env, ...extra},
      stdio: ['ignore', 'pipe', 'pipe'],
    });
    child.stdout.on('data', (chunk) => {
      text += chunk;
    });
    child.stderr.on('data', (chunk) => {
      text += chunk;
    });
    child.on('error', (error) => {
      text += error.message;
    });
    children.push(child);
    return [child, () => text];
  };

  try {
    await mkdir(path.join(temp, 'share', 'inbox'), {recursive: true});
    await mkdir(screenshots, {recursive: true});
    await cp(path.join(root, 'templates'), path.join(temp, 'templates'), {recursive: true});
    const config = path.join(temp, 'nightagent.yaml');
    await writeFile(
      config,
      JSON.stringify({
        schedule: {days: [], start: '22:30', stop_after: '', timezone: 'UTC'},
        recurring: {enabled: true, scripts_enabled: true, scan_interval: '1s'},
        budget: {retry_minutes: 0.005, max_retries: 0, backoff: '100ms', exit_codes: null},
        harness: {
          command: [path.join(root, 'build', 'fake-claude'), '-p', '{prompt}'],
          timeout: limitSetting(8),
        },
        report: {url: 'http://127.0.0.1:' + modelPort, model: 'e2e-model', retry_interval: '250ms'},
        server: {bind: '127.0.0.1', port: Number(port), base_path: '/night'},
      }),
    );
    const inbox = path.join(temp, 'share', 'inbox');
    await writeFile(
      path.join(inbox, '1a-budget.md'),
      '---\nmodel: sonnet\nmax_retries: 2\ntimeout: 45m\nworkdir: /home/night/work\n---\n# Budget\n\nReview the **budget**.',
    );
    // The follow-up needs the budget step to succeed, so that step's failure skips it.
    await writeFile(
      path.join(inbox, '2a-follow-up.md'),
      '---\nrequires_success: true\n---\n[HTML] Run after the budget wait.',
    );
    await writeFile(path.join(inbox, '1b-review.md'), 'Run independently.');

    const [model, modelOutput] = boot('fake-vllm', ['-address', '127.0.0.1:' + modelPort]);
    const [agent, output] = boot('nightagent', ['-config', config, 'serve'], {
      FAKE_CLAUDE_STATE: temp,
    });
    await healthy(agent, url + '/healthz', output);
    browser = await launch();
    const context = await browser.newContext({
      locale: 'en-US',
      viewport: {width: 1440, height: 1000},
    });
    const errors = [];
    const external = [];
    context.on('request', (request) => {
      if (!request.url().startsWith(url + '/') && !request.url().startsWith('data:'))
        external.push(request.url());
    });
    const page = await context.newPage();
    page.setDefaultTimeout(limit(15000));
    page.on('pageerror', (error) => errors.push(String(error)));
    page.on('console', (message) => {
      if (message.type() === 'error' && !/status of (400|404|409|412|422|500)/.test(message.text()))
        errors.push(message.text());
    });
    const goto = (hash) => page.goto(url + '/night/' + (hash ? '#' + hash : ''));
    const heading = (title) => page.getByRole('heading', {name: title, exact: true}).first();
    const waitForValue = async (locator, value) => {
      const element = await locator.elementHandle();
      await page.waitForFunction(({input, expected}) => input.value === expected, {
        input: element,
        expected: value,
      });
    };
    const shot = async (name) => {
      await page.evaluate(async () => {
        await document.fonts.ready;
        window.scrollTo(0, 0);
      });
      const text = await page.evaluate(
        () =>
          document.body.innerText +
          [...document.querySelectorAll('input,textarea')]
            .filter((field) => field.offsetHeight)
            .map((field) => field.value),
      );
      assert.ok(!text.includes(homedir()), name + ' shows the home folder');
      await page.screenshot({
        path: path.join(screenshots, name + '.png'),
        fullPage: true,
        animations: 'disabled',
        style: DOCUMENTATION_SCREENSHOT_STYLE,
      });
    };
    const noOverflow = async (name) =>
      assert.ok(
        await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth),
        name + ' overflows',
      );

    // Prompts: the two tabs, Add a prompt, and the Drafts tab's editor with live refresh.
    // Adding to the chain (joins, conflicts) is covered by scripts/e2e-schedule.cjs.
    await goto('prompts');
    await heading('Prompts').waitFor();
    await page.getByRole('tab', {name: /Queue/}).focus();
    await page.keyboard.press('End');
    assert.equal(
      await page.getByRole('tab', {name: /Drafts/}).getAttribute('aria-selected'),
      'true',
    );
    await page.getByRole('tab', {name: /Queue/}).click();
    // The link of the top bar; an empty chain offers a second one, a button on the page.
    await page
      .locator('header')
      .first()
      .getByRole('link', {name: 'Add a prompt', exact: true})
      .click();
    await heading('Add a prompt').waitFor();
    await page.getByRole('button', {name: 'Cancel'}).click();
    await page.getByRole('tab', {name: /Drafts/}).click();
    await page
      .getByText('Prompts here run by their names at each start (Settings › Working hours).')
      .waitFor();
    await page.getByRole('button', {name: 'Edit 1a-budget.md'}).click();
    await page.waitForURL(/#prompts\/waiting\/default\/1a-budget.md$/);
    await page.waitForFunction(() => Number.isInteger(history.state?.nightagentEntry));
    await page.reload();
    await page.getByRole('button', {name: 'Edit 1a-budget.md'}).waitFor();
    assert.equal(
      await page.getByRole('button', {name: 'Edit 1a-budget.md'}).getAttribute('aria-current'),
      'page',
    );
    const editor = page.getByRole('region', {name: '1a-budget.md'});
    await editor.getByRole('button', {name: 'Run now', exact: true}).waitFor();
    await editor.getByRole('button', {name: 'Add to the queue…', exact: true}).waitFor();
    await page.getByText('Options', {exact: true}).click();
    await waitForValue(page.getByLabel('Working folder'), '/home/night/work');
    await page.getByRole('tab', {name: 'Preview', exact: true}).click();
    await page
      .getByRole('tabpanel', {name: 'Preview', exact: true})
      .getByRole('heading', {name: 'Budget'})
      .waitFor();
    await page.getByRole('tab', {name: 'Write', exact: true}).click();
    const prompt = page.getByLabel('Prompt text');
    await checkEditorFrame(page, prompt);
    await prompt.fill('# Budget\n\nA draft that survives refresh.');
    await prompt.focus();
    await writeFile(path.join(inbox, '1c-dropped.md'), 'Dropped into the Inbox.');
    await page.waitForResponse(
      (response) => response.url().includes('/api/queue/waiting') && response.ok(),
      {timeout: limit(10000)},
    );
    assert.equal(await prompt.inputValue(), '# Budget\n\nA draft that survives refresh.');
    assert.ok(
      await prompt.evaluate((element) => element === document.activeElement),
      'prompt polling dropped focus',
    );
    await page.goBack();
    const historyLeave = page.getByRole('alertdialog', {
      name: 'Discard unsaved prompt changes?',
    });
    await historyLeave.waitFor();
    await page.waitForURL(/#prompts\/waiting\/default\/1a-budget.md$/);
    await historyLeave.getByRole('button', {name: 'Keep editing'}).click();
    await waitForValue(prompt, '# Budget\n\nA draft that survives refresh.');
    await page.getByRole('link', {name: 'Runs', exact: true}).click();
    const leavePrompt = page.getByRole('alertdialog', {name: 'Discard unsaved prompt changes?'});
    await leavePrompt.waitFor();
    await leavePrompt.getByRole('button', {name: 'Keep editing'}).click();
    await waitForValue(prompt, '# Budget\n\nA draft that survives refresh.');
    const originalPrompt = await readFile(path.join(inbox, '1a-budget.md'), 'utf8');
    const timeoutField = page.getByLabel('Timeout', {exact: true});
    const retriesField = page.getByLabel('Max retries', {exact: true});
    const oldTimeout = await timeoutField.inputValue();
    const oldRetries = await retriesField.inputValue();
    await timeoutField.fill('-1');
    await retriesField.fill('-5');
    await page.waitForFunction(
      () => document.querySelectorAll('input[aria-invalid="true"]').length >= 2,
    );
    assert.equal(await timeoutField.getAttribute('aria-invalid'), 'true');
    assert.equal(await retriesField.getAttribute('aria-invalid'), 'true');
    assert.equal(await page.getByRole('button', {name: 'Save', exact: true}).isDisabled(), true);
    assert.equal(await readFile(path.join(inbox, '1a-budget.md'), 'utf8'), originalPrompt);
    await timeoutField.fill(oldTimeout);
    await retriesField.fill(oldRetries);
    await page.getByRole('button', {name: 'Save', exact: true}).click();
    await page.getByText('Prompt saved.').waitFor();
    assert.match(
      await readFile(path.join(inbox, '1a-budget.md'), 'utf8'),
      /A draft that survives refresh/,
    );
    await page.getByRole('button', {name: 'Delete', exact: true}).click();
    const deletePrompt = page.getByRole('alertdialog', {name: 'Delete draft'});
    await deletePrompt.getByText(/from the inbox/).waitFor();
    assert.equal(
      await deletePrompt
        .getByRole('button', {name: 'Keep draft'})
        .evaluate((element) => document.activeElement === element),
      true,
    );
    assert.ok(
      (await deletePrompt.getByRole('button', {name: 'Delete'}).getAttribute('class')).includes(
        'btn-danger',
      ),
    );
    await page.keyboard.press('Enter');
    await deletePrompt.waitFor({state: 'detached'});
    assert.match(
      await readFile(path.join(inbox, '1a-budget.md'), 'utf8'),
      /A draft that survives refresh/,
    );
    await page.getByRole('tab', {name: /Queue/}).click();
    // The chain is empty, and the four files of the Inbox run by their names.
    await page.getByText(/Run now starts 4 prompts that run by their names\./).waitFor();
    await shot('prompts-desktop');

    // Settings retains drafts across sections, exposes every API field, and saves only on request.
    await goto('settings');
    await heading('Settings').waitFor();
    const sections = [
      'Working hours',
      'Appearance',
      'Budget & retries',
      'Harness',
      'LLM models',
      'Activity',
      'Schedules',
      'Folders & history',
      'Server',
      'Sources',
      'Assistant instructions',
      'Connect an AI',
    ];
    const nav = page.getByRole('navigation', {name: 'Settings sections'});
    const section = (name) => nav.getByRole('tab', {name, exact: true});
    for (const name of sections) await section(name).waitFor();
    assert.equal(await section('Git').count(), 0);
    const apiValues = (await (await context.request.get(url + '/night/api/settings')).json())
      .values;
    const shown = [];
    for (const name of sections.filter((name) => name !== 'Sources')) {
      await section(name).click();
      if (name === 'Folders & history')
        await page.locator('[data-key="folders.archive"]').waitFor();
      if (name === 'Connect an AI')
        await page.getByRole('list', {name: 'Access tokens', exact: true}).waitFor();
      const advanced = page.locator('[data-advanced]:not([open]) > summary');
      if (await advanced.count()) await advanced.click();
      // The time zone of Working hours is a list in a closed panel: open it, so its field counts as shown.
      const zone = page.locator('[data-tz]:not([open]) > summary');
      if (await zone.count()) await zone.first().click();
      shown.push(
        ...(await page
          .locator('[data-key]:visible')
          .evaluateAll((fields) => fields.map((field) => field.dataset.key))),
      );
    }
    const expected = Object.entries(apiValues)
      .flatMap(([group, values]) => Object.keys(values).map((key) => group + '.' + key))
      .filter((key) => !MODEL_SETTING_KEYS.includes(key));
    assert.deepEqual(shown.sort(), expected.sort());
    await section('Budget & retries').click();
    await page.getByRole('button', {name: 'About Max retries'}).click();
    await page.getByRole('dialog', {name: 'Max retries'}).waitFor();
    await page.keyboard.press('Escape');
    assert.equal(await page.getByRole('dialog', {name: 'Max retries'}).count(), 0);
    await page.getByLabel('Max retries', {exact: true}).fill('1');
    await section('Harness').click();
    await page.getByLabel('Model', {exact: true}).fill('two-sections');
    await page.getByLabel('Extra args', {exact: true}).fill('--note "two words"');
    const settingsEndpoint = (requestURL) => requestURL.pathname.endsWith('/api/settings');
    await page.route(
      settingsEndpoint,
      (route) =>
        route.request().method() === 'PUT'
          ? route.fulfill({
              status: 412,
              contentType: 'application/json',
              body: JSON.stringify({
                error: 'The settings changed elsewhere for this browser check.',
                code: 'revision_changed',
              }),
            })
          : route.fallback(),
      {times: 1},
    );
    await page
      .getByRole('region', {name: 'Unsaved changes'})
      .getByRole('button', {name: 'Save'})
      .click();
    const settingsNotice = page
      .getByRole('alert')
      .filter({hasText: 'The settings were not saved. Try again.'});
    await settingsNotice.waitFor();
    await settingsNotice
      .getByText('The settings changed elsewhere for this browser check.', {exact: true})
      .waitFor();
    await settingsNotice.getByRole('button', {name: 'Dismiss message', exact: true}).click();
    await settingsNotice.waitFor({state: 'detached'});
    await page.unroute(settingsEndpoint);
    await page
      .getByRole('region', {name: 'Unsaved changes'})
      .getByRole('button', {name: 'Save'})
      .click();
    await page.getByText('Settings saved.').waitFor();
    let saved = (await (await context.request.get(url + '/night/api/settings')).json()).values;
    assert.deepEqual(
      [saved.budget.max_retries, saved.harness.model, saved.harness.extra_args],
      [1, 'two-sections', ['--note', 'two words']],
    );
    await section('Schedules').click();
    assert.equal(
      await page.getByRole('checkbox', {name: 'Allow script schedules'}).isDisabled(),
      true,
    );
    await section('Working hours').click();
    const byName = page.getByRole('switch', {name: 'Run new inbox files by their names'});
    assert.equal(await byName.getAttribute('aria-checked'), 'true');
    await page.getByRole('button', {name: 'About Run new inbox files by their names'}).click();
    await page
      .getByRole('dialog', {name: 'Run new inbox files by their names'})
      .getByText(
        "On: every start runs the inbox's files, ordered by their names, as before. Off: files only wait until you add them to the queue on the Prompts page or through the API.",
        {exact: true},
      )
      .waitFor();
    await page.keyboard.press('Escape');
    await byName.click();
    await page
      .getByRole('region', {name: 'Unsaved changes'})
      .getByRole('button', {name: 'Save'})
      .click();
    await page.getByText('Settings saved.').waitFor();
    saved = (await (await context.request.get(url + '/night/api/settings')).json()).values;
    assert.equal(saved.folders.schedule_by_name, false);
    await byName.click();
    await page
      .getByRole('region', {name: 'Unsaved changes'})
      .getByRole('button', {name: 'Save'})
      .click();
    await page.getByText('Settings saved.').waitFor();
    saved = (await (await context.request.get(url + '/night/api/settings')).json()).values;
    assert.equal(saved.folders.schedule_by_name, true);
    await section('Harness').click();
    await page.getByLabel('Extra args', {exact: true}).fill('');
    await page
      .getByRole('region', {name: 'Unsaved changes'})
      .getByRole('button', {name: 'Save'})
      .click();
    await page.getByText('Settings saved.').waitFor();
    await page.getByRole('button', {name: 'Test harness'}).click();
    // The Harness panel's result line; "Settings saved." is another status in the same panel.
    const harnessResult = page
      .locator('#panel-harness [role="status"]')
      .filter({hasText: /fake-claude/});
    await harnessResult.waitFor();
    await section('LLM models').click();
    await page.getByRole('button', {name: 'Edit Default model'}).click();
    const modelSheet = page.getByRole('dialog', {name: 'Edit Default model'});
    await modelSheet.getByText('Limits', {exact: true}).click();
    const modelFields = await modelSheet.locator('[data-field]').evaluateAll((fields) =>
      fields.map((field) => ({
        key: field.getAttribute('data-field'),
        editable: [...field.querySelectorAll('input, select, button')].some(
          (control) => !control.disabled && !('readOnly' in control && control.readOnly),
        ),
      })),
    );
    assert.deepEqual(
      modelFields.map((field) => 'report.' + field.key).sort(),
      [...MODEL_SETTING_KEYS].sort(),
    );
    assert.deepEqual(
      modelFields.filter((field) => !field.editable).map((field) => field.key),
      [],
      'the built-in model has a field that cannot be edited',
    );
    await modelSheet.getByRole('button', {name: 'Test connection'}).click();
    const connection = modelSheet.getByRole('status');
    await connection.getByText('It works', {exact: true}).waitFor();
    await connection.getByText(/The model answered successfully/).waitFor();
    await modelSheet.getByRole('button', {name: 'Close', exact: true}).click();
    await section('Server').click();
    const portField = page.getByRole('spinbutton', {name: 'Port', exact: true});
    const savedPort = await portField.inputValue();
    await portField.fill('26399');
    await page
      .getByRole('region', {name: 'Unsaved changes'})
      .getByRole('button', {name: 'Save'})
      .click();
    await page.getByText(/Restart NightAgent/).waitFor();
    await portField.fill(savedPort);
    await page
      .getByRole('region', {name: 'Unsaved changes'})
      .getByRole('button', {name: 'Save'})
      .click();
    // Leaving with an unsaved change would open a question instead of the chain.
    await page.getByText('Settings saved.').waitFor();
    await section('Working hours').click();
    await shot('settings-desktop');

    // Run now on the chain starts the real run and shows it there; the report index later finds it
    // through live status.
    await goto('prompts');
    await heading('Prompts').waitFor();
    const chainStart = page.getByRole('button', {name: 'Run now', exact: true});
    await chainStart.waitFor();
    await page.waitForFunction((button) => !button.disabled, await chainStart.elementHandle());
    await chainStart.click();
    const runLink = page.locator('[data-chain-status]').locator('a[href^="#run/"]').first();
    await runLink.waitFor();
    assert.equal(new URL(page.url()).hash, '#prompts');
    const startedRun = {
      id: decodeURIComponent((await runLink.getAttribute('href')).slice('#run/'.length)),
    };
    await runLink.click();
    await heading(startedRun.id).waitFor();
    const deadline = Date.now() + limit(35000);
    let latestStatus;
    let latestRun;
    while (Date.now() < deadline) {
      latestStatus = await (await context.request.get(url + '/night/api/status')).json();
      const run = latestStatus.runs?.find((item) => item.id === startedRun.id);
      latestRun = run;
      const finished = Boolean(run?.finished && !run.finished.startsWith('0001-'));
      const reportReady = ['1a-budget.md', '1b-review.md', '1c-dropped.md'].every((name) =>
        run?.steps?.some((step) => step.name === name && step.report === 'ready'),
      );
      if (finished && reportReady) break;
      await sleep(500);
    }
    assert.ok(
      latestRun?.finished && !latestRun.finished.startsWith('0001-'),
      'The run did not finish. Check the service output.\n' + output(),
    );
    assert.ok(
      ['1a-budget.md', '1b-review.md', '1c-dropped.md'].every((name) =>
        latestRun.steps?.some((step) => step.name === name && step.report === 'ready'),
      ),
      'The reports did not become ready. Check Report generation in the service output.\n' +
        output(),
    );
    assert.deepEqual(
      latestRun.steps.map((step) => [step.name, step.status, step.report || '', step.attempts]),
      [
        ['1a-budget.md', 'failed', 'ready', 3],
        ['2a-follow-up.md', 'skipped', '', 0],
        ['1b-review.md', 'done', 'ready', 1],
        ['1c-dropped.md', 'done', 'ready', 1],
      ],
      'the run ended with another step or report state',
    );
    const chainAfterRunResponse = await context.request.get(url + '/night/api/queue');
    assert.ok(
      chainAfterRunResponse.ok(),
      'The chain could not be read after the run. Check the service output.\n' + output(),
    );
    const chainAfterRun = await chainAfterRunResponse.json();
    assert.deepEqual(chainAfterRun.entries, []);
    const waitingAfterRunResponse = await context.request.get(url + '/night/api/queue/waiting');
    assert.ok(
      waitingAfterRunResponse.ok(),
      'The inbox could not be read after the run. Check the service output.\n' + output(),
    );
    const waitingAfterRun = await waitingAfterRunResponse.json();
    assert.deepEqual(waitingAfterRun.items, []);
    assert.deepEqual(latestStatus.start, {ok: false, code: 'nothing_scheduled'});
    await goto('settings');
    await heading('Settings').waitFor();
    // Run now is on Prompts: Settings has no button for it.
    await expectCount(page.getByRole('button', {name: 'Run now', exact: true}), 0);
    const refused = await fetch(url + '/night/api/runs', {
      method: 'POST',
      headers: {'Content-Type': 'application/json'},
      body: '{}',
    });
    assert.equal(refused.status, 409);
    assert.deepEqual(await refused.json(), {
      error: 'The chain is empty. Add a prompt first.',
      code: 'nothing_scheduled',
      retryable: false,
    });
    // Reports has no page of its own: the navigation leads to Runs, the row to the run, and the report
    // opens with its step.
    await expectCount(page.getByRole('link', {name: 'Reports', exact: true}), 0);
    await page.getByRole('link', {name: 'Runs', exact: true}).click();
    await heading('Runs').waitFor();
    await page
      .getByRole('table', {name: 'Runs', exact: true})
      .getByRole('row')
      .filter({has: page.getByText(startedRun.id, {exact: true})})
      .getByRole('link', {name: '1a-budget.md +3', exact: true})
      .click();
    await heading(startedRun.id).waitFor();
    await goto(`report/${startedRun.id}/1a-budget.md`);
    await page
      .frameLocator('iframe')
      .getByRole('heading', {name: 'Overnight session summary'})
      .waitFor({timeout: limit(35000)});

    const scheduled = path.join(temp, 'share', 'scheduled');
    await desktopSchedules({page, goto, heading, shot, scheduled});

    await page.setViewportSize({width: 390, height: 844});
    for (const [name, route] of [
      ['prompts', 'prompts'],
      ['settings', 'settings'],
    ]) {
      await goto(route);
      await page.locator('main h1').first().waitFor();
      await noOverflow(name + ' at 390px');
      await shot(name + '-phone');
    }
    await phoneSchedules({page, goto, heading, shot});
    await inputsSchedules({page, goto});
    await inputsEditor({page, goto});
    await inputsSettings({page, goto});

    assert.deepEqual(external, []);
    assert.deepEqual(
      errors.filter((text) => !/ERR_FAILED/.test(text)),
      [],
    );
    assert.equal(model.exitCode, null, modelOutput());
    console.log('Prompt, report, settings and schedule browser workflows passed under /night/.');
  } finally {
    if (browser) await browser.close();
    for (const child of children) {
      if (child.exitCode === null) {
        child.kill();
        await endsWithin(new Promise((resolve) => child.once('exit', resolve)), limit(3000));
      }
    }
    await rm(temp, {recursive: true, force: true});
  }
}

main().catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
