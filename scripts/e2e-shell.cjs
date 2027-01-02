'use strict';

const assert = require('node:assert/strict');
const {spawn} = require('node:child_process');
const {mkdir, mkdtemp, rm, writeFile} = require('node:fs/promises');
const {tmpdir} = require('node:os');
const path = require('node:path');
const {launch} = require('./e2e-browser.cjs');
const {atRest, expectCount, until} = require('./e2e-locator.cjs');
const {checkWidth, timeoutFrom, timeoutMessage} = require('./e2e-shell-support.cjs');
const {endsWithin, limit} = require('./e2e-time.cjs');
const {moreAction} = require('./e2e-step-actions.cjs');

const root = path.resolve(__dirname, '..');
const timeout = timeoutFrom(process.env.NIGHTAGENT_E2E_TIMEOUT_MS);
const appPolicy =
  "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; font-src 'self' data:; img-src 'self' data:; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'";
const routes = [
  ['', 'prompts', 'Prompts'],
  // Tonight is gone: its old address leads to Prompts. An unknown one says that no page is there.
  ['#tonight', 'prompts', 'Prompts'],
  ['#runs', 'runs', 'Runs'],
  ['#runs?filter=failed', 'runs', 'Runs'],
  ['#runs/prompts', 'runs', 'Runs'],
  ['#runs/prompts?q=budget&status=failed', 'runs', 'Runs'],
  ['#run/2026-12-21_2239', 'run', 'Run'],
  ['#step/2026-12-21_2239/1a-budget.md', 'step', 'Step'],
  ['#step/2026-12-21_2239/1a-budget.md/rerun', 'step', 'Step'],
  ['#report/2026-12-21_2239/1a-budget.md', 'report', 'Report'],
  ['#page/2026-12-21_2239/1a-budget.md', 'page', 'Page'],
  ['#raw/2026-12-21_2239/1a-budget.md', 'step', 'Step'],
  ['#night/2026-12-21_2239', 'night', 'Run summary'],
  // Reports and History are gone: their old addresses lead to Runs, see `moved`.
  ['#responses', 'runs', 'Runs'],
  ['#prompts', 'prompts', 'Prompts'],
  ['#prompts/chain', 'prompts', 'Prompts'],
  ['#prompts/queue', 'prompts', 'Prompts'],
  ['#prompts/waiting', 'prompts', 'Prompts'],
  ['#prompts/history', 'runs', 'Runs'],
  ['#prompts/add', 'prompts', 'Prompts'],
  ['#schedules', 'schedules', 'Schedules'],
  ['#schedules/new', 'schedule-new', 'New schedule'],
  ['#schedules/shell', 'schedule', 'Schedule', 'Shell browser check'],
  ['#schedules/shell/edit', 'schedule-edit', 'Edit schedule', 'Edit Shell browser check'],
  ['#settings/projects', 'settings', 'Settings'],
  ['#settings', 'settings', 'Settings'],
  ['#settings/sources', 'settings', 'Settings'],
  ['#settings/models', 'settings', 'Settings'],
  ['#settings/models/canvas', 'settings', 'Settings'],
  ['#settings/mcp', 'settings', 'Settings'],
  ['#activity', 'logs', 'Activity'],
  ['#activity/run/2026-12-21_2239', 'logs-run', 'Activity'],
  ['#activity/step/2026-12-21_2239/1a-budget.md', 'logs-step', 'Activity'],
  ['#unknown/address', 'not-found', 'Page not found'],
];
// An old address and what stands in the address bar once its page is shown.
// The addresses that name a run are checked with a real one in e2e-history.cjs.
const moved = [
  ['#responses', '#runs'],
  ['#prompts/history', '#runs/prompts'],
  ['#projects', '#settings/projects'],
  ['#logs?range=hour', '#activity?range=hour'],
];
const sleep = (milliseconds) => new Promise((resolve) => setTimeout(resolve, milliseconds));

