'use strict';

// The checks of Moon mode that need no 3D: the plain view, the real pages in the layer, the keyboard, the
// browser's Back, the addresses, the switch between the interfaces and the phone. They run in a browser without
// WebGL, so the answer does not depend on the graphics of the machine. e2e-moon.cjs starts the browser and
// passes the context in; this file starts none.

const assert = require('node:assert/strict');
const {until} = require('./e2e-locator.cjs');
const {limit} = require('./e2e-time.cjs');
const {
  layer,
  moon,
  onMoon,
  pause,
  phone,
  desktop,
  sideways,
  small,
  titleFocused,
  visit,
  where,
} = require('./e2e-moon-support.cjs');

const MOONS = ['runs', 'history', 'schedules', 'logs'];
// Says which step of a flow a failure belongs to.
const step = (label, done) =>
  Promise.resolve(done).catch((error) => {
    error.message = `${label}: ${error.message}`;
    throw error;
  });
const role = (scope, kind, name) => scope.getByRole(kind, {name, exact: true});
// A tab may carry a count after its name ("Drafts 2").
const tabNamed = (scope, name) => scope.getByRole('tab', {name: new RegExp(`^${name}\\b`)});

// One place that reads the address the way a person sees it: the page, the tab and the hash.
const place = async (page) => {
  const {params, hash} = await where(page);
  return `${params.page || ''}/${params.tab || ''}${hash}`;
};

async function opens(page, id) {
  await layer(page, id).waitFor();
  await until('the title to have the focus', () => titleFocused(page));
}

async function homeAgain(page, id) {
  await layer(page).waitFor({state: 'detached'});
  await moon(page, id).waitFor();
  await until(`the focus to be on the ${id} moon`, () => onMoon(page, id));
}

async function tabTo(page, id) {
  for (let step = 0; step < 16; step += 1) {
    await page.keyboard.press('Tab');
    if (await onMoon(page, id)) return;
  }
  assert.fail(`Tab did not reach the ${id} moon in 16 presses`);
}

async function home(service, page) {
  await visit(page, service.app);
  await page.locator('[data-view]').first().waitFor();
}

async function checkHome({check}, service, page, reason) {
  await check(
    'the plain view: one button per page, with a name and a hint, and no Projects',
    async () => {
      await home(service, page);
      assert.equal(await page.locator('[data-view]').first().getAttribute('data-view'), 'plain');
      const ids = await page
        .locator('[data-moon]')
        .evaluateAll((all) => all.map((one) => one.dataset.moon));
      assert.deepEqual(ids, MOONS);
      for (const id of MOONS) {
        assert.ok(
          (await moon(page, id).locator('.word-name').innerText()).trim(),
          `${id} has no name`,
        );
        // A hint says something true of the night; Schedules has none while no schedule is on.
        if (id === 'runs' || id === 'history')
          assert.ok((await moon(page, id).locator('.word-hint').count()) > 0, `${id} has no hint`);
      }
    },
  );
  await check('the plain view says why it is plain', async () => {
    await home(service, page);
    const text = (await page.locator('.moon-help').innerText()).trim();
    assert.match(text, reason);
    assert.equal(
      await page.evaluate(() => typeof window.nightagentMoon),
      'undefined',
      'the test hook is there without ?force',
    );
  });
}

