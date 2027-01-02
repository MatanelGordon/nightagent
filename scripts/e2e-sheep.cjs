'use strict';

// The hidden sheep page, in the real app with the fixtures, in two browsers:
//   no WebGL      the classic interface: a double-click, a long press or Shift+Enter on the logo opens the page (no
//                 navigation), while a click or Enter goes to the main page; Esc, "Back to work" and the browser's
//                 Back close it, the sheep are buttons whose names carry the mood, the SVG version, less motion,
//                 what the first load requests, sound, Moon mode (a click on its logo stays on the home), and the
//                 phone (a long press with a finger opens the page and selects no text)
//   software GL   ?force draws the canvas; a press on a sheep there makes some sheep angrier; closing leaves no canvas
// A check that the app fails is a finding: it is kept and marked in the summary, and the test fails with it.

const assert = require('node:assert/strict');
const {launch} = require('./e2e-browser.cjs');
const {watch} = require('./e2e-chain-support.cjs');
const {until} = require('./e2e-locator.cjs');
const {dailySchedule, withService} = require('./e2e-schedule-support.cjs');
const {limit} = require('./e2e-time.cjs');

const port = Number(process.env.NIGHTAGENT_E2E_SHEEP_PORT || 18434);
const desktop = {width: 1440, height: 900};
const phone = {width: 390, height: 844};
// The words of mood.ts, from calm to the top level.
const MOODS = ['asleep on its feet', 'awake', 'annoyed', 'angry', 'furious', 'seeing red'];
// What only the sheep page or three.js says in its text: a classic first load must have none of it. The history mark
// is not here: the small entry script of every page reads it, to step off a sheep entry after a reload.
const MARKERS = [/Counting sheep/, /sheep-layer/, /WebGLRenderer/, /Sheep that jumped/];

// A check that the app fails is a finding: it stays in the list, is marked, and makes the test fail. The
// others go on, so one run shows everything that is wrong.
function checks() {
  const results = [];
  async function check(name, run) {
    try {
      await run();
      results.push({name, ok: true});
      console.log(`  ok    ${name}`);
    } catch (error) {
      const why = String(error && error.message ? error.message : error).split('\n')[0];
      results.push({name, ok: false, why});
      console.log(`  FAIL  ${name}\n        ${why}`);
    }
  }
  function summary() {
    const failed = results.filter((result) => !result.ok);
    console.log(
      `\nSheep: ${results.length - failed.length} checks passed, ${failed.length} failed.`,
    );
    for (const result of failed) console.log(`  FINDING ${result.name}: ${result.why}`);
    return failed.length === 0;
  }
  return {check, summary};
}

// A context with what the flows watch: every request, and the audio contexts the page makes.
async function newContext(browser, service, options = {}) {
  const context = await browser.newContext({locale: 'en-US', viewport: desktop, ...options});
  context.setDefaultTimeout(limit(18000));
  await context.addInitScript(() => {
    window.__audio = [];
    window.__frames = 0;
    const Audio = window.AudioContext || window.webkitAudioContext;
    if (Audio) {
      const Counting = function (...args) {
        const made = new Audio(...args);
        window.__audio.push(made);
        return made;
      };
      Counting.prototype = Audio.prototype;
      window.AudioContext = Counting;
      window.webkitAudioContext = Counting;
    }
    const frame = window.requestAnimationFrame.bind(window);
    window.requestAnimationFrame = (callback) => {
      window.__frames += 1;
      return frame(callback);
    };
  });
  const verify = watch(context, service.host);
  const asked = [];
  context.on('request', (request) => asked.push(request.url()));
  return {context, verify, asked};
}

// The page from the start: the address, then the interface is there.
async function visit(page, app, query, hash = '') {
  await page.goto('about:blank');
  await page.goto(`${app}?${query}${hash}`);
  await page.locator('.moon-home, aside[aria-label="Main"]').first().waitFor();
}

const classic = (page, service, extra = '') =>
  visit(page, service.app, 'ui=classic' + extra, '#settings');

const logoOf = (page) =>
  page
    .getByRole('complementary', {name: 'Main'})
    .getByRole('link', {name: 'NightAgent', exact: true});