async function healthy(child, endpoint, output) {
  const deadline = Date.now() + timeout;
  let last = 'no response received';
  while (Date.now() < deadline) {
    if (child.exitCode !== null) throw new Error(output());
    try {
      const response = await fetch(endpoint);
      if (response.ok) return;
      last = `last health response: ${response.status} ${response.statusText}`;
    } catch (error) {
      last = `last health error: ${error instanceof Error ? error.message : String(error)}`;
    }
    await sleep(100);
  }
  throw new Error(
    timeoutMessage(
      `the service at ${endpoint}`,
      timeout,
      `${last}\nservice output:\n${output() || '(none)'}`,
    ),
  );
}

const navigation = [
  ['#runs', 'runs', 'Runs'],
  ['#activity', 'logs', 'Activity'],
  ['#schedules', 'schedules', 'Schedules'],
  ['#settings', 'settings', 'Settings'],
  ['#prompts', 'prompts', 'Prompts'],
];
const chunk = (name) => new RegExp(`/assets/${name}-[^/]+\\.js$`);
const shownPage = (page) =>
  page.evaluate(() => [
    document.querySelector('[data-route]')?.getAttribute('data-route'),
    document.querySelector('[data-page-title]')?.textContent,
    document.title,
  ]);

// What a finger presses at 390 px: every visible link and button that does not stand inside running text, with
// its size when it is smaller than 44 by 44 px. A link in a sentence is left out: it is as high as its line.
async function smallTargets(page) {
  return page.evaluate(() => {
    const inText = (element) =>
      [...element.parentElement.childNodes].some(
        (node) => node.nodeType === Node.TEXT_NODE && node.textContent.trim() !== '',
      );
    // A field counts as well: a checkbox or a radio button is pressed on its label, so it has the size of that.
    // A file field is left out: it is hidden, and the button that opens it is measured.
    const pressed = (element) =>
      (element.matches('[type="checkbox"], [type="radio"]') &&
        (element.closest('label') || element.labels?.[0])) ||
      element;
    return [...document.querySelectorAll('a, button, input:not([type="file"]), select, textarea')]
      .map(pressed)
      .filter((element) => element.checkVisibility({visibilityProperty: true}) && !inText(element))
      .map((element) => {
        // A link that covers its row or its card with ::after is pressed anywhere on it: its size is the size of what it covers.
        const cover = getComputedStyle(element, '::after');
        const covers =
          cover.position === 'absolute' &&
          [cover.top, cover.right, cover.bottom, cover.left].every((side) => side === '0px');
        const held =
          covers && getComputedStyle(element).position === 'static'
            ? element.offsetParent
            : element;
        const box = (held || element).getBoundingClientRect();
        const text = element.getAttribute('aria-label') || element.textContent || '';
        return {
          name: text.trim().slice(0, 40),
          tag: element.tagName.toLowerCase(),
          width: Math.round(box.width),
          height: Math.round(box.height),
        };
      })
      .filter((target) => target.width > 0 && (target.width < 44 || target.height < 44));
  });
}

// Every target is 44 by 44 px or more: a smaller one is printed with its size and fails the test.
async function reportTargets(page, name) {
  const small = await smallTargets(page);
  console.log(`Targets below 44x44 px on ${name}: ${small.length}`);
  for (const target of small)
    console.log(`  ${target.tag} "${target.name}" ${target.width}x${target.height}`);
  assert.equal(small.length, 0, `${small.length} targets are below 44x44 px on ${name}`);
}

