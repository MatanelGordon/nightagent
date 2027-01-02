'use strict';

const assert = require('node:assert/strict');
const {mkdir, mkdtemp, realpath, rename, rm} = require('node:fs/promises');
const {tmpdir} = require('node:os');
const path = require('node:path');
const {atRest, until} = require('./e2e-locator.cjs');
const {checkCanvas} = require('./e2e-screenshot-support.cjs');
const {dailySchedule, opening, withService} = require('./e2e-schedule-support.cjs');
const {launch} = require('./e2e-browser.cjs');

const screenshots = process.env.NIGHTAGENT_SCREENSHOTS || '';
const firstPort = Number(process.env.NIGHTAGENT_E2E_SCHEDULE_PORT || 18380);

async function runCase(browser, basePath, port) {
  const viewport = {width: 1440, height: 1000};
  // One moment decides the working hours and what the pages say of them.
  const now = new Date();
  const options = {basePath, port, schedule: dailySchedule(now), viewport};
  await withService(browser, options, async ({context, host, app, api}) => {
    const errors = [];
    const external = [];
    context.on('request', (request) => {
      if (!request.url().startsWith(host + '/') && !request.url().startsWith('data:'))
        external.push(request.url());
    });
    const page = await context.newPage();
    page.on('pageerror', (error) => errors.push(String(error)));
    page.on('console', (message) => {
      if (message.type() === 'error' && !/status of (409|412)/.test(message.text()))
        errors.push(message.text());
    });
    const queueRequest = (method, data) => context.request.fetch(api + '/queue', {method, data});
    const queueState = async () => await (await context.request.get(api + '/queue')).json();

    const seed = await queueRequest('POST', {
      name: 'baseline.md',
      content: '# Baseline\n\nAn existing chain.',
      new_chain: true,
    });
    assert.equal(seed.status(), 201, 'could not seed a baseline chain under ' + (basePath || '/'));
    // The working hours of this service are closed, so what is added here waits for them.
    const atTheOpening = `Starts ${opening(now).text}, when working hours begin.`;
    const chain = page.getByRole('tab', {name: /^Queue/});
    const whenItStarts = page.getByRole('status', {name: 'When it starts'});
    const addPrompt = page.getByRole('button', {name: 'Add to queue', exact: true});
    await page.goto(app + '#prompts');
    await page.getByRole('button', {name: /Details .* baseline\.md/}).waitFor();
    assert.equal(await chain.getAttribute('aria-selected'), 'true');

    async function openUpload(name, content) {
      await page
        .locator('header')
        .first()
        .getByRole('link', {name: 'Add a prompt', exact: true})
        .click();
      await page.getByRole('heading', {name: 'Add a prompt'}).waitFor();
      await page.getByRole('button', {name: 'Upload', exact: true}).click();
      await page.getByText('Drop a Markdown file here').waitFor();
      await page
        .getByLabel('Choose a Markdown file')
        .setInputFiles({name, mimeType: 'text/markdown', buffer: Buffer.from(content)});
    }
    // The page says when the prompt starts before it is added, and the same afterwards.
    async function add(name, starts = atTheOpening) {
      await whenItStarts.filter({hasText: starts}).waitFor();
      const sentence = (await whenItStarts.innerText()).trim();
      await addPrompt.click();
      await page
        .getByRole('region', {name: 'Notices'})
        .getByText(`${name} was added. ${sentence}`, {exact: true})
        .waitFor();
      await page
        .getByRole('button', {name: new RegExp('Details .* ' + name.replace('.', '\\.'))})
        .waitFor();
    }

    await openUpload('right-now.md', '# Right now\n\nRun only this file.');
    const immediateResponse = page.waitForResponse(
      (reply) => reply.url().endsWith('/api/runs') && reply.request().method() === 'POST',
    );
    await page.getByRole('radio', {name: 'Run now', exact: true}).check();
    await page.getByRole('button', {name: 'Run now', exact: true}).click();
    const immediate = await (await immediateResponse).json();
    await page.getByRole('heading', {name: immediate.id, exact: true}).waitFor();
    await until('the run ' + immediate.id + ' to end every step', () =>
      page.evaluate(
        async ({endpoint, id}) => {
          const response = await fetch(endpoint + '/status?limit=5');
          const status = await response.json();
          const run = status.runs?.find((item) => item.id === id);
          return (
            run?.finished &&
            run.steps?.every((step) => !['queued', 'running'].includes(step.status))
          );
        },
        {endpoint: api, id: immediate.id},
      ),
    );
    const immediateRun = (
      await (await context.request.get(api + '/status?limit=5')).json()
    ).runs.find((run) => run.id === immediate.id);
    assert.ok(immediateRun, 'the immediate run disappeared from status');
    assert.deepEqual(
      immediateRun.steps.map((step) => step.name),
      ['right-now.md'],
    );
    const afterImmediate = await queueState();
    assert.deepEqual(
      afterImmediate.entries.map((entry) => entry.name),
      ['baseline.md'],
    );
    await page.goto(app + '#prompts');
    await page.getByRole('button', {name: /Details .* baseline\.md/}).waitFor();

    const whatItWaitsFor = page.getByRole('status', {name: 'What it waits for'});
    await openUpload('first.md', '# First\n\nA new chain.');
    await whatItWaitsFor.filter({hasText: 'Waits for nothing.'}).waitFor();
    await add('first.md');

    await openUpload('second.md', '# Second\n\nContinue first.');
    const pickFirst = page.getByRole('button', {name: /^Run after .* first\.md$/});
    await pickFirst.click();
    assert.equal(await pickFirst.getAttribute('aria-pressed'), 'true');
    assert.equal((await pickFirst.innerText()).trim(), 'Picked');
    await add('second.md', /^Starts after \S+ first\.md\.$/);

    await page.setViewportSize({width: 390, height: 844});
    await openUpload('join.md', '# Join\n\nCombine both answers.');
    await page.getByRole('button', {name: /Run after .* baseline\.md/}).click();
    await page.getByRole('button', {name: /Run after .* second\.md/}).click();
    await whatItWaitsFor.filter({hasText: /A join\. It waits for/}).waitFor();
    await whatItWaitsFor
      .filter({hasText: /new session given every one of their answers/})
      .waitFor();
    await add('join.md', /^Starts after \S+ baseline\.md and \S+ second\.md\.$/);
    assert.ok(
      await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth),
      'Add phone list overflowed under ' + (basePath || '/'),
    );

    let current = await queueState();
    const join = current.entries.find((entry) => entry.name === 'join.md');
    assert.equal(join.after.length, 2, 'the UI did not create a two-parent join');

    await page.setViewportSize({width: 1440, height: 1000});
    await page.reload();
    await page.locator('[data-flow-canvas]').waitFor();
    await page.waitForFunction(
      (expected) => document.querySelectorAll('.svelte-flow__edge').length === expected,
      join.after.length + 1,
    );
    await checkCanvas(page, page.locator('[data-flow-canvas]'), 'chain-1280');
    await page.setViewportSize({width: 1440, height: 480});
    const canvas = page.locator('[data-flow-canvas]');
    await canvas.hover({position: {x: 150, y: 80}});
    const beforeWheel = await page.evaluate(() => window.scrollY);
    const viewport = canvas.locator('.svelte-flow__viewport');
    const beforeZoom = await atRest('the canvas zoom', () => viewport.getAttribute('style'));
    await page.mouse.wheel(0, 180);
    await page.waitForFunction((before) => window.scrollY > before, beforeWheel);
    assert.equal(
      await viewport.getAttribute('style'),
      beforeZoom,
      'ordinary wheel zoomed the canvas',
    );
    await canvas.hover({position: {x: 150, y: 80}});
    await page.keyboard.down('Control');
    try {
      await page.mouse.wheel(0, -180);
      await until(
        'modifier wheel zoom',
        async () => (await viewport.getAttribute('style')) !== beforeZoom,
      );
    } finally {
      await page.keyboard.up('Control');
    }
    await page.setViewportSize({width: 1440, height: 1000});
    await page.reload();
    await canvas.waitFor();
    await page.getByRole('button', {name: `Details ${join.label} join.md`}).click();
    const detail = page.getByRole('dialog', {name: `${join.label} join.md`});
    await detail.getByLabel('Prompt text').fill('# Join edited\n\nCombine the answers carefully.');
    await detail.getByLabel('File name').fill('join-renamed.md');

    const changed = await queueRequest('POST', {
      name: 'intervening.md',
      content: '# Intervening\n\nChange the revision.',
      new_chain: true,
    });
    assert.equal(changed.status(), 201, 'could not change the chain between reads');
    await detail.getByRole('button', {name: 'Save changes'}).click();
    await detail
      .getByRole('alert')
      .getByText(/The queue changed while you were/)
      .waitFor();
    await page.waitForFunction(
      (element) => element.value === 'join-renamed.md',
      await detail.getByLabel('File name').elementHandle(),
    );
    await detail.getByRole('button', {name: 'Save changes'}).click();
    await until('join-renamed.md in the chain', () =>
      page.evaluate(
        async (endpoint) =>
          (await (await fetch(endpoint)).json()).entries.some(
            (entry) => entry.name === 'join-renamed.md',
          ),
        api + '/queue',
      ),
    );

    const renamedDetail = page.getByRole('dialog', {name: `${join.label} join-renamed.md`});
    await renamedDetail.getByRole('button', {name: 'Remove from the queue'}).click();
    const confirmation = renamedDetail.getByRole('alertdialog', {name: 'Remove join-renamed.md?'});
    await confirmation
      .getByText(/The steps after it will wait for what this one waited for/)
      .waitFor();
    await confirmation.getByRole('button', {name: 'Remove prompt'}).click();
    await renamedDetail.waitFor({state: 'detached'});
    current = await queueState();
    assert.equal(
      current.entries.some((entry) => entry.name === 'join-renamed.md'),
      false,
      'the removed prompt is still in the chain',
    );
    assert.ok(
      await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth),
      'The chain overflowed on a desktop under ' + (basePath || '/'),
    );
    assert.deepEqual(external, []);
    assert.deepEqual(errors, []);
  });
}

