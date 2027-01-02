'use strict';

// One project against the real service: make it in Settings, open its page, edit it, meet a change made
// somewhere else, leave with unsaved text, lose its folder and find it again, and let NightAgent make an empty
// folder. At a desk and at a phone.

const assert = require('node:assert/strict');
const {spawn} = require('node:child_process');
const {
  mkdir,
  mkdtemp,
  readFile,
  realpath,
  rename,
  rm,
  stat,
  writeFile,
} = require('node:fs/promises');
const {tmpdir} = require('node:os');
const path = require('node:path');
const {launch} = require('./e2e-browser.cjs');
const {until: ask} = require('./e2e-locator.cjs');
const {printPageState} = require('./e2e-page-diagnostics.cjs');
const {allocatePorts} = require('./e2e-port.cjs');
const {DOCUMENTATION_SCREENSHOT_STYLE} = require('./e2e-screenshot-support.cjs');
const {checkWidth} = require('./e2e-shell-support.cjs');
const {limit} = require('./e2e-time.cjs');

const root = path.resolve(__dirname, '..');
const screenshots = process.env.NIGHTAGENT_SCREENSHOTS || '';
const sizes = [
  {width: 1440, height: 900},
  {width: 390, height: 844},
];
// The time limit that the project gives to its prompts, as text.
const promptLimit = '45m';
// It ends in a word that is wider than a phone.
const bigger = 'Sells small things, and a few big ones: ' + 'wardrobe'.repeat(12);
// The browser writes one line for each answer that is an error. These two are asked for.
const expectedConsole = /status of (412|404)\b/;

// The service may not answer yet, so an error is an answer to ask again after.
const until = (what, check) => ask(what, () => check().catch(() => false), limit(20000));

// What PUT takes: everything that can be edited, and no null.
function editable(project) {
  const {defaults, temporary} = project;
  const {max_retries: retries, ...rest} = defaults;
  return {
    name: project.name,
    path: project.path,
    description: project.description,
    context: project.context,
    decisions: project.decisions,
    defaults: retries === null ? rest : {...rest, max_retries: retries},
    one_at_a_time: project.one_at_a_time,
    ...(temporary ? {temporary} : {}),
  };
}

// What a finger presses at 390 px: the controls of the sheet when it is open, else of the page or the list.
const smallTargets = (page) =>
  page.evaluate(() => {
    const scope =
      document.querySelector('[role="dialog"][aria-label="Edit project"]') ||
      document.querySelector('[data-route="project"], [data-projects]');
    const inText = (element) =>
      [...element.parentElement.childNodes].some(
        (node) => node.nodeType === Node.TEXT_NODE && node.textContent.trim() !== '',
      );
    const pressed = (element) =>
      (element.matches('[type="radio"], [type="checkbox"]') &&
        (element.closest('label') || element.labels?.[0])) ||
      element;
    return [...scope.querySelectorAll('a, button, input:not([type="file"]), select, textarea')]
      .map(pressed)
      .filter((element) => element.checkVisibility({visibilityProperty: true}) && !inText(element))
      .map((element) => {
        const box = element.getBoundingClientRect();
        const text = element.getAttribute('aria-label') || element.textContent || '';
        return {
          name: text.trim().slice(0, 40),
          width: Math.round(box.width),
          height: Math.round(box.height),
        };
      })
      .filter((target) => target.width > 0 && (target.width < 44 || target.height < 44));
  });

// The sheet scrolls up and down only. A box of it that scrolls sideways is a fault, and so is one that cuts off
// what does not fit, except a title that ends in dots and what only a screen reader gets.
const sideways = (page) =>
  page.evaluate(() =>
    [...document.querySelectorAll('[role="dialog"] *, [role="dialog"]')]
      .filter(
        (element) =>
          ['auto', 'scroll', 'hidden'].includes(getComputedStyle(element).overflowX) &&
          getComputedStyle(element).textOverflow !== 'ellipsis' &&
          element.clientWidth > 1 &&
          element.scrollWidth > element.clientWidth + 1,
      )
      .map((element) => `${element.tagName}.${element.getAttribute('class') || ''}`),
  );

