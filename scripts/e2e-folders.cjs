'use strict';

// Settings › Folders & history against the real service: change folders with the
// picker, save, restart, and see history follow its folder. Then the same page
// of a service that runs in a container.

const assert = require('node:assert/strict');
const {spawn} = require('node:child_process');
const {
  access,
  mkdir,
  mkdtemp,
  readdir,
  realpath,
  rm,
  symlink,
  writeFile,
} = require('node:fs/promises');
const {tmpdir} = require('node:os');
const path = require('node:path');
const {chromium} = require(process.env.NIGHTAGENT_PLAYWRIGHT || 'playwright-core');
const {printPageState} = require('./e2e-page-diagnostics.cjs');
const {DOCUMENTATION_SCREENSHOT_STYLE} = require('./e2e-screenshot-support.cjs');

const root = path.resolve(__dirname, '..');
const port = Number(process.env.NIGHTAGENT_E2E_FOLDERS_PORT || 18431);
const origin = `http://127.0.0.1:${port}`;
const screenshots = process.env.NIGHTAGENT_SCREENSHOTS || '';

const api = async (endpoint, method = 'GET', body) => {
  const response = await fetch(`${origin}/api/${endpoint}`, {
    method,
    headers: {'Content-Type': 'application/json'},
    body: body && JSON.stringify(body),
  });
  return {status: response.status, body: await response.json()};
};

async function until(what, check) {
  const deadline = Date.now() + 20000;
  while (!(await check().catch(() => false))) {
    if (Date.now() > deadline) throw new Error('Timed out waiting for ' + what);
    await new Promise((resolve) => setTimeout(resolve, 100));
  }
}

