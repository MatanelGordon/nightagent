'use strict';

// Settings > Sources browser workflow. This script is intentionally standalone.

const assert = require('node:assert/strict');
const {dailySchedule} = require('./e2e-schedule-support.cjs');
const {spawn} = require('node:child_process');
const {cp, mkdir, mkdtemp, readFile, readdir, rename, rm, writeFile} = require('node:fs/promises');
const {tmpdir} = require('node:os');
const path = require('node:path');
const {launch} = require('./e2e-browser.cjs');
const {openLogControls} = require('./e2e-locator.cjs');
const {endsWithin, limit, limitSetting} = require('./e2e-time.cjs');

const root = path.resolve(__dirname, '..');
const port = Number(process.env.NIGHTAGENT_E2E_SOURCES_PORT || 18420);
// With NIGHTAGENT_SOURCES_SHOTS set to a folder, the script also takes pictures at 1440 and 390 px.
const shots = process.env.NIGHTAGENT_SOURCES_SHOTS || '';
const sleep = (milliseconds) => new Promise((resolve) => setTimeout(resolve, milliseconds));

async function healthy(child, endpoint, output) {
  const deadline = Date.now() + limit(10000);
  while (Date.now() < deadline) {
    if (child.exitCode !== null) throw new Error(output());
    try {
      if ((await fetch(endpoint)).ok) return;
    } catch {
      // The service may still be opening its listener.
    }
    await sleep(100);
  }
  throw new Error('Service unavailable at ' + endpoint + '\n' + output());
}

// stop waits until the service has exited, so a restart never meets the old one's lock on the results folder.
async function stop(child) {
  if (!child || child.exitCode !== null || child.signalCode !== null) return;
  const exited = new Promise((resolve) => child.once('exit', resolve));
  child.kill('SIGTERM');
  if (await endsWithin(exited, limit(10000))) return;
  child.kill('SIGKILL');
  await exited;
}