const moonLogo = (page) => page.getByRole('button', {name: 'NightAgent', exact: true});
const title = (page) => page.getByText('Counting sheep', {exact: true});
const back = (page) => page.getByRole('button', {name: 'Back to work'});
const sheepButton = (page, number) =>
  page.getByRole('button', {name: new RegExp(`^Sheep ${number}, `)});
const sheepButtons = (page) => page.getByRole('button', {name: /^Sheep \d, /});
const flat = (page) => page.getByRole('img', {name: /^Sheep jumping a fence/});

const names = (page) => sheepButtons(page).allTextContents();
const state = (page) =>
  page.evaluate(() => ({
    hash: location.hash,
    search: location.search,
    length: history.length,
    sheep: history.state?.nightagentSheep === true,
  }));
const sideways = (page) =>
  page.evaluate(
    () => Math.max(document.documentElement.scrollWidth, document.body.scrollWidth) > innerWidth,
  );
const canvases = (page) => page.locator('canvas').count();
const onLogo = (page, label) =>
  page.evaluate(
    (name) =>
      document.activeElement?.getAttribute('aria-label') === name ||
      document.activeElement?.textContent?.trim() === name,
    label,
  );
const poses = (page) =>
  page.evaluate(() => {
    const svg = document.querySelector('svg[aria-label^="Sheep jumping a fence"]');
    return svg
      ? [...svg.querySelectorAll('g[transform]')].map((g) => g.getAttribute('transform')).join('|')
      : '';
  });
const frames = (page) => page.evaluate(() => window.__frames);
const pause = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

// Opens the page with a double-click on the logo and waits for it. A plain click goes to the main page.
async function open(page, logo) {
  await logo.dblclick();
  await title(page).waitFor();
  await back(page).waitFor();
}

async function closed(page) {
  await title(page).waitFor({state: 'detached'});
  await until('the page to leave no sheep', async () => (await sheepButtons(page).count()) === 0);
}

// The boxes of the things a finger has to hit, as "name: width x height" for each that is too small.
async function small(locator, least = 44) {
  return locator.evaluateAll(
    (elements, smallest) =>
      elements
        .map((element) => [element, element.getBoundingClientRect()])
        .filter(([, box]) => box.width < smallest - 0.5 || box.height < smallest - 0.5)
        .map(
          ([element, box]) =>
            `${(element.textContent || element.tagName).trim()}: ${Math.round(box.width)}x${Math.round(box.height)}`,
        ),
    least,
  );
}