async function checkKeyboard({check}, service, page) {
  await check(
    'keyboard only: Tab to a moon, arrows, Enter opens the real page, the title has the focus, Esc returns',
    async () => {
      await home(service, page);
      await tabTo(page, 'runs');
      await page.keyboard.press('ArrowRight');
      assert.ok(await onMoon(page, 'history'), 'ArrowRight did not move to History');
      await page.keyboard.press('ArrowLeft');
      assert.ok(await onMoon(page, 'runs'), 'ArrowLeft did not move back to Runs');
      await page.keyboard.press('Enter');
      await opens(page, 'runs');
      // The real Prompts page, with the prompts of the fixtures, stands in the layer.
      await layer(page, 'runs').locator('[data-route="prompts"]').waitFor();
      await tabNamed(layer(page, 'runs'), 'Queue').waitFor();
      assert.match(await page.title(), /NightAgent/);
      await page.keyboard.press('Escape');
      await homeAgain(page, 'runs');
    },
  );
  await check(
    'the header button "Back to the moon" goes home and gives the focus to the moon',
    async () => {
      await home(service, page);
      await moon(page, 'schedules').click();
      await opens(page, 'schedules');
      await role(page, 'button', 'Back to the moon').click();
      await homeAgain(page, 'schedules');
    },
  );
  await check(
    'the logo in the header of a page goes home and gives the focus to the moon',
    async () => {
      await home(service, page);
      await moon(page, 'schedules').click();
      await opens(page, 'schedules');
      await role(page, 'button', 'NightAgent').click();
      await homeAgain(page, 'schedules');
    },
  );
  await check("the browser's Back closes the page and Forward opens it again", async () => {
    await home(service, page);
    await moon(page, 'logs').click();
    await opens(page, 'logs');
    await page.goBack();
    await homeAgain(page, 'logs');
    await page.goForward();
    await layer(page, 'logs').waitFor();
  });
  await check(
    'every page opens from its moon and leaves by Esc, with the real page inside',
    async () => {
      for (const id of MOONS) {
        await home(service, page);
        await moon(page, id).focus();
        await page.keyboard.press('Enter');
        await opens(page, id);
        await step(
          `the page of ${id}`,
          layer(page, id)
            .locator('main h1, main [data-route]')
            .first()
            .waitFor({state: 'attached'}),
        );
        await page.keyboard.press('Escape');
        await homeAgain(page, id);
      }
    },
  );
}

async function checkAddresses({check}, service, page) {
  const table = [
    ['&page=runs&tab=queue', 'runs', '#prompts', 'queue'],
    ['&page=runs&tab=drafts', 'runs', '#prompts/waiting', 'drafts'],
    ['&page=history&tab=reports', 'history', '#reports', 'reports'],
    ['&page=history&tab=runs', 'history', '#runs', 'runs'],
    ['&page=prompts', 'runs', '#prompts/waiting', 'drafts'],
    ['&page=queue', 'runs', '#prompts', 'queue'],
    ['&page=reports', 'history', '#reports', 'reports'],
    ['&page=activity', 'logs', '#activity', ''],
    ['&page=schedules', 'schedules', '#schedules', ''],
    ['&page=projects', 'settings', '#settings/projects', ''],
  ];
  await check(
    'direct addresses and their aliases open the page, the tab and write both names',
    async () => {
      const wrong = [];
      for (const [query, id, hash, tab] of table) {
        await visit(page, service.app, query);
        await layer(page, id).waitFor();
        const got = await where(page);
        if (got.hash !== hash || (got.params.tab || '') !== tab || got.params.page !== id)
          wrong.push(
            `${query} gave page=${got.params.page} tab=${got.params.tab || ''} ${got.hash}`,
          );
      }
      assert.deepEqual(wrong, []);
    },
  );
  await check(
    'an unknown page name opens the home, and an unknown hash says "Page not found"',
    async () => {
      await visit(page, service.app, '&page=nonsense');
      await moon(page, 'runs').waitFor();
      assert.equal(await layer(page).count(), 0);
      await visit(page, service.app, '', '#no/such/page');
      await layer(page).waitFor();
      await page.getByText('Page not found').first().waitFor();
    },
  );
  await check('the query follows the hash when the person moves inside a page', async () => {
    await visit(page, service.app, '&page=runs&tab=queue');
    await tabNamed(layer(page, 'runs'), 'Drafts').click();
    await until(
      'page and tab to follow',
      async () => (await place(page)) === 'runs/drafts#prompts/waiting',
    );
    await tabNamed(layer(page, 'runs'), 'Queue').click();
    await until(
      'page and tab to follow back',
      async () => (await place(page)) === 'runs/queue#prompts',
    );
  });
  await check('History has the tabs Runs and Reports, and a tab changes at once', async () => {
    await visit(page, service.app, '&page=history');
    const tabs = role(layer(page, 'history'), 'tablist', 'History views');
    await tabs.waitFor();
    await role(tabs, 'tab', 'Reports').click();
    await until(
      'Reports in the address',
      async () => (await place(page)) === 'history/reports#reports',
    );
    assert.equal(await role(tabs, 'tab', 'Reports').getAttribute('aria-selected'), 'true');
    await role(tabs, 'tab', 'Runs').click();
    await until('Runs in the address', async () => (await place(page)) === 'history/runs#runs');
  });
}

// The report itself, in its frame, and not only its address.
const reportOf = (page) => layer(page, 'history').locator('[data-route="report"] iframe');