// Pages are fetched when they are opened: the first visit downloads the Prompts page only, the others follow
// when the browser is idle, and a page that cannot be fetched says so and leaves the navigation working.
async function checkLazyPages(context, address, label) {
  const page = await context.newPage();
  page.setDefaultTimeout(timeout);
  // What had been downloaded at the moment the first page stood there, before the browser was idle.
  await page.addInitScript(() => {
    new MutationObserver((_, observer) => {
      if (!document.querySelector('[data-route="prompts"]')) return;
      observer.disconnect();
      window.__nightagentFirstLoad = performance
        .getEntriesByType('resource')
        .map((entry) => entry.name);
    }).observe(document, {childList: true, subtree: true});
  });
  await page.goto(address);
  const first = await until(`${label} the first page to be shown`, () =>
    page.evaluate(() => window.__nightagentFirstLoad),
  );
  assert.ok(
    first.some((url) => chunk('PromptsPage').test(url)),
    `${label} Prompts has no chunk of its own`,
  );
  for (const name of ['SettingsPage', 'LogsPage'])
    assert.ok(
      !first.some((url) => chunk(name).test(url)),
      `${label} the first visit downloaded ${name}`,
    );
  await until(`${label} the other pages to be fetched ahead`, async () => {
    const urls = await page.evaluate(() =>
      performance.getEntriesByType('resource').map((entry) => entry.name),
    );
    return ['SettingsPage', 'LogsPage'].every((name) => urls.some((url) => chunk(name).test(url)));
  });
  for (const [href, route, title] of navigation) {
    await page.locator(`a.rail-link[href="${href}"]`).click();
    assert.deepEqual(
      await atRest(`${label} ${href} from the navigation`, async () => {
        const shown = await shownPage(page);
        return shown[0] === route && shown;
      }),
      [route, title, `${title} · NightAgent`],
    );
  }
  await page.close();

  const broken = await context.newPage();
  broken.setDefaultTimeout(timeout);
  await broken.route(chunk('SettingsPage'), (route) => route.abort());
  await broken.goto(address);
  await broken.locator('[data-route="prompts"]').waitFor({state: 'attached'});
  await broken.locator('a.rail-link[href="#settings"]').click();
  await broken.getByRole('heading', {name: 'This page could not load', exact: true}).waitFor();
  assert.equal(
    await broken.title(),
    'Settings · NightAgent',
    `${label} a failed page kept the old title`,
  );
  await broken.locator('a.rail-link[href="#runs"]').click();
  await broken.locator('[data-route="runs"]').waitFor({state: 'attached'});
  await broken.locator('a.rail-link[href="#settings"]').click();
  const reload = broken.getByRole('button', {name: 'Reload the page', exact: true});
  await reload.waitFor();
  await broken.unroute(chunk('SettingsPage'));
  await reload.click();
  await broken.locator('[data-route="settings"]').waitFor({state: 'attached'});
  await broken.close();
}