async function checkLogoAndKeys({check}, service, page) {
  await check('a double-click on the logo opens the page and changes no address', async () => {
    await classic(page, service);
    const before = await state(page);
    await open(page, logoOf(page));
    const after = await state(page);
    assert.equal(after.hash, before.hash, 'the hash changed');
    assert.equal(after.search, before.search, 'the search changed');
    assert.equal(after.sheep, true, 'the history entry is not marked');
    assert.equal(after.length, before.length + 1, 'the page made no history entry of its own');
    await back(page).click();
    await closed(page);
  });

  await check('a plain click on the logo goes to the main page and shows no sheep', async () => {
    await classic(page, service);
    await logoOf(page).click();
    await page.waitForFunction(() => location.hash === '#prompts');
    await pause(700);
    assert.equal(await title(page).count(), 0, 'the page opened');
    assert.equal((await state(page)).sheep, false);
  });

  await check(
    'a long press with the mouse opens the page, keeps the address and presses nothing',
    async () => {
      await classic(page, service);
      const box = await logoOf(page).boundingBox();
      await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
      await page.mouse.down();
      await pause(800);
      await page.mouse.up();
      await title(page).waitFor();
      await sheepButtons(page).nth(4).waitFor();
      assert.equal((await state(page)).hash, '#settings', 'the address changed');
      (await names(page)).forEach((name, index) =>
        assert.equal(name, `Sheep ${index + 1}, ${MOODS[0]}`, 'the release pressed a sheep'),
      );
      await back(page).click();
      await closed(page);
    },
  );

  await check(
    'Enter on the logo goes to the main page, and Shift+Enter opens the page',
    async () => {
      await classic(page, service);
      await logoOf(page).focus();
      await page.keyboard.press('Enter');
      await page.waitForFunction(() => location.hash === '#prompts');
      assert.equal(await title(page).count(), 0, 'Enter opened the page');
      await logoOf(page).focus();
      await page.keyboard.press('Shift+Enter');
      await title(page).waitFor();
      assert.equal((await state(page)).hash, '#prompts', 'the address changed');
      await back(page).click();
      await closed(page);
    },
  );

  await check('a ctrl-click on the logo does not open the page', async () => {
    await classic(page, service);
    const tabs = page.context().pages().length;
    await logoOf(page).click({modifiers: ['Control']});
    await pause(800);
    assert.equal(await title(page).count(), 0, 'the page opened');
    for (const extra of page.context().pages().slice(tabs)) await extra.close();
  });

  await check('the page has five sheep as buttons, each named with its mood', async () => {
    await classic(page, service);
    await open(page, logoOf(page));
    await sheepButtons(page).nth(4).waitFor();
    const all = await names(page);
    assert.equal(all.length, 5, all.join(' | '));
    all.forEach((name, index) => assert.equal(name, `Sheep ${index + 1}, ${MOODS[0]}`));
  });

  await check(
    'Enter on a sheep makes it angrier, and several presses reach the top level and stay there',
    async () => {
      const one = sheepButton(page, 1);
      await one.focus();
      for (let level = 1; level < MOODS.length; level++) {
        await page.keyboard.press('Enter');
        await until(
          `Sheep 1 to be ${MOODS[level]}`,
          async () => (await one.textContent()) === `Sheep 1, ${MOODS[level]}`,
        );
      }
      for (let again = 0; again < 2; again++) await page.keyboard.press('Enter');
      await pause(300);
      assert.equal(await one.textContent(), `Sheep 1, ${MOODS[5]}`);
      assert.equal(
        await sheepButton(page, 2).textContent(),
        `Sheep 2, ${MOODS[0]}`,
        'another sheep got angry',
      );
    },
  );

  await check(
    'Esc closes the page and the focus is back on the logo, and the address is the one before',
    async () => {
      await page.keyboard.press('Escape');
      await closed(page);
      assert.equal(await onLogo(page, 'NightAgent'), true, 'the focus is not on the logo');
      const now = await state(page);
      assert.equal(now.hash, '#settings');
      assert.equal(now.sheep, false);
    },
  );

  await check('"Back to work" closes, and so does the browser\'s Back', async () => {
    await open(page, logoOf(page));
    await back(page).click();
    await closed(page);
    assert.equal(await onLogo(page, 'NightAgent'), true, 'the focus is not on the logo');
    await open(page, logoOf(page));
    await page.goBack();
    await closed(page);
    assert.equal((await state(page)).hash, '#settings', 'Back left the page it came from');
  });

  await check('a second opening shows one page, and one Back closes it', async () => {
    await classic(page, service);
    const before = await state(page);
    await open(page, logoOf(page));
    // The page covers the logo, so the second opening is a Shift+Enter at the link itself.
    await logoOf(page).dispatchEvent('keydown', {
      key: 'Enter',
      shiftKey: true,
      bubbles: true,
      cancelable: true,
    });
    await pause(500);
    assert.equal(await back(page).count(), 1, 'more than one page');
    assert.equal(await title(page).count(), 1);
    assert.equal((await state(page)).length, before.length + 1, 'more than one history entry');
    await page.goBack();
    await closed(page);
  });
}