async function request(url, method = 'GET', body) {
  const response = await fetch(url, {
    method,
    headers: body === undefined ? undefined : {'Content-Type': 'application/json'},
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const answer = await response.json().catch(() => ({}));
  assert.ok(response.ok, `${method} ${url} answered ${response.status}: ${JSON.stringify(answer)}`);
  return answer;
}

async function finishedRun(api, id) {
  const deadline = Date.now() + limit(30000);
  while (Date.now() < deadline) {
    const {runs} = await request(api + '/status?limit=5');
    const run = runs?.find((item) => item.id === id);
    if (
      run?.finished &&
      run.steps?.every(
        (step) => !['queued', 'running', 'waiting', 'waiting_for_budget'].includes(step.status),
      )
    )
      return run;
    await sleep(200);
  }
  throw new Error('Run did not finish: ' + id);
}

const seen = (page, text) => page.getByText(text).filter({visible: true}).first().waitFor();
const overflows = (page) => page.evaluate(() => document.documentElement.scrollWidth > innerWidth);

async function main() {
  const temp = await mkdtemp(path.join(tmpdir(), 'nightagent-sources-'));
  const origin = 'http://127.0.0.1:' + port;
  const api = origin + '/api';
  const config = path.join(temp, 'nightagent.yaml');
  const team = path.join(temp, 'team');
  const archive = path.join(temp, 'archive');
  let child;
  let browser;
  let context;
  let page;
  let output = '';

  const start = async () => {
    output = '';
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
    await healthy(child, origin + '/healthz', () => output);
  };
  // The page is left first, so that its polling does not meet a closed port.
  const restart = async () => {
    await page.goto('about:blank');
    await stop(child);
    await start();
  };
  const shot = async (name, target) => {
    if (!shots) return;
    const size = page.viewportSize();
    for (const [width, height] of [
      [1440, 1000],
      [390, 844],
    ]) {
      await page.setViewportSize({width, height});
      if (target) await target.scrollIntoViewIfNeeded();
      await page.screenshot({
        path: path.join(shots, `${name}-${width}.png`),
        animations: 'disabled',
      });
    }
    await page.setViewportSize(size);
  };
  const settings = async () => {
    await page.goto(origin + '/#settings/sources');
    await page.reload();
    await page.getByRole('heading', {name: 'Sources', exact: true}).waitFor();
  };
  const addFolder = async (name, id, folder) => {
    await page.getByRole('button', {name: 'Add source'}).click();
    const sheet = page.getByRole('dialog', {name: 'Add source'});
    await shot('sheet-kind');
    await sheet.getByRole('button', {name: /^Shared folder/}).click();
    await sheet.getByLabel('Name', {exact: true}).fill(name);
    assert.equal(
      await sheet.getByLabel('ID', {exact: true}).inputValue(),
      name.toLowerCase().replaceAll(' ', '-'),
    );
    await sheet.getByLabel('ID', {exact: true}).fill(id);
    await sheet.getByLabel('Folder', {exact: true}).fill(folder);
    return sheet;
  };
  const passAndAdd = async (sheet, name) => {
    await sheet.getByRole('button', {name: 'Test connection'}).click();
    await sheet.getByText('It works').waitFor();
    await shot('sheet-passed-test', sheet.getByText('It works'));
    await sheet.getByRole('button', {name: 'Add source'}).click();
    await page.getByRole('button', {name: 'Edit ' + name}).waitFor();
  };

  // A missing folder fails its test and cannot be saved; once it exists, nothing is typed again.
  const addAndOrder = async () => {
    await settings();
    await page.getByText('Prompts come from the inbox only').waitFor();
    const sheet = await addFolder('Team share', 'team', team);
    const add = sheet.getByRole('button', {name: 'Add source'});
    assert.equal(await add.isDisabled(), true);
    await sheet.getByRole('button', {name: 'Test connection'}).click();
    await sheet.getByText('It does not work yet').waitFor();
    await shot('sheet-failed-test', sheet.getByText('It does not work yet'));
    assert.equal(await add.isDisabled(), true);
    await mkdir(path.join(team, 'inbox'), {recursive: true});
    await passAndAdd(sheet, 'Team share');
    await passAndAdd(await addFolder('Archive', 'archive', archive), 'Archive');

    // New sources start last; arrows reorder without showing priority numbers.
    await page.getByRole('button', {name: 'Move Archive up'}).click();
    await page.getByText('Order saved: Archive is now above Team share.').waitFor();
    assert.equal(await page.getByText(/priority/i).count(), 0);
    // From 620 to 799 px the arrows are 44 px each: both stay beside the name, not on top of it.
    const wideSize = page.viewportSize();
    for (const width of [700, 1280]) {
      await page.setViewportSize({width, height: 900});
      const down = await page.getByRole('button', {name: 'Move Archive down'}).boundingBox();
      const name = await page.getByRole('button', {name: 'Open Archive'}).boundingBox();
      assert.ok(
        down.x + down.width <= name.x,
        `at ${width} px the down arrow ends at ${down.x + down.width}, the name starts at ${name.x}`,
      );
    }
    await page.setViewportSize(wideSize);
    await shot(
      'settings-list',
      page.getByRole('switch', {name: 'Run files of Team share by name'}),
    );
  };

  // Back must not drop what was typed: the question decides. After it, the history is as if nobody had asked.
  const backAsks = async () => {
    const at = (hash) => page.waitForFunction((want) => location.hash === want, hash);
    const length = () => page.evaluate(() => history.length);
    const visit = async (...hashes) => {
      for (const hash of hashes) {
        await page.goto(origin + '/' + hash);
        await at(hash);
      }
    };
    // guarded opens something unsaved at home, between two other pages, and leaves it with Back and with Forward.
    const guarded = async (home, dirty, question) => {
      const asked = page.getByRole('alertdialog', {name: question});
      const discard = asked.getByRole('button', {name: /^Discard/});
      await visit('#schedules', '#runs', home, '#schedules/new');
      await page.goBack();
      await at(home);
      const field = await dirty();
      const text = await field.inputValue();
      const before = await length();

      // Back, Keep: nothing moved, also not what lies ahead.
      await page.goBack();
      await asked.getByRole('button', {name: 'Keep editing'}).click();
      await asked.waitFor({state: 'detached'});
      await at(home);
      assert.equal(await field.inputValue(), text);
      assert.equal(await length(), before);
      await page.goForward();
      await discard.click();
      await at('#schedules/new');
      assert.equal(await length(), before);
      await page.goBack();
      await at(home);

      // Back, Discard, Back: past the page, never into it again.
      await dirty();
      await page.goBack();
      await discard.click();
      await at('#runs');
      assert.equal(await length(), before);
      await page.goBack();
      await at('#schedules');
      await page.goForward();
      await at('#runs');
      await page.goForward();
      await at(home);
      await page.goForward();
      await at('#schedules/new');
    };
    await guarded(
      '#settings/sources',
      async () => {
        await page.getByRole('button', {name: 'Edit Archive'}).click();
        const name = page
          .getByRole('dialog', {name: 'Edit Archive'})
          .getByLabel('Name', {exact: true});
        await name.fill('Not saved');
        return name;
      },
      'Discard what you typed?',
    );
    await guarded(
      '#settings',
      async () => {
        // A link to the page that is already open replaces its place in the history.
        await page.getByRole('link', {name: 'Settings', exact: true}).first().click();
        const start = page.getByLabel('Start', {exact: true});
        await start.fill('21:15');
        return start;
      },
      'Discard unsaved settings?',
    );
    await writeFile(path.join(temp, 'share', 'inbox', 'draft.md'), '# Draft.\n');
    await guarded(
      '#prompts/waiting/default/draft.md',
      async () => {
        const text = page.getByRole('textbox', {name: 'Prompt text'});
        await text.fill('Not saved');
        return text;
      },
      'Discard unsaved prompt changes?',
    );
    await rm(path.join(temp, 'share', 'inbox', 'draft.md'));
    await settings();
  };

  // Only for the pictures: the longest form.
  const storageSheet = async () => {
    await page.getByRole('button', {name: 'Add source'}).click();
    const sheet = page.getByRole('dialog', {name: 'Add source'});
    await sheet.getByRole('button', {name: /^S3-compatible/}).click();
    await shot('sheet-s3');
    await sheet.getByText('More options').click();
    await shot('sheet-s3-more', sheet.getByLabel('Time limit', {exact: true}));
    await sheet.getByRole('button', {name: 'Cancel'}).click();
    await sheet.waitFor({state: 'detached'});
  };

  // Device files are used directly. Added sources are searched together and keep their identity.
  const addPromptSources = async () => {
    const inbox = path.join(temp, 'share', 'inbox');
    // The link of the top bar; an empty chain offers a second one, a button on the page.
    const openAdd = () =>
      page.locator('header').first().getByRole('link', {name: 'Add a prompt', exact: true}).click();
    const chooseDevice = async (name, text) => {
      await page.getByRole('button', {name: 'Upload', exact: true}).click();
      await page
        .getByLabel('Choose a Markdown file')
        .setInputFiles({name, mimeType: 'text/markdown', buffer: Buffer.from(text)});
    };
    // The chain is empty each time, so the prompt starts a line of its own. The working hours are
    // closed, so it waits there, and it is taken out again.
    const addToChain = async (name) => {
      await page.getByRole('button', {name: 'Add to queue', exact: true}).click();
      await page.locator('[data-chain-status]').waitFor();
      const {entries} = await request(api + '/queue');
      const entry = entries.find((item) => item.name === name);
      assert.ok(entry, name + ' was not added to the chain');
      await request(api + '/queue/' + encodeURIComponent(entry.id), 'DELETE', {});
      return entry;
    };
    await writeFile(path.join(inbox, 'inbox-note.md'), '# Kept in the Inbox.\n');
    await writeFile(path.join(team, 'inbox', 'team-search.md'), '# Cobalt task from the team.\n');

    await page.goto(origin + '/#prompts/add');
    await page.getByRole('heading', {name: 'Add a prompt'}).waitFor();
    await page.getByRole('button', {name: 'Upload'}).waitFor();
    assert.equal(await page.getByRole('group', {name: 'Team share'}).count(), 0);
    await page
      .getByRole('group', {name: 'Prompt source'})
      .getByRole('button', {name: 'Drafts', exact: true})
      .click();
    await page.getByRole('heading', {name: 'Drafts'}).waitFor();
    await page.getByRole('option', {name: /inbox-note\.md/}).waitFor();
    await shot('add-device', page.getByRole('button', {name: 'Upload'}));
    await chooseDevice('device.md', '# From this device.\n');
    await addToChain('device.md');
    assert.equal(
      (await readdir(inbox)).includes('device.md'),
      false,
      'the device file was left in the Inbox',
    );

    await openAdd();
    await chooseDevice('kept-device.md', '# Kept from this device.\n');
    await page.getByRole('radio', {name: 'Save draft', exact: true}).check();
    await page.getByRole('button', {name: 'Save draft', exact: true}).click();
    await page.getByRole('heading', {name: 'Drafts'}).waitFor();
    assert.ok(
      (await readdir(inbox)).includes('kept-device.md'),
      'the device file was not kept in the Inbox',
    );
    await rm(path.join(inbox, 'kept-device.md'));

    await openAdd();
    await page
      .getByRole('group', {name: 'Prompt source'})
      .getByRole('button', {name: 'Drafts', exact: true})
      .click();
    const teamGroup = page.getByRole('group', {name: 'Team share'});
    const teamOption = teamGroup.getByRole('option', {name: /team-search\.md/});
    await teamOption.waitFor();
    const sharedSearch = page.getByRole('searchbox', {name: 'Search prompts'});
    await sharedSearch.fill('cobalt');
    await sharedSearch.focus();
    // Only the matching share remains. Tab reaches its Refresh, then the prompt.
    await page.keyboard.press('Tab');
    await page.keyboard.press('Tab');
    assert.equal(
      await page.evaluate(() => document.activeElement?.getAttribute('aria-label')),
      'team-search.md, Cobalt task from the team.',
      'Tab did not reach the first file in a later source',
    );
    await sharedSearch.fill('cobalt');
    assert.equal(await page.getByRole('group', {name: 'Archive'}).count(), 0);
    await shot('add-share', teamGroup);
    await teamOption.click();
    const shared = await addToChain('team-search.md');
    assert.equal(shared.source, 'team', 'the file was added from the wrong source');
  };

  // One source whose folder is gone says so; the other still lists its files.
  const waitingWithOneDown = async () => {
    await writeFile(path.join(team, 'inbox', 'queued.md'), '# Queued from the team source.\n');
    await writeFile(path.join(archive, 'inbox', 'answer.md'), '# Answer for the archive.\n');
    await page.goto(origin + '/#prompts/waiting/team');
    const picker = page.getByRole('group', {name: 'Draft locations', exact: true});
    await page.getByRole('button', {name: 'Edit queued.md'}).waitFor();
    await picker.getByRole('button', {name: /Archive/}).click();
    await page.getByRole('button', {name: 'Edit answer.md'}).waitFor();
    await writeFile(path.join(archive, 'inbox', 'later.md'), '# Arrived later.\n');
    await page.getByRole('button', {name: 'Refresh'}).click();
    await page.getByRole('button', {name: 'Edit later.md'}).waitFor();

    // The folder goes while another source is shown, so the page meets that when it opens the source.
    await rename(team, team + '-away');
    await picker.getByRole('button', {name: /Team share/}).click();
    await page.getByRole('alert').getByText('Team share cannot be reached now.').waitFor();
    await shot('waiting-one-down');
    await settings();
    await page.getByText('Team share is down.').waitFor();
    await page.getByRole('button', {name: 'Look into Team share'}).waitFor();
    await shot('settings-down', page.getByText('Team share is down.'));
    await page.goto(origin + '/#prompts/waiting/team');
    await picker.getByRole('button', {name: /Archive/}).click();
    await page.getByRole('button', {name: 'Edit answer.md'}).waitFor();
    await picker.getByRole('button', {name: /Team share/}).click();
    await page.getByRole('alert').getByText('Team share cannot be reached now.').waitFor();
    await rename(team + '-away', team);
    await page.getByRole('button', {name: 'Try again'}).click();
    await page.getByRole('button', {name: 'Edit queued.md'}).waitFor();
  };

  // A copy is held while its source is off. After switching on it is tried; Copy now ends the wait after a failure.
  const heldCopy = async () => {
    await request(api + '/queue', 'POST', {source: 'archive', file: 'answer.md', new_chain: true});
    if (shots) {
      await page.goto(origin + '/#prompts');
      await seen(page, 'answer.md');
      await shot('chain');
    }
    await settings();
    await page.getByRole('switch', {name: 'Archive on'}).click();
    const off = page.getByRole('alertdialog', {name: 'Switch off Archive?'});
    await off.getByText('answer.md').waitFor();
    await off.getByText(/held.*on again/i).waitFor();
    await shot('switch-off');
    await off.getByRole('button', {name: 'Switch off'}).click();
    await page.getByText('Archive is off.').waitFor();

    const run = await finishedRun(api, (await request(api + '/runs', 'POST', {})).id);
    const step = run.steps.find((item) => item.source === 'archive');
    assert.ok(step, 'the run has no step of the archive');
    const runPage = origin + '/#run/' + encodeURIComponent(run.id);
    const stepPage =
      origin + '/#step/' + encodeURIComponent(run.id) + '/' + encodeURIComponent(step.name);
    const copyNow = page.getByRole('button', {name: `Copy the answer of ${step.name} now`});
    for (const address of [runPage, stepPage]) {
      await page.goto(address);
      await seen(page, 'Waits · Archive is off');
      assert.equal(await copyNow.count(), 0, 'Copy now is offered while the source is off');
      await shot(address === runPage ? 'run-held' : 'step-held');
    }

    // A file where the outputs folder belongs makes the first try fail, so the next one is a minute away.
    const outputs = path.join(archive, 'outputs');
    await rm(outputs, {recursive: true, force: true});
    await writeFile(outputs, 'not a folder');
    await settings();
    await page.getByRole('switch', {name: 'Archive on'}).click();
    await page.getByText('Archive is on.').waitFor();
    await page.goto(stepPage);
    await seen(page, /Copy failed/);
    await shot('step-failed');
    await page.goto(runPage);
    await seen(page, /Copy failed/);
    await shot('run-failed');
    // On a phone the button stands under the step, and the row's link does not take the tap.
    await page.setViewportSize({width: 390, height: 844});
    await page.waitForFunction(() => {
      const button = document.querySelector('button[aria-label^="Copy the answer"]');
      return button?.closest('li')?.querySelector('a[href^="#step/"]');
    });
    assert.equal(await copyNow.count(), 1, 'a phone has more than one Copy now for a step');
    const box = await copyNow.boundingBox();
    assert.ok(box.width >= 44 && box.height >= 44, 'Copy now is too small: ' + JSON.stringify(box));
    assert.equal(await overflows(page), false, 'the run page overflows at 390 px');
    const copyEndpoint = (url) => url.pathname.endsWith('/copy');
    await page.route(
      copyEndpoint,
      (route) =>
        route.fulfill({
          status: 409,
          contentType: 'application/json',
          body: JSON.stringify({
            error: 'The source refused this copy for the browser check.',
            code: 'copy_refused',
            retryable: false,
          }),
        }),
      {times: 1},
    );
    await copyNow.click();
    const copyNotice = page
      .getByRole('alert')
      .filter({hasText: 'The answer could not be copied. Try again or check the Activity page.'});
    await copyNotice.waitFor();
    await copyNotice
      .getByText('The source refused this copy for the browser check.', {exact: true})
      .waitFor();
    await copyNotice.getByRole('button', {name: 'Dismiss message', exact: true}).click();
    await copyNotice.waitFor({state: 'detached'});
    await page.unroute(copyEndpoint);
    const asked = page.waitForResponse((response) => response.url().endsWith('/copy'));
    await copyNow.click();
    assert.equal((await asked).status(), 202);
    assert.equal(page.url(), runPage, 'the tap opened the step');
    await page.setViewportSize({width: 1280, height: 900});
    await seen(page, /^Tried 2 times/);
    assert.equal(await copyNow.count(), 1, 'the table has more than one Copy now for a step');
    await rm(outputs);
    await mkdir(outputs);
    await copyNow.click();
    await seen(page, /^Copied/);
    await page.goto(stepPage);
    await seen(page, /^Copied/);
    assert.notEqual(
      (await readdir(path.join(outputs, 'results', run.id))).length,
      0,
      'the answer is not in the source',
    );
  };

  // List and details end above the window's edge, however many rows the filters take; a low window scrolls instead.
  const listFillsWindow = async (state) => {
    for (const [width, height] of [
      [1280, 900],
      [1440, 900],
      [1280, 600],
    ]) {
      await page.setViewportSize({width, height});
      const boxes = [await page.getByRole('grid', {name: 'Log rows'}).locator('..').boundingBox()];
      const details = page.getByRole('dialog', {name: /^Details of row/});
      if (await details.count()) boxes.push(await details.boundingBox());
      const place = JSON.stringify({state, width, height, boxes});
      for (const box of boxes) {
        const end = Math.round(box.y + box.height + (await page.evaluate(() => scrollY)));
        if (height === 900)
          assert.ok(end <= height && end > height - 40, 'the window is not filled: ' + place);
        else assert.ok(box.height >= 440, 'list or details are too low: ' + place);
      }
    }
    await page.setViewportSize({width: 390, height: 844});
    assert.equal(await overflows(page), false, `Logs overflow at 390 px with ${state}`);
    await page.setViewportSize({width: 1280, height: 900});
  };

  // The log shows which source a row belongs to, and leads to its settings.
  const logs = async () => {
    await page.goto(origin + '/#activity');
    await page.getByRole('columnheader', {name: 'Source', exact: true}).waitFor();
    await openLogControls(page);
    await listFillsWindow('every row');
    // The newest row is not hidden above the edge of a list that is only a little longer than its box.
    const [box, newest] = await Promise.all([
      page.locator('.logs-viewport').boundingBox(),
      page.locator('.logs-viewport [data-place="0"]').boundingBox(),
    ]);
    assert.ok(newest.y >= box.y - 1, 'the newest row is hidden: ' + JSON.stringify({box, newest}));
    await shot('logs');
    await page.getByRole('combobox', {name: 'Source', exact: true}).selectOption('archive');
    await page
      .getByRole('row')
      .filter({hasText: /source\./})
      .first()
      .click();
    await page.getByRole('link', {name: 'Open its settings'}).waitFor();
    await shot('logs-row');
    await listFillsWindow('an open row');
    await page.getByRole('button', {name: 'Close details'}).click();
    await listFillsWindow('no open row');
    // A message above the filters takes room as well. This one only stands in for it.
    await page.locator('[data-area=banner]').evaluate((area) => {
      const message = document.createElement('p');
      message.id = 'stand-in';
      message.style.height = '60px';
      area.append(message);
    });
    await listFillsWindow('a banner');
    await page
      .getByRole('row')
      .filter({hasText: /source\./})
      .first()
      .click();
    await listFillsWindow('a banner and an open row');
    await page.locator('#stand-in').evaluate((message) => message.remove());
    await page.setViewportSize({width: 1280, height: 900});
    await page.getByRole('link', {name: 'Open its settings'}).click();
    await page.getByRole('button', {name: 'Edit Archive'}).waitFor();
  };

  const sourcesSurviveRestart = async () => {
    await restart();
    assert.match(await readFile(config, 'utf8'), /archive/);
    await settings();
    const names = await page
      .getByRole('list', {name: 'Sources'})
      .getByRole('button', {name: /^Edit /})
      .evaluateAll((buttons) => buttons.map((button) => button.getAttribute('aria-label')));
    assert.deepEqual(names, ['Edit Inbox', 'Edit Archive', 'Edit Team share']);
  };

  // The prompt in the chain forces the choice between keeping and dropping it, and the source does not come back.
  const removeForGood = async () => {
    await request(api + '/queue', 'POST', {source: 'team', file: 'queued.md', new_chain: true});
    await page.getByRole('button', {name: 'Edit Team share'}).click();
    const sheet = page.getByRole('dialog', {name: 'Edit Team share'});
    await sheet.getByRole('button', {name: 'Remove this source'}).click();
    const remove = page.getByRole('alertdialog', {name: 'Remove Team share?'});
    await remove.getByText('1 prompt in the queue came from it').waitFor();
    await remove.getByRole('radio', {name: /Let them run/}).waitFor();
    await shot('remove');
    await remove.getByRole('radio', {name: /Take them out/}).check();
    await remove.getByRole('button', {name: 'Remove source'}).click();
    await page.getByText('Team share was removed. 1 prompt left the queue.').waitFor();
    await restart();
    await settings();
    await page.getByRole('button', {name: 'Edit Archive'}).waitFor();
    assert.equal(await page.getByRole('button', {name: 'Edit Team share'}).count(), 0);
    const {items} = await request(api + '/sources');
    assert.deepEqual(
      items.map((item) => item.id),
      ['default', 'archive'],
    );
    const {entries} = await request(api + '/queue');
    assert.equal(entries.length, 0, 'a prompt of the removed source is still in the chain');
  };

  // The folder changes outside NightAgent while the Inbox stays selected.
  const unselectedCount = async () => {
    const file = path.join(archive, 'inbox', 'transient.md');
    await writeFile(file, '# Temporary review.\n');
    const before = (await request(api + '/sources/archive/prompts?refresh=1')).length;
    const inbox = (await request(api + '/queue/waiting')).items.length;
    await page.goto('about:blank');
    await page.clock.install();
    await page.goto(origin + '/#prompts/waiting');
    const picker = page.getByRole('group', {name: 'Draft locations', exact: true});
    const counts = async (count) => {
      const other = picker.getByRole('button', {name: /^Archive/});
      await other.getByText(String(count), {exact: true}).waitFor();
      assert.equal(await other.getAttribute('aria-pressed'), 'false');
      await page
        .getByRole('tab', {name: /^Drafts/})
        .getByText(String(inbox + count), {exact: true})
        .waitFor();
    };
    await counts(before);
    await rm(file);
    const refresh = page.waitForResponse(api + '/sources/archive/prompts?refresh=1');
    // A six-second poll after the list is more than a minute old.
    await page.clock.fastForward(66_000);
    assert.ok((await refresh).ok(), 'Archive could not be refreshed');
    await counts(before - 1);
  };

  const phone = async () => {
    await page.setViewportSize({width: 390, height: 844});
    await settings();
    assert.equal(await overflows(page), false, 'Sources settings overflow at 390 px');
    // The sections stand above the panel here, and the address of Sources goes down to it.
    await page.waitForFunction(() => {
      const top = document.getElementById('settings-sources')?.getBoundingClientRect().top;
      return top >= 52 && top < innerHeight / 2;
    });
    if (shots) await page.screenshot({path: path.join(shots, 'settings-phone-390.png')});
    await page.getByRole('button', {name: 'Edit Archive'}).click();
    const sheet = page.getByRole('dialog', {name: 'Edit Archive'});
    await sheet.waitFor();
    await sheet.getByText('More options').click();
    assert.equal(await overflows(page), false, 'Source sheet overflows at 390 px');
    await page.keyboard.press('Escape');
    await sheet.waitFor({state: 'detached'});
    // The form of an SFTP source, with the button that fetches the host key and what it answers, fits a phone too.
    await page.getByRole('button', {name: 'Add source', exact: true}).click();
    const adding = page.getByRole('dialog', {name: 'Add source'});
    await adding.getByRole('button', {name: /^SFTP/}).click();
    await adding.getByText('More options').click();
    const fetchKey = adding.getByRole('button', {name: 'Fetch host key'});
    await fetchKey.click();
    await adding.getByText('Enter the host first.').waitFor();
    assert.equal(await overflows(page), false, 'SFTP source sheet overflows at 390 px');
    const form = await adding
      .locator('fieldset')
      .first()
      .evaluate((node) => {
        const body = node.parentElement;
        return {
          wide: body.scrollWidth > body.clientWidth,
          unnamed: [...node.querySelectorAll('input, select, button')].filter(
            (item) =>
              !item.labels?.length && !item.getAttribute('aria-label') && !item.textContent.trim(),
          ).length,
        };
      });
    assert.deepEqual(
      form,
      {wide: false, unnamed: 0},
      'SFTP source form is too wide or has a control without a label at 390 px',
    );
    assert.ok(
      (await fetchKey.boundingBox()).height >= 44,
      'Fetch host key is lower than 44 px on a phone',
    );
    // A new SFTP source starts read only. Switched off, its write settings are there and fit a phone too.
    const readOnly = adding.getByRole('switch', {name: 'Read only'});
    assert.equal(
      await readOnly.getAttribute('aria-checked'),
      'true',
      'A new SFTP source does not start read only',
    );
    await readOnly.click();
    assert.equal(
      await readOnly.getAttribute('aria-checked'),
      'false',
      'Read only cannot be switched off for an SFTP source',
    );
    for (const name of ['Answers folder', 'Claiming prompts', 'Write connections']) {
      await adding.getByLabel(name).waitFor();
    }
    await adding.getByLabel('Answers folder').fill('/answers');
    assert.equal(await overflows(page), false, 'Writable SFTP source sheet overflows at 390 px');
    // What was typed is not saved, so closing the sheet asks first.
    await page.keyboard.press('Escape');
    await page
      .getByRole('alertdialog', {name: 'Discard what you typed?'})
      .getByRole('button', {name: 'Discard', exact: true})
      .click();
    await adding.waitFor({state: 'detached'});
  };

  try {
    if (shots) await mkdir(shots, {recursive: true});
    await mkdir(path.join(temp, 'share', 'inbox'), {recursive: true});
    await mkdir(path.join(archive, 'inbox'), {recursive: true});
    await cp(path.join(root, 'templates'), path.join(temp, 'templates'), {recursive: true});
    await writeFile(
      config,
      JSON.stringify({
        schedule: dailySchedule(),
        budget: {retry_minutes: 0.005, max_retries: 0, exit_codes: null},
        folders: {share: path.join(temp, 'share'), schedule_by_name: false},
        harness: {
          command: [path.join(root, 'build', 'fake-claude'), '-p', '{prompt}'],
          timeout: limitSetting(8),
        },
        server: {bind: '127.0.0.1', port},
      }),
    );
    await start();

    browser = await launch();
    context = await browser.newContext({viewport: {width: 1280, height: 900}});
    const errors = [];
    page = await context.newPage();
    page.setDefaultTimeout(limit(18000));
    page.on('pageerror', (error) => errors.push(String(error)));
    page.on('console', (message) => {
      // 503 is the answer for the source whose folder is gone.
      if (message.type() === 'error' && !/status of (400|409|412|503)/.test(message.text()))
        errors.push(message.text());
    });

    await addAndOrder();
    await addPromptSources();
    await backAsks();
    if (shots) await storageSheet();
    await waitingWithOneDown();
    await heldCopy();
    await logs();
    await sourcesSurviveRestart();
    await removeForGood();
    await phone();
    await unselectedCount();
    assert.deepEqual(errors, []);
    console.log('Sources settings browser workflow passed.');
  } catch (error) {
    if (output) console.error('Service output:\n' + output);
    throw error;
  } finally {
    if (context) await context.close();
    if (browser) await browser.close();
    await stop(child);
    await rm(temp, {recursive: true, force: true});
  }
}

main().catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