async function checkWalk({check}, service, page, seeded) {
  await check(
    'a run, its step and its report open inside History, and Back walks the same way',
    async () => {
      await home(service, page);
      await moon(page, 'history').click();
      await opens(page, 'history');
      const runs = layer(page, 'history').locator(`a[href="#run/${seeded.run}"]`).first();
      await runs.click();
      await until('the run page', async () => (await where(page)).hash.startsWith('#run/'));
      assert.equal(await layer(page).count(), 1);
      assert.equal(
        await page.locator('[data-moon-page]').getAttribute('data-moon-page'),
        'history',
      );
      // The run page links to the report of each step whose report is ready, and to the step itself.
      const report = layer(page, 'history').locator('a[href$="/report"]').first();
      await report.waitFor();
      await report.click();
      await until('a report address', async () => /\/report$/.test((await where(page)).hash));
      await reportOf(page).waitFor();
      assert.equal(
        await page.locator('[data-moon-page]').getAttribute('data-moon-page'),
        'history',
      );
      await page.goBack();
      await until('the run again', async () => (await where(page)).hash.startsWith('#run/'));
      const step = layer(page, 'history').locator('a[href^="#step/"]').first();
      await step.waitFor();
      await step.click();
      await until('the step page', async () => (await where(page)).hash.startsWith('#step/'));
      assert.equal((await where(page)).params.page, 'history');
      await page.goBack();
      await until('the run once more', async () => (await where(page)).hash.startsWith('#run/'));
      await page.goBack();
      await until('the list of runs', async () => (await where(page)).hash === '#runs');
      // The list of reports leads to the same page, and Back to the list.
      await role(layer(page, 'history'), 'tab', 'Reports').click();
      const entry = role(layer(page, 'history'), 'list', 'Reports').getByRole('link').first();
      await entry.click();
      await reportOf(page).waitFor();
      await page.goBack();
      await entry.waitFor();
      await page.goBack();
      await until('the list of runs again', async () => (await where(page)).hash === '#runs');
      await page.goBack();
      await layer(page).waitFor({state: 'detached'});
    },
  );
}

async function checkGuardsAndMenus({check}, service, page) {
  async function dirtyDraft() {
    await visit(page, service.app, '', '#prompts');
    await layer(page, 'runs').waitFor();
    await role(layer(page, 'runs'), 'button', 'Add a prompt').first().click();
    const field = layer(page, 'runs').locator('textarea').first();
    await field.fill('# Keep this');
    return field;
  }
  const asks = () => page.getByText('Discard unsaved prompt changes?').first();
  // Esc in the page "Add a prompt" is the page's own: it asks, and "Discard and leave" cancels the adding and goes
  // to the Queue. A second Esc there goes home.
  await check(
    'a dirty draft in Runs, then Esc: the question appears, "Keep editing" keeps the text, "Discard and leave" leaves the draft, and Esc goes home',
    async () => {
      const field = await dirtyDraft();
      await page.locator('[data-moon-page]').focus();
      await page.keyboard.press('Escape');
      await step('the question after Esc', asks().waitFor());
      await pause(400); // the layer must not have left under the question
      assert.equal(
        await layer(page, 'runs').count(),
        1,
        'the page left while the question was open',
      );
      await step('Keep editing', role(page, 'button', 'Keep editing').click());
      await step('the question to go', asks().waitFor({state: 'detached'}));
      assert.equal(await field.inputValue(), '# Keep this');
      await page.locator('[data-moon-page]').focus();
      await page.keyboard.press('Escape');
      await step('the question after the second Esc', asks().waitFor());
      await step('Discard and leave', role(page, 'button', 'Discard and leave').click());
      await step(
        'the draft to be left',
        until('the draft to be left', async () => !(await where(page)).hash.includes('/add')),
      );
      assert.equal(
        await layer(page).count(),
        1,
        'Discard and leave ended in a page other than Runs: ' + (await where(page)).hash,
      );
      await page.locator('[data-moon-page]').focus();
      await page.keyboard.press('Escape');
      await step('home after the last Esc', layer(page).waitFor({state: 'detached'}));
      await moon(page, 'runs').waitFor();
    },
  );
  await check(
    'a dirty draft and the header button: the same question, and Back does not lose the text',
    async () => {
      const field = await dirtyDraft();
      await role(page, 'button', 'Back to the moon').click();
      await asks().waitFor();
      await role(page, 'button', 'Keep editing').click();
      assert.equal(await field.inputValue(), '# Keep this');
      await role(page, 'button', 'Back to the moon').click();
      await asks().waitFor();
      await role(page, 'button', 'Discard and leave').click();
      await layer(page).waitFor({state: 'detached'});
    },
  );
  await check(
    'a menu inside a page: Esc closes the menu only, a second Esc goes home',
    async () => {
      await visit(page, service.app, '&page=history&tab=runs');
      const open = layer(page, 'history')
        .getByRole('button', {name: /Run again/})
        .first();
      await open.waitFor();
      await open.click();
      const menu = page.locator('[role=menu]').first();
      await menu.waitFor();
      await page.keyboard.press('Escape');
      await menu.waitFor({state: 'detached'});
      await pause(400);
      assert.equal(await layer(page, 'history').count(), 1, 'Esc closed the menu and the page');
      await page.locator('[data-moon-page]').focus();
      await page.keyboard.press('Escape');
      await layer(page).waitFor({state: 'detached'});
    },
  );
}