async function checkFlat({check}, service, {context, page, asked}, reduced) {
  const how = reduced ? 'with less motion' : 'without WebGL';
  await check(`${how}: the SVG version is shown and there is no canvas`, async () => {
    await classic(page, service, reduced ? '&force' : '');
    await open(page, logoOf(page));
    await flat(page).waitFor();
    assert.equal(await canvases(page), 0, 'a canvas was made');
  });
  if (reduced) {
    await check('with less motion: nothing animates', async () => {
      await pause(600);
      const first = {poses: await poses(page), frames: await frames(page)};
      await pause(900);
      assert.equal(await poses(page), first.poses, 'the sheep moved');
      assert.equal(await frames(page), first.frames, 'the page asked for animation frames');
      assert.equal(
        await page.evaluate(() => document.getAnimations().length),
        0,
        'an animation runs',
      );
      assert.equal(
        await page.getByText(/Sheep that jumped/).count(),
        0,
        'it counts jumps nobody sees',
      );
    });
  } else {
    await check('without less motion the sheep move', async () => {
      const first = await poses(page);
      await until('the sheep to move', async () => (await poses(page)) !== first);
    });
  }
  await check(
    `${how}: a press on a sheep in the picture makes it angrier, and no three.js file was requested`,
    async () => {
      const before = await names(page);
      await page
        .locator('svg[aria-label^="Sheep jumping a fence"] g[transform]')
        .first()
        .dispatchEvent('click');
      await until(
        'a sheep to be angrier',
        async () => (await names(page)).join() !== before.join(),
      );
      const found = (await badFiles(context, asked)).filter((line) =>
        /WebGLRenderer|three/.test(line),
      );
      assert.deepEqual(found, [], 'three.js was requested');
    },
  );
  await page.keyboard.press('Escape');
  await closed(page);
}

// The script and style files among `urls` that are named for the sheep or three.js, or say so inside.
async function badFiles(context, urls) {
  const found = [];
  for (const url of new Set(urls.filter((one) => /\.(?:js|css)(?:\?|$)/.test(one)))) {
    if (/three|sheep/i.test(url.split('/').pop())) found.push(`${url}: its name`);
    const text = await (await context.request.get(url)).text();
    for (const marker of MARKERS) if (marker.test(text)) found.push(`${url}: says ${marker}`);
  }
  return found;
}

// What the flows ask of a page that has loaded nothing of the sheep yet, and then what the press asks.
async function checkLoads({check}, service, browser) {
  const {context, asked, verify} = await newContext(browser, service);
  const page = await context.newPage();
  const bad = (urls) => badFiles(context, urls);
  try {
    await check(
      'the classic first load requests no file of the sheep or three.js before the logo is pressed',
      async () => {
        await page.goto('about:blank');
        asked.length = 0;
        for (const hash of ['#prompts', '#runs', '#schedules', '#settings']) {
          await page.goto(`${service.app}?ui=classic${hash}`);
          await logoOf(page).waitFor();
          await pause(800); // the status is asked again and again, so the network is never quite idle
        }
        assert.ok(
          asked.some((url) => /\.js(?:\?|$)/.test(url)),
          'the pages loaded no script at all',
        );
        assert.deepEqual(await bad(asked), []);
      },
    );
    await check('a press loads the page, and without WebGL 2 no file with three.js', async () => {
      await page.goto(`${service.app}?ui=classic#settings`);
      await logoOf(page).waitFor();
      asked.length = 0;
      await open(page, logoOf(page));
      assert.ok(
        asked.some((url) => /\.js(?:\?|$)/.test(url)),
        'the press requested no script',
      );
      const found = (await bad(asked)).filter((line) => /WebGLRenderer|three/.test(line));
      assert.deepEqual(found, []);
      await page.keyboard.press('Escape');
      await closed(page);
      verify();
    });
  } finally {
    await context.close();
  }
}

async function checkSound({check}, service, page) {
  await check(
    'sound is off by default: no running audio context, and a switch, if there is one, is off',
    async () => {
      await classic(page, service);
      await open(page, logoOf(page));
      await sheepButton(page, 1).focus();
      for (let at = 0; at < 3; at++) await page.keyboard.press('Enter');
      await pause(600);
      const running = await page.evaluate(
        () => window.__audio.filter((one) => one.state === 'running').length,
      );
      assert.equal(running, 0, `${running} audio contexts are running`);
      assert.equal(
        await page.evaluate(
          () => [...document.querySelectorAll('audio')].filter((one) => !one.paused).length,
        ),
        0,
      );
      const switches = page.getByRole('switch', {name: /sound/i});
      for (let at = 0; at < (await switches.count()); at++)
        assert.equal(await switches.nth(at).getAttribute('aria-checked'), 'false');
      await page.keyboard.press('Escape');
      await closed(page);
    },
  );
}