async function main() {
  const temp = await realpath(await mkdtemp(path.join(tmpdir(), 'nightagent-folders-')));
  const share = path.join(temp, 'share');
  const outside = await realpath(await mkdtemp(path.join(tmpdir(), 'nightagent-outside-')));
  let browser, child, page;
  let output = '';

  const stop = async () => {
    if (!child || child.exitCode !== null) return;
    const closed = new Promise((resolve) => child.once('close', resolve));
    child.kill('SIGTERM');
    await closed;
  };
  const boot = async (environment = {}) => {
    await stop();
    child = spawn(
      path.join(root, 'build', 'nightagent'),
      ['-config', path.join(temp, 'nightagent.yaml'), 'serve'],
      {
        cwd: temp,
        env: {...process.env, FAKE_CLAUDE_STATE: temp, NIGHTAGENT_CONTAINER: 'no', ...environment},
      },
    );
    for (const stream of [child.stdout, child.stderr])
      stream.on('data', (text) => (output += text));
    await until('the service', async () => (await fetch(origin + '/healthz')).ok);
  };

  const row = (key) => page.locator(`[data-key="folders.${key}"]`);
  const openFolders = async () => {
    await page.goto('about:blank');
    await page.goto(origin + '/#settings');
    await page.getByRole('tab', {name: 'Folders & history', exact: true}).click();
    await row('share').getByText(share, {exact: true}).waitFor();
  };
  const shot = async (name) => {
    if (!screenshots) return;
    await mkdir(screenshots, {recursive: true});
    await page.screenshot({
      path: path.join(screenshots, `folders-${name}.png`),
      fullPage: true,
      style: DOCUMENTATION_SCREENSHOT_STYLE,
    });
  };
  const fitsWidth = async (what) =>
    assert.ok(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= document.documentElement.clientWidth,
      ),
      what + ' scrolls sideways',
    );

  try {
    await mkdir(path.join(share, 'inbox'), {recursive: true});
    await mkdir(path.join(share, '.hidden'));
    await symlink(outside, path.join(share, 'way-out'));
    await writeFile(path.join(share, 'inbox', '1a-first.md'), '# First\n');
    await writeFile(path.join(share, 'a-file'), 'no folder');
    await writeFile(
      path.join(temp, 'nightagent.yaml'),
      JSON.stringify({
        schedule: {days: [], stop_after: '', timezone: 'UTC'},
        harness: {command: [path.join(root, 'build', 'fake-claude'), '-p', '{prompt}']},
        server: {bind: '127.0.0.1', port},
      }),
    );
    await boot();
    const started = await api('runs', 'POST', {});
    assert.equal(started.status, 201, JSON.stringify(started.body));
    const run = started.body.id;
    await until('the run', async () => {
      const {body} = await api('status?limit=5');
      const found = body.runs.find((item) => item.id === run);
      return found.finished && !found.finished.startsWith('0001-');
    });

    browser = await chromium.launch(
      process.env.NIGHTAGENT_CHROMIUM ? {executablePath: process.env.NIGHTAGENT_CHROMIUM} : {},
    );
    const errors = [];
    page = await (await browser.newContext({viewport: {width: 1280, height: 900}})).newPage();
    page.setDefaultTimeout(15000);
    page.on('pageerror', (error) => errors.push(String(error)));

    await openFolders();
    await page.getByText(/^Now: 1 prompt from 1 run, /).waitFor();
    await shot('settings');

    // A folder made and chosen in the picker, inside the Data folder.
    await row('inbox').getByRole('button', {name: 'Change Inbox', exact: true}).click();
    await row('inbox').getByRole('button', {name: 'Browse', exact: true}).click();
    const picker = page.getByRole('dialog', {name: 'Choose the Inbox folder', exact: true});
    await picker.getByRole('button', {name: 'Data folder', exact: true}).click();
    await picker.getByRole('list', {name: 'Folders'}).getByText('results', {exact: true}).waitFor();
    const listed = await picker.getByRole('list', {name: 'Folders'}).allInnerTexts();
    for (const name of ['way-out', '.hidden', 'a-file'])
      assert.ok(!listed.join().includes(name), `the picker shows ${name}`);
    await picker.getByRole('button', {name: 'New folder', exact: true}).click();
    await picker.getByLabel('Name of the new folder', {exact: true}).fill('to do');
    await picker.getByRole('button', {name: 'Create', exact: true}).click();
    await picker.locator('[aria-current]', {hasText: 'to do'}).waitFor();
    await shot('picker');
    await picker.getByRole('button', {name: 'Use this folder', exact: true}).click();
    assert.equal(await row('inbox').getByLabel('Folder name', {exact: true}).inputValue(), 'to do');

    // A file is refused before the save, also with the save button.
    const history = row('archive');
    await history.getByRole('button', {name: 'Change History folder', exact: true}).click();
    await history.getByLabel('Folder name', {exact: true}).fill('a-file');
    await history.getByText('Not a folder', {exact: true}).waitFor();
    const bar = page.getByRole('region', {name: 'Unsaved changes'});
    assert.ok(await bar.getByRole('button', {name: 'Save', exact: true}).isDisabled());
    await history.getByLabel('Folder name', {exact: true}).fill('past/prompts');
    await history.getByText('Missing', {exact: true}).waitFor();
    const plan = page.getByRole('region', {name: 'What Save does'});
    await plan.getByText('Save creates the new folder.', {exact: true}).waitFor();
    await plan.getByText(/^At the restart NightAgent copies the past prompts/).waitFor();
    await shot('plan');
    await bar.getByRole('button', {name: 'Save', exact: true}).click();
    await page.getByText('Settings saved.', {exact: true}).waitFor();
    await access(path.join(share, 'past', 'prompts'));

    await boot();
    assert.deepEqual(await readdir(path.join(share, 'past', 'prompts', run)), ['1a-first.md']);
    await access(path.join(share, 'archive', run, '1a-first.md'));
    const kept = await api('history');
    assert.deepEqual(
      kept.body.items.map((item) => [item.run, item.prompt]),
      [[run, 'kept']],
    );
    await openFolders();
    await row('inbox').getByText(path.join(share, 'to do'), {exact: true}).waitFor();
    await row('archive')
      .getByText(path.join(share, 'past', 'prompts'), {exact: true})
      .waitFor();

    await page.setViewportSize({width: 390, height: 844});
    await row('inbox').getByRole('button', {name: 'Change Inbox', exact: true}).click();
    await fitsWidth('the section on a phone');
    await shot('phone');
    await row('inbox').getByRole('button', {name: 'Browse', exact: true}).click();
    await picker.getByRole('button', {name: 'Use this folder', exact: true}).waitFor();
    await fitsWidth('the picker on a phone');
    await page.keyboard.press('Escape');
    await picker.waitFor({state: 'detached'});

    await page.setViewportSize({width: 1280, height: 900});
    await boot({NIGHTAGENT_CONTAINER: 'docker'});
    await openFolders();
    await page.getByText('NightAgent runs in Docker.', {exact: true}).waitFor();
    await row('share').getByText('Outside the volume', {exact: true}).waitFor();
    await row('share')
      .getByText(/is not on a volume of the container/)
      .waitFor();
    await page.getByText('Where the files are on the Docker host', {exact: true}).click();
    await page.getByText(/docker compose up -d/).waitFor();
    await shot('container');

    assert.deepEqual(await readdir(outside), []);
    assert.deepEqual(errors, []);
    console.log('Folders: change, picker, save, restart, history, phone and container passed.');
  } catch (error) {
    await printPageState(page).catch(() => undefined);
    console.error(output.slice(-4000));
    throw error;
  } finally {
    await browser?.close();
    await stop();
    await rm(temp, {recursive: true, force: true});
    await rm(outside, {recursive: true, force: true});
  }
}

main().catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