async function checkBase(browser, temp, port, basePath) {
  const origin = 'http://127.0.0.1:' + port;
  const address = origin + (basePath ? basePath + '/' : '/');
  const config = path.join(temp, `nightagent-${port}.yaml`);
  const share = path.join(temp, `share-${port}`);
  await mkdir(path.join(share, 'inbox'), {recursive: true});
  await writeFile(
    path.join(share, 'inbox', '1a-shell.md'),
    'Exercise Run again in the browser suite.',
  );
  await writeFile(
    config,
    JSON.stringify({
      schedule: {days: [], stop_after: ''},
      budget: {max_retries: 0},
      folders: {share},
      harness: {command: [path.join(root, 'build', 'fake-claude'), '-p', '{prompt}']},
      server: {bind: '127.0.0.1', port, base_path: basePath},
    }),
  );
  let text = '';
  const child = spawn(path.join(root, 'build', 'nightagent'), ['-config', config, 'serve'], {
    cwd: root,
    stdio: ['ignore', 'pipe', 'pipe'],
  });
  child.stdout.on('data', (chunk) => {
    text += chunk;
  });
  child.stderr.on('data', (chunk) => {
    text += chunk;
  });
  const output = () => text;
  try {
    await healthy(child, origin + '/healthz', output);
    const created = await fetch(address + 'api/schedules', {
      method: 'POST',
      headers: {'Content-Type': 'application/json'},
      body: JSON.stringify({
        id: 'shell',
        prompt: 'Exercise the schedule pages without starting a run.',
        settings: {
          version: 1,
          name: 'Shell browser check',
          enabled: false,
          timezone: 'UTC',
          schedule: {type: 'daily', at: '09:00'},
        },
      }),
    });
    assert.equal(created.status, 201, `${basePath || '/'} could not create the shell schedule`);
    assert.equal(
      (await created.json()).id,
      'shell',
      `${basePath || '/'} created the wrong schedule`,
    );
    const response = await fetch(address);
    assert.equal(response.status, 200, address + ' did not serve the shell');
    assert.equal(
      response.headers.get('content-security-policy'),
      appPolicy,
      address + ' did not use the app CSP',
    );
    assert.equal(response.headers.get('cache-control'), 'no-cache', address + ' cached index.html');

    const context = await browser.newContext({viewport: {width: 1440, height: 900}});
    const failures = [];
    context.on('request', (request) => {
      const requestURL = request.url();
      if (!requestURL.startsWith(origin + '/') && !requestURL.startsWith('data:'))
        failures.push('outside request: ' + requestURL);
    });
    context.on('response', (response) => {
      if (response.status() >= 400)
        failures.push(`${response.status()} response: ${response.url()}`);
    });
    const page = await context.newPage();
    page.setDefaultTimeout(timeout);
    page.on('pageerror', (error) => failures.push('page error: ' + error));
    page.on('console', (message) => {
      if (message.type() === 'error') failures.push('console error: ' + message.text());
    });
    await page.addInitScript(() => {
      window.__nightagentCSP = [];
      document.addEventListener('securitypolicyviolation', (event) => {
        window.__nightagentCSP.push(`${event.violatedDirective}: ${event.blockedURI}`);
      });
    });

    for (const width of [1440, 390, 320]) {
      await page.setViewportSize({width, height: width < 620 ? 844 : 900});
      let pageOrigin;
      for (const [hash, route, title, heading] of routes) {
        await page.goto(address + hash, {waitUntil: 'networkidle'});
        await page
          .locator(`[data-route="${route}"]:not([aria-busy="true"])`)
          .waitFor({state: 'attached'});
        if (heading) await page.getByRole('heading', {name: heading, exact: true}).waitFor();
        assert.equal(
          await page.locator('[data-page-title]').innerText(),
          // The bar names a step, its report and its page by the step, a run by its id; the others by the route table.
          ['step', 'report', 'page'].includes(route)
            ? decodeURIComponent(hash.split('/')[2])
            : route === 'run'
              ? decodeURIComponent(hash.split('/')[1])
              : title,
          `${basePath || '/'} ${hash || '(empty)'}`,
        );
        assert.equal(
          await page.title(),
          // A page of a run names the run, a page of a step the step before it; a viewer says what it shows.
          ['run', 'night'].includes(route)
            ? `${hash.split('/')[1]} · Runs · NightAgent`
            : ['step', 'report', 'page'].includes(route)
              ? [hash.split('/')[2], ...(route === 'step' ? [] : [title]), hash.split('/')[1]].join(
                  ' · ',
                ) + ' · Runs · NightAgent'
              : `${title} · NightAgent`,
        );
        const layout = await page.locator('main').evaluate((main) => {
          // An address that names a section opens scrolled to it on a phone; the gutter is measured from the top.
          window.scrollTo(0, 0);
          const style = getComputedStyle(main);
          const box = main.getBoundingClientRect();
          const route = main.querySelector('[data-route]');
          const routeBox = route.getBoundingClientRect();
          // What a person sees first: the boxes that are drawn or hold words or a control, without what only a
          // screen reader gets and without the notes that stand in the middle of an empty page.
          const drawn = (element) => {
            const look = getComputedStyle(element);
            return (
              parseFloat(look.borderTopWidth) > 0 ||
              look.backgroundImage !== 'none' ||
              !/^(transparent|rgba\(0, 0, 0, 0\))$/.test(look.backgroundColor)
            );
          };
          const content = [...route.querySelectorAll('*')]
            .filter(
              (element) =>
                getComputedStyle(element).visibility !== 'hidden' &&
                !element.closest('[role="status"], [role="alert"]') &&
                (/^(A|INPUT|SELECT|TEXTAREA|BUTTON)$/.test(element.tagName) ||
                  drawn(element) ||
                  [...element.childNodes].some(
                    (node) => node.nodeType === 3 && node.textContent.trim(),
                  )),
            )
            .map((element) => element.getBoundingClientRect())
            .filter((box) => box.width > 1 && box.height > 1);
          const sizes = new Set();
          const text = document.createTreeWalker(main, NodeFilter.SHOW_TEXT);
          while (text.nextNode()) {
            const parent = text.currentNode.parentElement;
            if (
              text.currentNode.textContent.trim() &&
              parent.getClientRects().length &&
              !parent.closest('script, style, [aria-hidden="true"]') &&
              getComputedStyle(parent).visibility !== 'hidden'
            ) {
              sizes.add(parseFloat(getComputedStyle(parent).fontSize));
            }
          }
          return {
            origin: [box.x + parseFloat(style.paddingLeft), box.y + parseFloat(style.paddingTop)],
            routeOrigin: [routeBox.x, routeBox.y],
            contentOrigin: content.length
              ? [content[0].x, Math.min(...content.map((box) => box.y))]
              : [routeBox.x, routeBox.y],
            sizes: [...sizes],
          };
        });
        pageOrigin ??= layout.origin;
        assert.deepEqual(layout.origin, pageOrigin, hash + ' has a different page gutter');
        assert.deepEqual(
          layout.routeOrigin,
          pageOrigin,
          hash + ' offsets its page inside the shell',
        );
        assert.deepEqual(
          layout.contentOrigin,
          pageOrigin,
          hash + ' starts its first content off the page gutter or below the top offset',
        );
        assert.deepEqual(
          layout.sizes.filter((size) => ![12, 14, 16, 20, 24].includes(size)),
          [],
          hash + ' has an off-scale text size',
        );
        assert.deepEqual(await page.evaluate(() => window.__nightagentCSP), []);
        if (width < 620)
          await checkWidth(page, `${basePath || '/'} ${hash || '(empty)'} at ${width}px`);
      }
      for (const [old, now] of moved) {
        await page.goto(address + old);
        await page.waitForFunction((want) => location.hash === want, now);
      }
      // The plain old address opens Activity too. Its address then names the range that was loaded before,
      // which a plain address keeps, so it is not always the bare one.
      await page.goto(address + '#logs');
      await page.locator('[data-log-page][data-scope-loaded="true"]').waitFor();
      assert.match(await page.evaluate(() => location.hash), /^#activity(\?|$)/);
      // One entry for what ran: no Reports in the navigation, no History among the tabs of Prompts.
      await expectCount(page.locator('a[href="#responses"]'), 0);
      await page.goto(address + '#prompts');
      await page.getByRole('tab', {name: /Queue/}).waitFor();
      await expectCount(page.getByRole('tab', {name: /History/}), 0);
      // Control+k opens nothing, and the top bar has no search button.
      const topBar = page.locator('header').first();
      assert.equal(await topBar.getByRole('button', {name: /search|go to/i}).count(), 0);
      const beforeShortcut = page.url();
      await page.keyboard.press('Control+K');
      assert.equal(page.url(), beforeShortcut);
      assert.equal(await page.getByRole('dialog').count(), 0);
    }

    const started = await context.request.post(address + 'api/runs', {data: {}});
    assert.ok(started.ok(), `${basePath || '/'} could not start the browser-test run`);
    const runID = (await started.json()).id;
    let run;
    let status;
    for (let end = Date.now() + timeout; Date.now() < end;) {
      status = await (await context.request.get(address + 'api/status')).json();
      run = status.runs.find((item) => item.id === runID);
      if (run?.finished && !run.finished.startsWith('0001-')) break;
      await sleep(100);
    }
    assert.ok(
      run?.finished && !run.finished.startsWith('0001-'),
      timeoutMessage(
        `browser-test run ${runID} under ${basePath || '/'} to finish`,
        timeout,
        `last run: ${JSON.stringify(run ?? null)}\nservice output:\n${output() || '(none)'}`,
      ),
    );
    assert.deepEqual(
      status.runs.map((item) => item.id),
      [runID],
      `${basePath || '/'} the disabled shell schedule changed the manual run list`,
    );
    assert.equal(run.trigger, 'manual', `${basePath || '/'} the browser-test run was not manual`);
    const refused = await fetch(address + 'api/runs', {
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

    for (const width of [1440, 390, 320]) {
      await page.setViewportSize({width, height: width < 620 ? 844 : 900});
      const expected = `#prompts/add/history/${runID}/1a-shell.md`;

      await page.goto(address + `#run/${runID}`);
      await page.getByRole('heading', {name: runID, exact: true}).waitFor();
      if (width < 620) {
        await page.getByRole('list', {name: 'Steps', exact: true}).waitFor();
        await checkWidth(page, `run ${runID} at ${width}px`);
        if (width === 390) await reportTargets(page, `${basePath || '/'} run page at 390px`);
      }
      await page.getByRole('button', {name: 'Run again', exact: true}).click();
      await page
        .getByRole('menu', {name: 'Run again'})
        .getByRole('menuitem', {name: 'All prompts'})
        .click();
      assert.equal(
        new URL(page.url()).hash,
        expected,
        `${basePath || '/'} Run page did not open Add`,
      );
      // No weekday is chosen here, so the service refuses the trial add with 409, and the page says so.
      await page
        .getByRole('status', {name: 'When it starts'})
        .filter({hasText: 'Nothing starts it.'})
        .waitFor();
      failures.splice(
        0,
        failures.length,
        ...failures.filter((text) => !/409 response: .*\/api\/queue$|status of 409 /.test(text)),
      );
      if (width < 620) await checkWidth(page, `Run again of ${runID} at ${width}px`);

      await page.goto(address + `#step/${runID}/1a-shell.md`);
      await page.getByRole('heading', {name: '1a-shell.md', exact: true}).waitFor();
      if (width < 620) await checkWidth(page, `step of ${runID} at ${width}px`);
      assert.equal(
        await (await moreAction(page, 'Run again')).getAttribute('href'),
        expected,
        `${basePath || '/'} Step page has the wrong Run again target`,
      );

      // The pages that show the run are measured with it, not only empty.
      if (width < 620) {
        for (const [hash, route] of [
          ['#prompts', 'prompts'],
          [`#report/${runID}/1a-shell.md`, 'report'],
          [`#night/${runID}`, 'night'],
          [`#activity/run/${runID}`, 'logs-run'],
        ]) {
          await page.goto(address + hash, {waitUntil: 'networkidle'});
          await page
            .locator(`[data-route="${route}"]:not([aria-busy="true"])`)
            .waitFor({state: 'attached'});
          await checkWidth(page, `${hash} at ${width}px`);
        }
        // The lists and one Settings section hold nothing a finger misses at 390 px.
        if (width === 390) {
          for (const [hash, route] of [
            ['#runs/prompts', 'runs'],
            ['#schedules', 'schedules'],
            ['#settings/folders', 'settings'],
            ['#settings/schedule', 'settings'],
            ['#prompts', 'prompts'],
          ]) {
            await page.goto(address + hash, {waitUntil: 'networkidle'});
            await page
              .locator(`[data-route="${route}"]:not([aria-busy="true"])`)
              .waitFor({state: 'attached'});
            await reportTargets(page, `${basePath || '/'} ${hash} at 390px`);
          }
        }
        // A project whose name and path have no spaces must not push the page sideways; its Remove button stays on screen.
        const longName = 'Projectnamewithoutanyspacesatall'.repeat(3);
        const place = `/srv/${'a-long-folder-name-'.repeat(8)}end`;
        const one = {
          id: 'long',
          name: longName,
          path: place,
          state: 'active',
          status: {folder: 'ok'},
        };
        await page.route('**/api/projects', (route) => route.fulfill({json: {items: [one]}}));
        await page.goto(address + '#settings/projects', {waitUntil: 'networkidle'});
        const removeButton = page.getByRole('button', {name: `Remove ${longName}`});
        await removeButton.waitFor();
        await checkWidth(page, `${basePath || '/'} Projects with one long project at ${width}px`);
        const press = await removeButton.boundingBox();
        assert.ok(
          press.height >= 44,
          `Remove of a project is ${press.height}px high at ${width}px`,
        );
        assert.ok(
          press.x >= 0 && press.x + press.width <= width,
          `Remove of a project is outside the screen at ${width}px`,
        );
        await page.unroute('**/api/projects');
      }

      // By run: a row leads with the name of its prompt, and its id stands under it.
      const at = (hash) => page.waitForFunction((want) => location.hash === want, hash);
      await page.goto(address + '#runs');
      const runs = page.getByRole('table', {name: 'Runs', exact: true});
      const runRow = runs.getByRole('row').filter({has: page.getByText(runID, {exact: true})});
      await runRow.getByRole('link', {name: '1a-shell.md', exact: true}).waitFor();
      if (width === 390) {
        // Run again stays on one line, and the table does not scroll sideways for it.
        const button = runRow.getByRole('button', {name: 'Run again', exact: true});
        const again = await button.evaluate((element) => {
          const lines = new Set();
          const texts = document.createTreeWalker(element, NodeFilter.SHOW_TEXT);
          for (let text = texts.nextNode(); text; text = texts.nextNode()) {
            const words = document.createRange();
            words.selectNodeContents(text);
            for (const box of words.getClientRects()) {
              if (box.width > 0) lines.add(Math.round(box.top));
            }
          }
          const frame = element.closest('table').parentElement;
          return {lines: lines.size, scroll: frame.scrollWidth, room: frame.clientWidth};
        });
        assert.equal(again.lines, 1, 'Run again of a row breaks onto two lines at 390px');
        assert.equal(again.scroll, again.room, 'Runs scrolls sideways at 390px');
        await reportTargets(page, `${basePath || '/'} Runs at 390px`);
      }
      if (width < 620) await checkWidth(page, `Runs with ${runID} at ${width}px`);
      else {
        for (const name of ['Prompts', 'Started', 'Duration', 'Steps', 'Trigger', 'Status'])
          await runs.getByRole('columnheader', {name, exact: true}).waitFor();
        await runRow.getByText('Run now', {exact: true}).waitFor();
      }
      // A click beside the link, in the corner of the row, opens the run too.
      await runRow.click({position: {x: 3, y: 3}});
      await at(`#run/${runID}`);
      await page.goBack();
      await at('#runs');

      // The switch shows the same run by prompt, and Back leads to By run again.
      const view = page.getByRole('group', {name: 'Runs view', exact: true});
      await view.getByRole('button', {name: 'By prompt', exact: true}).click();
      await at('#runs/prompts');
      await page
        .getByRole('table', {name: 'Prompts that ran', exact: true})
        .getByText('1a-shell.md', {exact: true})
        .waitFor();
      if (width < 620) await checkWidth(page, `By prompt with ${runID} at ${width}px`);
      await page.goBack();
      await at('#runs');
      assert.equal(
        await view.getByRole('button', {name: 'By run', exact: true}).getAttribute('aria-pressed'),
        'true',
        `${basePath || '/'} Back from By prompt did not choose By run`,
      );
      // Run again of a row is the menu of the run page.
      await runRow.getByRole('button', {name: 'Run again', exact: true}).click();
      await page
        .getByRole('menu', {name: 'Run again'})
        .getByRole('menuitem', {name: 'All prompts'})
        .click();
      assert.equal(
        new URL(page.url()).hash,
        expected,
        `${basePath || '/'} Runs page did not open Add`,
      );

      await page.goto(address + '#settings');
      const workingHours = page.getByRole('tab', {name: 'Working hours', exact: true});
      await workingHours.waitFor();
      if (width < 620) {
        // A phone shows the list of sections or one section, never the form under the list.
        assert.equal(
          await page.locator('[data-section-page]').isVisible(),
          false,
          `${basePath || '/'} Settings shows a section under its list at ${width}px`,
        );
      }
      await workingHours.click();
      if (width < 620) {
        await page.getByRole('button', {name: 'All settings'}).waitFor();
        assert.equal(
          await workingHours.isVisible(),
          false,
          `${basePath || '/'} Settings keeps its list over the section at ${width}px`,
        );
      }
      const byName = page.getByRole('switch', {name: 'Run new inbox files by their names'});
      const before = await byName.getAttribute('aria-checked');
      await byName.click();
      await page
        .getByRole('region', {name: 'Unsaved changes'})
        .getByRole('button', {name: 'Save'})
        .click();
      await page.getByText('Settings saved.', {exact: true}).waitFor();
      const settings = await (await context.request.get(address + 'api/settings')).json();
      assert.equal(
        String(settings.values.folders.schedule_by_name),
        String(before !== 'true'),
        `${basePath || '/'} folder scheduling switch was not saved`,
      );
      if (width < 620) await checkWidth(page, `${basePath || '/'} Settings switch at ${width}px`);
      if (width < 620) {
        // More of the bottom bar opens a sheet and stays on the page. Its link goes to its page and closes it.
        await page.goto(address + '#runs');
        await page.locator('[data-route="runs"]').waitFor({state: 'attached'});
        const before = new URL(page.url()).hash;
        await page
          .getByRole('navigation', {name: 'Main'})
          .getByRole('button', {name: 'More'})
          .click();
        const sheet = page.getByRole('dialog', {name: 'More'});
        await sheet.getByRole('link', {name: 'Settings', exact: true}).waitFor();
        assert.equal(
          new URL(page.url()).hash,
          before,
          `${basePath || '/'} More left the page at ${width}px`,
        );
        await sheet.getByRole('link', {name: 'Settings', exact: true}).click();
        await page.locator('[data-route="settings"]').waitFor({state: 'attached'});
        assert.equal(
          new URL(page.url()).hash,
          '#settings',
          `${basePath || '/'} Settings of More did not open Settings at ${width}px`,
        );
        await sheet.waitFor({state: 'hidden'});
      }
    }
    assert.ok(
      await page.evaluate(() => document.fonts.check('14px Inter')),
      'the local UI font did not load',
    );
    await page.setViewportSize({width: 1440, height: 900});
    await checkLazyPages(context, address, basePath || '/');
    await context.close();
    assert.deepEqual(failures, []);
  } finally {
    if (child.exitCode === null) {
      child.kill();
      await endsWithin(new Promise((resolve) => child.once('exit', resolve)), limit(3000));
    }
  }
}

async function main() {
  const temp = await mkdtemp(path.join(tmpdir(), 'nightagent-shell-'));
  let browser;
  try {
    await mkdir(path.join(temp, 'share'), {recursive: true});
    browser = await launch();
    await checkBase(browser, temp, Number(process.env.NIGHTAGENT_E2E_SHELL_PORT || 18082), '');
    await checkBase(
      browser,
      temp,
      Number(process.env.NIGHTAGENT_E2E_SHELL_BASE_PORT || 18083),
      '/night',
    );
    console.log(
      `Shell loaded ${routes.length} routes at 1440px, 390px and 320px under / and /night/ with the real CSP and no outside requests.`,
    );
  } finally {
    if (browser) await browser.close();
    await rm(temp, {recursive: true, force: true});
  }
}

main().catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