async function checkMoon({check}, service, page) {
  await check(
    'Moon mode: a double-click on the logo of the home opens the same page, and Esc brings the focus back to it',
    async () => {
      await visit(page, service.app, 'ui=moon');
      await open(page, moonLogo(page));
      await sheepButtons(page).nth(4).waitFor();
      assert.equal((await names(page)).length, 5);
      await page.keyboard.press('Escape');
      await closed(page);
      assert.equal(await page.locator('.moon-home').count(), 1, 'the home is gone');
      assert.equal(await onLogo(page, 'NightAgent'), true, 'the focus is not on the logo');
    },
  );
}

async function checkMoonClick({check}, service, page) {
  await check(
    'Moon mode: a plain click on the logo of the home stays there and shows no sheep',
    async () => {
      await visit(page, service.app, 'ui=moon');
      await moonLogo(page).click();
      await pause(700);
      assert.equal(await title(page).count(), 0, 'the page opened');
      assert.equal(await page.locator('.moon-home').count(), 1, 'the home is gone');
      assert.equal((await state(page)).hash, '');
    },
  );
}

async function checkMoonPage({check}, service, page) {
  await check(
    'Moon mode: on a page a double-click on the logo opens the sheep over it, Esc leaves the page there, and a click goes home',
    async () => {
      await visit(page, service.app, 'ui=moon');
      await page.locator('[data-moon="schedules"]').click();
      const layer = page.locator('.moon-page[data-moon-page="schedules"]:not(.moving)');
      await layer.waitFor();
      const logo = layer.getByRole('button', {name: 'NightAgent', exact: true});
      await open(page, logo);
      assert.equal((await state(page)).hash, '#schedules', 'the address changed');
      await page.keyboard.press('Escape');
      await closed(page);
      await pause(500);
      assert.equal(await layer.count(), 1, 'Esc closed the page too');
      assert.equal(await onLogo(page, 'NightAgent'), true, 'the focus is not on the logo');
      await logo.click();
      await page.locator('.moon-page').waitFor({state: 'detached'});
      assert.equal((await state(page)).hash, '');
      assert.equal(await title(page).count(), 0, 'the click opened the sheep');
    },
  );
}

async function checkPhone({check}, service, browser) {
  await check(
    '390x844 with a finger in Moon mode: a long press on the logo opens the page, selects no text and the menu, if one came, was stopped',
    async () => {
      const {context, verify} = await newContext(browser, service, {
        viewport: phone,
        hasTouch: true,
        isMobile: true,
      });
      try {
        const page = await context.newPage();
        await visit(page, service.app, 'ui=moon');
        await page.evaluate(() => {
          window.__menus = [];
          window.addEventListener('contextmenu', (event) =>
            window.__menus.push(event.defaultPrevented),
          );
        });
        const box = await moonLogo(page).boundingBox();
        const point = {x: box.x + box.width / 2, y: box.y + box.height / 2};
        const touch = await context.newCDPSession(page);
        await touch.send('Input.dispatchTouchEvent', {type: 'touchStart', touchPoints: [point]});
        await pause(900);
        await touch.send('Input.dispatchTouchEvent', {type: 'touchEnd', touchPoints: []});
        await title(page).waitFor();
        assert.equal(await page.evaluate(() => getSelection().toString()), '', 'text was selected');
        assert.deepEqual(
          (await page.evaluate(() => window.__menus)).filter((stopped) => !stopped),
          [],
          'a menu came up',
        );
        assert.equal((await state(page)).hash, '', 'the address changed');
        await back(page).click();
        await closed(page);
        verify();
      } finally {
        await context.close();
      }
    },
  );
  await check(
    '390x844 in Moon mode: no sideways scrolling, and the close button and the sheep are at least 44 px',
    async () => {
      const {context, verify} = await newContext(browser, service, {viewport: phone});
      try {
        const page = await context.newPage();
        await visit(page, service.app, 'ui=moon');
        assert.equal(await sideways(page), false, 'the home scrolls sideways');
        await open(page, moonLogo(page));
        await sheepButtons(page).nth(4).waitFor();
        assert.equal(await sideways(page), false, 'the page scrolls sideways');
        assert.deepEqual(await small(back(page)), [], 'the close button is too small');
        assert.deepEqual(await small(sheepButtons(page)), [], 'a sheep is too small');
        await sheepButton(page, 1).click();
        assert.equal(await sideways(page), false, 'the page scrolls sideways after a press');
        await back(page).click();
        await closed(page);
        verify();
      } finally {
        await context.close();
      }
    },
  );
}

