'use strict';

// The 3D home, in a browser whose WebGL 2 is drawn by the CPU (SwiftShader). The product counts that as slow, so
// it shows the plain view unless the address has ?force. Nothing here asserts a time: frames under software GL
// take as long as they take. The hook window.nightagentMoon ({stage, transmission}) exists only with ?force.

const assert = require('node:assert/strict');
const {until} = require('./e2e-locator.cjs');
const {limit} = require('./e2e-time.cjs');
const {layer, moon, pause, visit} = require('./e2e-moon-support.cjs');

const stage = (page, code) =>
  page.evaluate(`(() => { const s = window.nightagentMoon.stage; return ${code}; })()`);

async function orbit(page, app) {
  await visit(page, app, '&force');
  const view = page.locator('.moon-home');
  await until(
    'the 3D view',
    async () => {
      const now = await view.getAttribute('data-view');
      if (now === 'plain')
        assert.fail(
          'the home is plain with ?force: ' +
            (await page
              .locator('.moon-help')
              .innerText()
              .catch(() => 'no reason given')),
        );
      return now === 'orbit';
    },
    limit(60000),
  );
  await until(
    'the test hook',
    () => page.evaluate(() => Boolean(window.nightagentMoon && window.nightagentMoon.stage)),
    limit(10000),
  );
}

async function checkOrbit({check}, service, page) {
  await check('software WebGL without ?force shows the plain view and says why', async () => {
    await visit(page, service.app);
    await page.locator('[data-view]').first().waitFor();
    assert.equal(await page.locator('[data-view]').first().getAttribute('data-view'), 'plain');
    assert.ok((await page.locator('.moon-help').innerText()).trim(), 'no reason is given');
  });
  await check(
    '?force draws the orbit: the canvas has drawn, and there are four moons',
    async () => {
      await orbit(page, service.app);
      await until(
        'a drawn frame',
        async () => (await stage(page, 's.stats().calls')) > 0,
        limit(30000),
      );
      const stats = await stage(page, 's.stats()');
      assert.ok(
        stats.calls > 0 && stats.triangles > 0,
        `calls ${stats.calls}, triangles ${stats.triangles}`,
      );
      const moons = await stage(page, 's.moons()');
      assert.equal(moons.length, 4);
      for (const one of moons)
        assert.ok(
          Number.isFinite(one.x) && Number.isFinite(one.y) && one.r > 0,
          JSON.stringify(one),
        );
      assert.equal(await page.locator('[data-moon]').count(), 4);
      // One finger turns the orbit, and two fingers still zoom the page.
      const touch = (home) => getComputedStyle(home).touchAction;
      assert.equal(await page.locator('.moon-home').evaluate(touch), 'pinch-zoom');
    },
  );
  await check(
    'while the 3D view loads, the moons can be seen and used in the plain list',
    async () => {
      const scene = /\/stage-[^/]+\.js$/;
      let arrive;
      const held = new Promise((resolve) => (arrive = resolve));
      await page.route(scene, async (route) => {
        await held;
        await route.continue();
      });
      try {
        await visit(page, service.app, '&force');
        await page.getByText('The 3D view is loading.').waitFor();
        assert.equal(await page.locator('.moon-home').getAttribute('data-view'), 'loading');
        const boxes = [];
        for (const id of ['runs', 'history', 'schedules', 'logs'])
          boxes.push(JSON.stringify(await moon(page, id).boundingBox()));
        assert.equal(new Set(boxes).size, 4, `the moons lie on each other: ${boxes.join(' ')}`);
        await moon(page, 'logs').click();
        await layer(page, 'logs').waitFor();
        await page.keyboard.press('Escape');
        await layer(page).waitFor({state: 'detached'});
        arrive();
        await until(
          'the 3D view',
          async () => (await page.locator('.moon-home').getAttribute('data-view')) === 'orbit',
          limit(60000),
        );
      } finally {
        arrive();
        await page.unroute(scene);
      }
    },
  );
  await check('a wheel turn changes the front moon, and an arrow key moves the focus', async () => {
    await orbit(page, service.app);
    const first = await stage(page, 's.front()');
    await page.mouse.move(720, 330);
    await until(
      'another moon in front',
      async () => {
        await page.mouse.wheel(0, 500);
        await pause(300);
        return (await stage(page, 's.front()')) !== first;
      },
      limit(20000),
    );
    await moon(page, 'runs').focus();
    await page.keyboard.press('ArrowRight');
    assert.equal(await page.evaluate(() => document.activeElement?.dataset?.moon), 'history');
  });
  await check('keys 1, 2 and 3 change the look and keep it', async () => {
    await orbit(page, service.app);
    await page.locator('body').click({position: {x: 5, y: 5}, force: true});
    for (const look of ['1', '3', '2']) {
      await page.keyboard.press(look);
      await until(
        `look ${look}`,
        async () => (await page.locator('.moon-home').getAttribute('data-look')) === look,
      );
    }
    assert.equal(
      await page.evaluate(() => JSON.parse(localStorage.getItem('nightagent.moon')).look),
      2,
    );
  });
  await check('a hidden tab draws nothing and a shown one goes on', async () => {
    await orbit(page, service.app);
    assert.equal(await stage(page, 's.running()'), true);
    await page.evaluate(() => {
      Object.defineProperty(document, 'hidden', {configurable: true, get: () => true});
      document.dispatchEvent(new Event('visibilitychange'));
    });
    await until('the loop to rest', async () => !(await stage(page, 's.running()')));
    await page.evaluate(() => {
      delete document.hidden;
      document.dispatchEvent(new Event('visibilitychange'));
    });
    await until('the loop to run', () => stage(page, 's.running()'));
  });
  await check('opening a page pauses the 3D view and closing it runs again', async () => {
    await orbit(page, service.app);
    await moon(page, 'logs').click();
    await layer(page, 'logs').waitFor();
    await until(
      'the loop to rest behind the page',
      async () => !(await stage(page, 's.running()')),
    );
    await page.keyboard.press('Escape');
    await layer(page).waitFor({state: 'detached'});
    await until('the loop to run again', () => stage(page, 's.running()'));
  });
  await check('the transmission can be stopped at three points without an error', async () => {
    const errors = [];
    const note = (error) => errors.push(String(error));
    page.on('pageerror', note);
    try {
      await orbit(page, service.app);
      await moon(page, 'history').click();
      await layer(page, 'history').waitFor();
      const has = await page.evaluate(() => Boolean(window.nightagentMoon.transmission));
      assert.ok(has, 'window.nightagentMoon.transmission is missing');
      for (const at of [0.2, 0.5, 0.9]) {
        await page.evaluate((point) => window.nightagentMoon.transmission.seek(point), at);
        await pause(100);
        const now = await page.evaluate(() => window.nightagentMoon.transmission.progress());
        assert.ok(Math.abs(now - at) < 0.05, `seek(${at}) stands at ${now}`);
      }
      await page.evaluate(() => window.nightagentMoon.transmission.reset());
      assert.deepEqual(errors, []);
    } finally {
      page.off('pageerror', note);
    }
  });
  await check(
    'leaving for the classic interface frees the scene: 0 geometries and 0 textures are left',
    async () => {
      await orbit(page, service.app);
      const left = await page.evaluate(() => window.nightagentMoon.stage.dispose());
      assert.deepEqual(left, {geometries: 0, textures: 0});
      await page.goto(service.app + '?ui=classic');
      await page.locator('nav').first().waitFor();
      assert.equal(await page.locator('.moon-home').count(), 0);
    },
  );
}

module.exports = {checkOrbit};