async function main() {
  const temp = await realpath(await mkdtemp(path.join(tmpdir(), 'nightagent-projects-')));
  const work = await realpath(await mkdtemp(path.join(tmpdir(), 'nightagent-shop-')));
  const [port] = await allocatePorts(1, {
    requested: [Number(process.env.NIGHTAGENT_E2E_PROJECTS_PORT || 0)],
  });
  const origin = `http://127.0.0.1:${port}`;
  let browser, child, page;
  let output = '';

  const api = async (endpoint, method = 'GET', body, headers = {}) => {
    const response = await fetch(`${origin}/api/${endpoint}`, {
      method,
      headers: {'Content-Type': 'application/json', ...headers},
      body: body && JSON.stringify(body),
    });
    return {
      status: response.status,
      body: await response.json(),
      tag: response.headers.get('ETag'),
    };
  };
  const stop = async () => {
    if (!child || child.exitCode !== null) return;
    const closed = new Promise((resolve) => child.once('close', resolve));
    child.kill('SIGTERM');
    await closed;
  };
  const boot = async () => {
    child = spawn(
      path.join(root, 'build', 'nightagent'),
      ['-config', path.join(temp, 'nightagent.yaml'), 'serve'],
      {cwd: temp, env: {...process.env, FAKE_CLAUDE_STATE: temp, NIGHTAGENT_CONTAINER: 'no'}},
    );
    for (const stream of [child.stdout, child.stderr])
      stream.on('data', (text) => (output += text));
    await until('the service', async () => (await fetch(origin + '/healthz')).ok);
  };

  const sheet = () => page.getByRole('dialog', {name: 'Edit project', exact: true});
  const shot = async (width, name) => {
    if (!screenshots) return;
    await mkdir(screenshots, {recursive: true});
    await page.screenshot({
      path: path.join(screenshots, `projects-${name}-${width}.png`),
      fullPage: true,
      style: DOCUMENTATION_SCREENSHOT_STYLE,
    });
  };
  // A state of the page or the sheet: nothing scrolls sideways, and at 390 px every control is big enough.
  const stands = async (width, what) => {
    await checkWidth(page, `${what} at ${width}px`);
    assert.deepEqual(await sideways(page), [], `${what} at ${width}px scrolls sideways`);
    if (width > 400) return;
    assert.deepEqual(
      await smallTargets(page),
      [],
      `${what} at ${width}px has targets below 44x44 px`,
    );
  };
  const hashIs = (hash) => page.waitForFunction((want) => location.hash === want, hash);
  const openSheet = async () => {
    await page.getByRole('button', {name: 'Edit', exact: true}).click();
    await sheet().waitFor();
  };
  const save = () => sheet().getByRole('button', {name: 'Save', exact: true}).click();
  const field = (label) => sheet().getByLabel(label, {exact: true});
  const choose = (name) => sheet().getByRole('radio', {name}).check();
  const stored = async (id) => (await api(`projects/${id}`)).body;

  async function scenario({width, height}) {
    await page.setViewportSize({width, height});
    const name = `Shop ${width}`;
    const folder = path.join(work, `shop-${width}`);
    await mkdir(path.join(folder, '.git'), {recursive: true});
    await writeFile(path.join(folder, 'README.md'), `The ${width} shop.\n`);
    await writeFile(path.join(folder, '.git', 'HEAD'), `ref: refs/heads/night/${width}\n`);
    const before = await readFile(path.join(folder, 'README.md'), 'utf8');

    // 1. Create it in Settings and open its page from the list.
    await page.goto('about:blank');
    await page.goto(origin + '/#settings/projects');
    await page.getByRole('button', {name: 'New project', exact: true}).click();
    const creating = page.getByRole('dialog', {name: 'New project', exact: true});
    await creating.getByLabel('Folder', {exact: true}).fill(folder);
    await creating.getByLabel('Name', {exact: true}).fill(name);
    await creating.getByLabel('Description, optional', {exact: true}).fill('Sells small things.');
    await creating.getByRole('button', {name: 'Create project', exact: true}).click();
    await creating.waitFor({state: 'detached'});
    const id = `shop-${width}`;
    await page.getByRole('link', {name, exact: true}).waitFor();
    await stands(width, 'the list');
    await page.getByRole('link', {name, exact: true}).click();
    await hashIs('#project/' + id);
    await page.getByRole('heading', {name, level: 1, exact: true}).waitFor();
    await until('the title', async () => (await page.title()) === `${id} · Settings · NightAgent`);
    await page.getByText(`On branch night/${width}`).waitFor();
    await stands(width, 'the page');
    await shot(width, 'page');

    // 2. Edit it: every kind of field, then see the page and the service agree.
    await openSheet();
    await field('Description, optional').fill(bigger);
    await choose(/^Loose/);
    await choose(/^A folder you choose/);
    await field('Context folder path').fill('docs/agent');
    await field('Time limit').fill(promptLimit);
    await field('Retries').fill('3');
    await field('Extra flags').fill('--one\n--two');
    await sheet().getByRole('switch', {name: 'One prompt at a time in this folder'}).click();
    await sheet().getByText('It changes nothing in a run.').waitFor();
    await stands(width, 'the sheet');
    await shot(width, 'sheet');
    await save();
    await sheet().waitFor({state: 'detached'});
    await page.getByText(bigger, {exact: true}).waitFor();
    for (const text of [promptLimit, '3', '--one', '--two', 'Several prompts at once'])
      await page.getByText(text, {exact: true}).waitFor();
    const edited = await stored(id);
    assert.deepEqual(
      [edited.name, edited.path, edited.description, edited.context, edited.decisions],
      [name, folder, bigger, 'docs/agent', 'loose'],
    );
    assert.deepEqual(edited.defaults, {
      model: '',
      timeout: promptLimit,
      max_retries: 3,
      extra_args: ['--one', '--two'],
    });
    assert.equal(edited.one_at_a_time, false);

    // 3. Someone else changes the name and the model while the sheet is open.
    await openSheet();
    await field('Description, optional').fill('Typed here.');
    const current = await api(`projects/${id}`);
    const other = editable(current.body);
    other.name = `Other ${width}`;
    other.defaults = {...other.defaults, model: 'other-model'};
    const put = await api(`projects/${id}`, 'PUT', other, {'If-Match': current.tag});
    assert.equal(put.status, 200, JSON.stringify(put.body));
    await save();
    const alert = sheet()
      .getByRole('alert')
      .filter({hasText: 'This project was changed somewhere else.'});
    await alert.waitFor();
    assert.equal(await field('Description, optional').inputValue(), 'Typed here.');
    assert.equal((await stored(id)).description, edited.description);
    await stands(width, 'the conflict');
    await shot(width, 'conflict');
    await sheet().getByRole('button', {name: 'Read again', exact: true}).click();
    await alert.waitFor({state: 'detached'});
    assert.equal(await field('Name').inputValue(), `Other ${width}`);
    assert.equal(await field('Description, optional').inputValue(), 'Typed here.');
    await save();
    await sheet().waitFor({state: 'detached'});
    const merged = await stored(id);
    assert.deepEqual(
      [merged.name, merged.description, merged.defaults.model],
      [`Other ${width}`, 'Typed here.', 'other-model'],
    );

    // 4. Unsaved text asks before it goes.
    await openSheet();
    await field('Description, optional').fill('Not kept.');
    await page.keyboard.press('Escape');
    const discard = page.getByRole('alertdialog', {name: 'Discard what you typed?', exact: true});
    await discard.waitFor();
    await discard.getByRole('button', {name: 'Keep editing', exact: true}).click();
    await discard.waitFor({state: 'detached'});
    assert.equal(await field('Description, optional').inputValue(), 'Not kept.');
    await page.keyboard.press('Escape');
    await discard.getByRole('button', {name: 'Discard', exact: true}).click();
    await sheet().waitFor({state: 'detached'});
    assert.equal((await stored(id)).description, 'Typed here.');

    // 5. The folder is gone: the name can still be changed, and the page follows when it is back.
    const away = folder + '-away';
    await rename(folder, away);
    await page.goto('about:blank');
    await page.goto(`${origin}/#project/${id}`);
    await page.getByText('The folder is not there.', {exact: true}).waitFor();
    await stands(width, 'the page with a missing folder');
    await shot(width, 'missing');
    await openSheet();
    await field('Name').fill(`Gone ${width}`);
    await stands(width, 'the sheet with a missing folder');
    await save();
    await sheet().waitFor({state: 'detached'});
    await page.getByRole('heading', {name: `Gone ${width}`, level: 1, exact: true}).waitFor();
    await rename(away, folder);
    await page.getByRole('button', {name: 'Look again', exact: true}).click();
    await page.getByText('The folder is not there.', {exact: true}).waitFor({state: 'detached'});
    // The note of the save has a button OK, so the word is looked for on the page itself.
    await page.locator('[data-route="project"]').getByText('OK', {exact: true}).waitFor();
    assert.equal(await readFile(path.join(folder, 'README.md'), 'utf8'), before);

    // 6. The address bar: a reload shows the page, a project that is not there says so.
    await page.reload();
    await page.getByRole('heading', {name: `Gone ${width}`, level: 1, exact: true}).waitFor();
    await page.goto('about:blank');
    await page.goto(origin + '/#project/none-such');
    await page.getByText('There is no project none-such.', {exact: true}).waitFor();

    // 7. A new empty folder: NightAgent makes it, and the row says OK.
    const fresh = `Fresh ${width}`;
    await page.goto('about:blank');
    await page.goto(origin + '/#settings/projects');
    await page.getByRole('button', {name: 'New project', exact: true}).click();
    const making = page.getByRole('dialog', {name: 'New project', exact: true});
    await making.getByRole('radio', {name: /A new empty folder/}).check();
    await making.getByLabel('Name', {exact: true}).fill(fresh);
    await making.getByRole('button', {name: 'Create project', exact: true}).click();
    await making.waitFor({state: 'detached'});
    const row = page.getByRole('row', {name: new RegExp(fresh)});
    await row.getByText('OK', {exact: true}).waitFor();
    const made = (await stored(`fresh-${width}`)).path;
    assert.ok(made.endsWith('/work'), `the folder is ${made}`);
    await row.getByText(made, {exact: true}).waitFor();
    assert.ok((await stat(made)).isDirectory(), `${made} is not on the disk`);
    await stands(width, 'the list with a new empty folder');
  }

  try {
    await writeFile(
      path.join(temp, 'nightagent.yaml'),
      JSON.stringify({
        schedule: {days: [], stop_after: '', timezone: 'UTC'},
        harness: {command: [path.join(root, 'build', 'fake-claude'), '-p', '{prompt}']},
        server: {bind: '127.0.0.1', port},
      }),
    );
    await boot();
    browser = await launch();
    const errors = [];
    page = await (await browser.newContext({viewport: sizes[0]})).newPage();
    page.setDefaultTimeout(limit(15000));
    page.on('pageerror', (error) => errors.push('page error: ' + error));
    page.on('console', (message) => {
      if (message.type() === 'error' && !expectedConsole.test(message.text()))
        errors.push('console error: ' + message.text());
    });
    for (const size of sizes) await scenario(size);
    assert.deepEqual(errors, []);
    console.log(
      'Projects: create, edit, conflict, discard, missing folder, reload and a new empty folder passed at 1440 and 390 px.',
    );
  } catch (error) {
    await printPageState(page).catch(() => undefined);
    console.error(output.slice(-4000));
    throw error;
  } finally {
    await browser?.close();
    await stop();
    await rm(temp, {recursive: true, force: true});
    await rm(work, {recursive: true, force: true});
  }
}

main().catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