// The canvas version: with ?force software drawing is accepted. A press where a sheep is (they run, so the
// canvas is tried over a grid until one answers) makes some sheep angrier; closing leaves no canvas.
async function checkCanvas({check}, service, page) {
  await check('software WebGL without ?force shows the SVG version and no canvas', async () => {
    await classic(page, service);
    await open(page, logoOf(page));
    await flat(page).waitFor();
    assert.equal(await canvases(page), 0);
    await back(page).click();
    await closed(page);
  });
  await check('software WebGL with ?force shows the canvas version', async () => {
    await classic(page, service, '&force');
    await open(page, logoOf(page));
    const canvas = page.locator('canvas');
    await canvas.waitFor();
    assert.equal(await flat(page).count(), 0, 'the SVG version is there too');
    assert.equal(
      await canvas.evaluate((one) => Boolean(one.getContext('webgl2'))),
      true,
      'the canvas has no WebGL 2',
    );
    assert.ok((await canvas.boundingBox()).height > 100, 'the canvas has no size');
  });
  await check('a press on the canvas where a sheep is makes some sheep angrier', async () => {
    const canvas = page.locator('canvas');
    const box = await canvas.boundingBox();
    const before = (await names(page)).join();
    for (const row of [0.62, 0.72, 0.52, 0.82, 0.42]) {
      for (let column = 1; column < 20; column++) {
        await page.mouse.click(box.x + (box.width * column) / 20, box.y + box.height * row);
        if ((await names(page)).join() !== before) return;
      }
    }
    assert.fail('no press on the canvas changed a sheep: ' + before);
  });
  await check('closing leaves no canvas', async () => {
    await page.keyboard.press('Escape');
    await closed(page);
    await until('the canvas to go', async () => (await canvases(page)) === 0);
  });
}

async function exercise(browsers, service, {check, summary}) {
  const bare = await newContext(browsers.off, service);
  // On software drawing, where ?force would give the canvas: only the wish for less motion can keep it away.
  const less = await newContext(browsers.software, service, {reducedMotion: 'reduce'});
  const soft = await newContext(browsers.software, service);
  const all = [bare, less, soft];
  const pages = await Promise.all(all.map((one) => one.context.newPage()));
  const [barePage, lessPage, softPage] = pages;
  try {
    console.log('\nNo WebGL: the classic interface');
    await checkLogoAndKeys({check}, service, barePage);
    await checkFlat({check}, service, {...bare, page: barePage}, false);

    console.log('\nLess motion');
    await checkFlat({check}, service, {...less, page: lessPage}, true);

    console.log('\nWhat is loaded, sound, Moon mode and the phone');
    await checkLoads({check}, service, browsers.off);
    await checkSound({check}, service, barePage);
    await checkMoon({check}, service, barePage);
    await checkMoonClick({check}, service, barePage);
    await checkMoonPage({check}, service, barePage);
    await checkPhone({check}, service, browsers.off);

    console.log('\nSoftware WebGL');
    await checkCanvas({check}, service, softPage);

    await check(
      'no page error, no console error and no request outside the service in any browser',
      async () => {
        for (const one of all) one.verify();
      },
    );
  } finally {
    for (const one of all) await one.context.close();
  }
  return summary();
}

async function main() {
  const browsers = {off: await launch({webgl: 'off'}), software: await launch({webgl: 'software'})};
  let passed = false;
  try {
    const results = checks();
    const options = {basePath: '', port, schedule: dailySchedule(), viewport: desktop};
    await withService(browsers.off, options, (service) =>
      exercise(browsers, service, results).then((ok) => (passed = ok)),
    );
  } finally {
    for (const browser of Object.values(browsers)) await browser.close();
  }
  if (!passed) process.exitCode = 1;
}

main().catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