async function checkSettings({check}, service, page) {
  await check(
    'Settings opens from the gear ("All settings" when there is a panel) and saves inside the layer',
    async () => {
      await home(service, page);
      await role(page, 'button', 'Settings').click();
      await page.locator('[data-gear]').getByRole('link', {name: 'All settings'}).click();
      await layer(page, 'settings').waitFor();
      const appearance = role(layer(page, 'settings'), 'tab', 'Appearance');
      await appearance.click();
      const group = role(layer(page, 'settings'), 'radiogroup', 'Theme');
      // The group is there at once with the built-in theme. The others come with a request of their own.
      const others = group.locator('input[type=radio]:not(:checked)');
      await until('a theme to choose', async () => (await others.count()) > 0, limit(10000));
      const theme = await others.last().getAttribute('value');
      await group.locator(`input[type=radio][value="${theme}"]`).check({force: true});
      const bar = role(page, 'region', 'Unsaved changes');
      await bar.waitFor();
      const box = await bar.boundingBox();
      assert.ok(
        box && box.y + box.height <= desktop.height + 1,
        'the save bar is not in the window',
      );
      await bar.getByRole('button', {name: /^Save/}).click();
      await bar.waitFor({state: 'detached'});
      assert.equal(await layer(page, 'settings').count(), 1, 'saving left the layer');
    },
  );
}

async function checkInterface({check}, service, page) {
  await check(
    'the switch in classic Settings stores the choice, survives a reload, and ?ui=classic wins for one visit',
    async () => {
      await page.goto(service.app + '?ui=classic#settings');
      await role(page, 'tab', 'Appearance').click();
      await page.locator('[data-interface-switch]').waitFor();
      await page.locator('[data-interface-switch]').getByText('Moon', {exact: true}).click();
      await page.locator('.moon-home, [data-moon-page]').first().waitFor({state: 'attached'});
      assert.equal(await page.evaluate(() => localStorage.getItem('nightagent.interface')), 'moon');
      await page.goto(service.app);
      await moon(page, 'runs').waitFor();
      await page.reload();
      await moon(page, 'runs').waitFor();
      await page.goto(service.app + '?ui=classic');
      await page.locator('nav').first().waitFor();
      assert.equal(await page.locator('.moon-home').count(), 0, '?ui=classic did not win');
      assert.equal(
        await page.evaluate(() => localStorage.getItem('nightagent.interface')),
        'moon',
        '?ui=classic was stored',
      );
      await page.goto(service.app);
      await moon(page, 'runs').waitFor();
      // Back to classic for the rest of the run.
      await page.evaluate(() => localStorage.setItem('nightagent.interface', 'classic'));
      await page.goto(service.app);
      await page.locator('nav').first().waitFor();
      assert.equal(await page.locator('.moon-home').count(), 0);
    },
  );
  await check(
    'the switch in the gear panel stores Classic and opens the classic interface',
    async () => {
      await home(service, page);
      await role(page, 'button', 'Settings').click();
      const panel = page.locator('[data-gear]');
      await step('the panel of the gear', panel.waitFor());
      await panel.locator('[data-interface-switch]').getByText('Classic', {exact: true}).click();
      await page.locator('nav').first().waitFor();
      await until(
        'the choice to be stored',
        async () =>
          (await page.evaluate(() => localStorage.getItem('nightagent.interface'))) === 'classic',
      );
      assert.equal(await page.locator('.moon-home').count(), 0);
    },
  );
}

