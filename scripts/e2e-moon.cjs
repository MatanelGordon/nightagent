'use strict';

// Moon mode, in the real app with the fixtures, in three browsers:
//   no WebGL      the plain view, the keyboard, the real pages in the layer, Back, the addresses, the guards of
//                 unsaved work, Settings, the switch between the interfaces, the phone, reduced motion, and what
//                 the classic interface loads (nothing of Moon mode)
//   the default   what the browser does by itself: whatever 3D it has, the home is usable
//   software GL   ?ui=moon&force draws the orbit; without ?force the same browser shows the plain view
// A check that the app fails is a finding: it is kept and marked in the summary, and the test fails with it.
// The flows are in e2e-moon-plain.cjs, e2e-moon-orbit.cjs and e2e-moon-loads.cjs, which start no browser.

const assert = require('node:assert/strict');
const {launch} = require('./e2e-browser.cjs');
const {watch} = require('./e2e-chain-support.cjs');
const {until} = require('./e2e-locator.cjs');
const {limit} = require('./e2e-time.cjs');
const {dailySchedule, withService} = require('./e2e-schedule-support.cjs');
const plain = require('./e2e-moon-plain.cjs');
const loads = require('./e2e-moon-loads.cjs');
const {checkOrbit} = require('./e2e-moon-orbit.cjs');
const {checks, desktop, moon, seed, visit, withModel} = require('./e2e-moon-support.cjs');

const port = Number(process.env.NIGHTAGENT_E2E_MOON_PORT || 18433);

// What a browser says about its graphics: whether WebGL 2 starts, and with which renderer.
const graphics = (page) =>
  page.evaluate(() => {
    const context = document.createElement('canvas').getContext('webgl2');
    const info = context && context.getExtension('WEBGL_debug_renderer_info');
    return {
      webgl2: Boolean(context),
      renderer: info ? String(context.getParameter(info.UNMASKED_RENDERER_WEBGL)) : '',
    };
  });

async function newPage(browser, service) {
  const context = await browser.newContext({locale: 'en-US', viewport: desktop});
  context.setDefaultTimeout(limit(18000));
  const verify = watch(context, service.host);
  return {context, page: await context.newPage(), verify};
}

async function exercise(browsers, service, {check, summary}) {
  const seeded = await seed(service);
  const bare = await newPage(browsers.off, service);
  const auto = await newPage(browsers.default, service);
  const soft = await newPage(browsers.software, service);
  const all = [bare, auto, soft];
  try {
    await bare.page.goto(service.app + '?ui=classic');
    await auto.page.goto(service.app + '?ui=classic');
    await soft.page.goto(service.app + '?ui=classic');

    console.log('\nThe browsers');
    await check(
      'the flags: "off" has no WebGL 2, "software" has it, drawn by the CPU',
      async () => {
        const off = await graphics(bare.page);
        const software = await graphics(soft.page);
        const by = await graphics(auto.page);
        console.log(
          `        off ${JSON.stringify(off)}, default ${JSON.stringify(by)}, software ${JSON.stringify(software)}`,
        );
        assert.equal(off.webgl2, false, 'WebGL 2 starts with webgl: off');
        assert.equal(software.webgl2, true, 'WebGL 2 does not start with webgl: software');
        assert.match(software.renderer, /swiftshader|llvmpipe|software/i, software.renderer);
      },
    );

    console.log('\nNo WebGL: the plain view');
    await plain.checkHome({check}, service, bare.page, /no 3D graphics/);
    await plain.checkKeyboard({check}, service, bare.page);
    await plain.checkAddresses({check}, service, bare.page);
    await plain.checkWalk({check}, service, bare.page, seeded);
    await plain.checkGuardsAndMenus({check}, service, bare.page);
    await plain.checkSettings({check}, service, bare.page);
    await plain.checkInterface({check}, service, bare.page);
    await plain.checkPhone({check}, service, bare.page);
    await plain.checkZoom({check}, service, bare.page);
    await plain.checkGear({check}, service, bare.page);
    await plain.checkMotion({check}, service, browsers.off);

    console.log('\nWhat is loaded');
    await check(
      'the classic interface requests no script or style of Moon mode, or of three.js',
      () => loads.classicLoadsNothingOfMoon(service, bare.context),
    );
    await check('the textures answer 200 as image/webp and may be kept for good', () =>
      loads.texturesAreImages(service, bare.context),
    );

    console.log('\nThe default browser');
    await check(
      'the home works with what the browser has: a moon opens the real page and Esc comes back',
      async () => {
        await visit(auto.page, service.app);
        await auto.page.locator('[data-view]').first().waitFor();
        await moon(auto.page, 'schedules').waitFor();
        // The moons can be used while the 3D view is still loading, so they do not say that it is there.
        await until(
          'the plain or the 3D view',
          async () =>
            ['plain', 'orbit'].includes(
              await auto.page.locator('.moon-home').getAttribute('data-view'),
            ),
          limit(60000),
        );
        await moon(auto.page, 'schedules').focus();
        await auto.page.keyboard.press('Enter');
        await auto.page.locator('[data-moon-page="schedules"]').waitFor();
        await auto.page.keyboard.press('Escape');
        await auto.page.locator('[data-moon-page]').waitFor({state: 'detached'});
      },
    );

    console.log('\nSoftware WebGL');
    await checkOrbit({check}, service, soft.page);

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
  const browsers = {
    off: await launch({webgl: 'off'}),
    default: await launch(),
    software: await launch({webgl: 'software'}),
  };
  let passed = false;
  try {
    const results = checks();
    await withModel((report) => {
      const schedule = dailySchedule();
      const options = {basePath: '', port, schedule, viewport: desktop, more: {report}};
      return withService(browsers.off, options, (service) =>
        exercise(browsers, service, results).then((ok) => (passed = ok)),
      );
    });
  } finally {
    for (const browser of Object.values(browsers)) await browser.close();
  }
  if (!passed) process.exitCode = 1;
}

main().catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