// Where a prompt works: picked in Add a prompt, where the text stays as it is, and in the editor of a schedule,
// where only the project key of its text changes. At a desk and at a phone.
async function runPickers(browser, port) {
  const folders = await realpath(await mkdtemp(path.join(tmpdir(), 'nightagent-pickers-')));
  const shop = path.join(folders, 'shop');
  await mkdir(shop);
  const options = {
    basePath: '',
    port,
    schedule: dailySchedule(),
    viewport: {width: 1440, height: 1000},
    more: {recurring: {enabled: true}},
  };
  try {
    await withService(browser, options, async ({context, app, api}) => {
      const errors = [];
      const page = await context.newPage();
      page.on('pageerror', (error) => errors.push(String(error)));
      page.on('console', (message) => {
        if (message.type() === 'error') errors.push(message.text());
      });
      const read = async (address) => await (await context.request.get(api + address)).json();
      const fits = async (what) =>
        assert.ok(
          await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth),
          what + ' is wider than the page',
        );
      const picture = async (name) => {
        if (screenshots) await page.screenshot({path: path.join(screenshots, name + '.png')});
      };
      const where = page.getByLabel('Where it works');

      for (const [size, viewport] of [
        ['desktop', {width: 1440, height: 1000}],
        ['phone', {width: 390, height: 844}],
      ]) {
        const first = size === 'desktop';
        await page.setViewportSize(viewport);
        await page.goto(app + '#prompts/add');
        await page.getByRole('heading', {name: 'Add a prompt'}).waitFor();
        const text = '---\n# mine\nmodel: opus\noutput_dir: /srv/reports\n---\nWork in the shop.';
        await page.getByLabel('Name', {exact: true}).fill(size);
        await page.getByLabel('Prompt text').fill(text);
        await where.waitFor();
        assert.equal(await where.locator('option:checked').innerText(), 'None: plain folder');

        if (first) {
          // No project exists yet: the picker makes the first one, and picks it.
          await page.getByRole('button', {name: 'New project…'}).click();
          const sheet = page.getByRole('dialog', {name: 'New project'});
          await sheet.getByLabel('Folder', {exact: true}).fill(shop);
          await sheet.getByLabel('Name', {exact: true}).fill('Web shop');
          await sheet.getByRole('button', {name: 'Create project'}).click();
          await sheet.waitFor({state: 'detached'});
        } else {
          // Escape closes the sheet and not the page below it.
          await page.getByRole('button', {name: 'New project…'}).click();
          const sheet = page.getByRole('dialog', {name: 'New project'});
          await sheet.waitFor();
          await page.keyboard.press('Escape');
          await sheet.waitFor({state: 'detached'});
          await where.selectOption({label: 'Web shop'});
        }
        await until(
          'the project to be picked',
          async () => (await where.inputValue()) === 'id:web-shop',
        );
        await page.getByText('has no effect with a project').waitFor();
        await page.getByText(/Save draft and Put back do not keep it/).waitFor();
        await fits('Add a prompt at ' + size);
        await picture('picker-add-' + size);

        // A folder that is away is a warning of the check, and no refusal.
        await rename(shop, shop + '-away');
        await where.selectOption('none');
        await where.selectOption('id:web-shop');
        await page.getByText(/The project web-shop cannot be used now/).waitFor();
        await fits('The warning at ' + size);
        await picture('picker-warning-' + size);
        await rename(shop + '-away', shop);
        await where.selectOption('none');
        // The warning goes as soon as something is picked, so the answer itself is what says that there is none.
        const checked = page.waitForResponse((response) => {
          const sent = response.request();
          if (sent.method() !== 'POST' || !response.url().endsWith('/api/queue')) return false;
          const body = sent.postDataJSON();
          return body.dry_run === true && body.project?.id === 'web-shop';
        });
        await where.selectOption('id:web-shop');
        assert.deepEqual((await (await checked).json()).warnings ?? [], []);
        await page
          .getByText(/The project web-shop cannot be used now/)
          .waitFor({state: 'detached'});

        const add = page.getByRole('button', {name: 'Add to queue', exact: true});
        await until('the prompt to be ready', () => add.isEnabled());
        await add.click();
        await page
          .getByRole('region', {name: 'Notices'})
          .getByText(size + '.md was added.')
          .waitFor();
        const entry = (await read('/queue')).entries.find((item) => item.name === size + '.md');
        assert.deepEqual(entry.project, {use: 'project', id: 'web-shop'});
        assert.equal(
          (await read('/queue/' + entry.id)).content,
          text,
          'the choice changed the text',
        );

        // The schedule: only the one line of the front matter is new.
        const name = 'Shop ' + size;
        await page.goto(app + '#schedules/new');
        await page.getByLabel('Name', {exact: true}).fill(name);
        const plain =
          '---\n# who: the night team\nmodel:   opus # the big one\n---\nCheck the shop.';
        const prompt = page.getByLabel('Prompt', {exact: true});
        await prompt.fill(plain);
        await where.selectOption({label: 'Web shop'});
        const named = plain.replace('\n---\nCheck', '\nproject: web-shop\n---\nCheck');
        assert.equal(await prompt.inputValue(), named);
        await fits('The schedule editor at ' + size);
        await where.scrollIntoViewIfNeeded();
        await picture('picker-schedule-' + size);
        await page.getByRole('button', {name: 'Create schedule'}).click();
        const id = 'shop-' + size;
        await page.waitForURL(new RegExp('#schedules/' + id + '$'));
        const saved = await read('/schedules/' + id);
        assert.equal(saved.prompt, named);
        assert.ok(
          !JSON.stringify(saved.settings).includes('project'),
          'the settings name the project',
        );

        await page.goto(app + '#schedules');
        await page.getByRole('link', {name: 'Web shop'}).first().waitFor();
        await fits('Schedules at ' + size);
        await picture('picker-schedules-' + size);

        await page.goto(app + '#schedules/' + id + '/edit');
        await until(
          'the schedule to name its project',
          async () => (await where.inputValue()) === 'id:web-shop',
        );
        await where.selectOption('none');
        assert.equal(await prompt.inputValue(), plain);
        await page.getByRole('button', {name: 'Save', exact: true}).click();
        await page.waitForURL(new RegExp('#schedules/' + id + '$'));
        assert.equal((await read('/schedules/' + id)).prompt, plain);
      }
      assert.deepEqual(errors, []);
    });
  } finally {
    await rm(folders, {recursive: true, force: true});
  }
}

async function main() {
  const browser = await launch();
  try {
    await runPickers(browser, firstPort + 2);
    await runCase(browser, '', firstPort);
    await runCase(browser, '/night', firstPort + 1);
    console.log(
      'Adding prompts, with and without a project, passed in the browser under / and /night/.',
    );
  } finally {
    await browser.close();
  }
}

main().catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