async function checkPhone({check}, service, page) {
  await check(
    '390 x 844: no sideways scrolling and targets of 44 px at the home and in each page',
    async () => {
      await page.setViewportSize(phone);
      const bad = [];
      await home(service, page);
      if (await sideways(page)) bad.push('home scrolls sideways');
      bad.push(...(await small(page, '[data-moon], .moon-gear')).map((one) => 'home ' + one));
      for (const id of MOONS) {
        await moon(page, id).click();
        await opens(page, id);
        await pause(300);
        if (await sideways(page)) bad.push(`${id} scrolls sideways`);
        bad.push(
          ...(await small(page, '.moon-page-head button, .moon-page-head [role=tab]')).map(
            (one) => `${id} ${one}`,
          ),
        );
        await page.goBack();
        await layer(page).waitFor({state: 'detached'});
      }
      await page.setViewportSize(desktop);
      assert.deepEqual(bad, []);
    },
  );
}

async function checkZoom({check}, service, page) {
  await check(
    '320 x 180, as at a zoom of 400 %: an arrow key brings the moon with the focus into sight',
    async () => {
      await page.setViewportSize({width: 320, height: 180});
      try {
        await home(service, page);
        for (const id of MOONS) {
          await page.keyboard.press('ArrowDown');
          await until(`the focus to be on the ${id} moon`, () => onMoon(page, id));
          await until(`the ${id} moon to be in sight`, async () => {
            const box = await moon(page, id).boundingBox();
            return box && box.y + box.height / 2 > 0 && box.y + box.height / 2 < 180;
          });
        }
      } finally {
        await page.setViewportSize(desktop);
      }
    },
  );
}

async function checkGear({check}, service, page) {
  await check(
    'a low window: the gear stays in its corner, and the list scrolls clear of it',
    async () => {
      const bad = [];
      try {
        // A phone on its side, a laptop at a zoom of 200 %, a small phone.
        for (const [width, height] of [
          [667, 375],
          [640, 400],
          [320, 568],
        ]) {
          await page.setViewportSize({width, height});
          await home(service, page);
          const at = (share) =>
            page.evaluate((share) => {
              const room = document.querySelector('.moon-home');
              room.scrollTop = share * room.scrollHeight;
              const gear = document.querySelector('.moon-gear').getBoundingClientRect();
              const cards = [...document.querySelectorAll('[data-moon]')];
              const last = Math.max(...cards.map((card) => card.getBoundingClientRect().bottom));
              return {scrolled: room.scrollTop, top: gear.top, last};
            }, share);
          const before = await at(0);
          const after = await at(1);
          assert.ok(after.scrolled > 0, `${width} x ${height} does not scroll`);
          if (Math.abs(after.top - before.top) > 1)
            bad.push(`${width} x ${height}: the gear went from ${before.top} to ${after.top}`);
          if (after.last > after.top - 8)
            bad.push(
              `${width} x ${height}: a card ends at ${after.last}, the gear is at ${after.top}`,
            );
        }
      } finally {
        await page.setViewportSize(desktop);
      }
      assert.deepEqual(bad, []);
    },
  );
}

async function checkMotion({check}, service, browser) {
  await check(
    'reduced motion: the home is still, nothing animates, and the page just fades in',
    async () => {
      const context = await browser.newContext({
        locale: 'en-US',
        viewport: desktop,
        reducedMotion: 'reduce',
      });
      const page = await context.newPage();
      try {
        await home(service, page);
        assert.equal(await page.locator('.moon-home').getAttribute('data-motion'), 'still');
        await moon(page, 'runs').click();
        await opens(page, 'runs');
        await pause(limit(500));
        const running = await page.evaluate(
          () => document.getAnimations().filter((one) => one.playState === 'running').length,
        );
        assert.equal(running, 0, `${running} animations still run`);
        assert.equal(
          await page.evaluate(
            () => getComputedStyle(document.querySelector('[data-moon-page]')).opacity,
          ),
          '1',
        );
      } finally {
        await context.close();
      }
    },
  );
}

module.exports = {
  checkAddresses,
  checkGear,
  checkGuardsAndMenus,
  checkHome,
  checkInterface,
  checkKeyboard,
  checkMotion,
  checkPhone,
  checkSettings,
  checkWalk,
  checkZoom,
};
