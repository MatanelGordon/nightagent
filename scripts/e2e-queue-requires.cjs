'use strict';

// The setting "Last run must succeed" of a prompt of the queue: the switch in the List
// changes the arrow in the Flow and the stored value, a queue that changed meanwhile is
// refused with 412 and the switch then shows what is stored, and on a phone the card
// shows the switch and a chip without a horizontal scroll bar. Motion is reduced.

const assert = require('node:assert/strict');
const {launch} = require('./e2e-browser.cjs');
const {until} = require('./e2e-locator.cjs');
const {dailySchedule, withService} = require('./e2e-schedule-support.cjs');
const {printPageState} = require('./e2e-page-diagnostics.cjs');
const {limit} = require('./e2e-time.cjs');

const NAME = 'Last run must succeed';
const HELPER = 'On: skipped if the step before it fails. Off: it runs anyway.';
const RULE = 'Runs only if the previous step succeeded';
const BADGE = '✓ must succeed';
const CHANGED = 'The queue changed meanwhile. The switch shows what is stored; try again.';

async function fits(page) {
  const [width, available] = await page.evaluate(async () => {
    await document.fonts.ready;
    return [document.documentElement.scrollWidth, document.documentElement.clientWidth];
  });
  assert.ok(width <= available, page.url() + ': ' + width + 'px exceeds ' + available + 'px');
}

async function exercise({context, app, api}) {
  const errors = [];
  const page = await context.newPage();
  // The Queue opens as a List with three steps or fewer; this script begins in the Flow.
  await page.addInitScript(() => localStorage.setItem('nightagent.flow.view.queue', 'flow'));
  page.on('pageerror', (error) => errors.push(String(error)));
  await page.emulateMedia({reducedMotion: 'reduce'});
  const phone = page.viewportSize().width === 390;
  const request = async (endpoint, method = 'GET', data, headers) => {
    const reply = await context.request.fetch(api + endpoint, {method, data, headers});
    assert.ok(reply.ok(), method + ' ' + endpoint + ' returned ' + reply.status());
    return reply.json();
  };
  const stored = async () => {
    const {entries} = await request('/queue');
    return entries.map((entry) => [entry.name, entry.requires_success]);
  };
  const storedIs = (value) =>
    until(
      'requires_success ' + value + ' in the queue',
      async () =>
        JSON.stringify(await stored()) ===
        JSON.stringify([
          ['first.md', false],
          ['second.md', value],
        ]),
      limit(8000),
    );
  try {
    // 1. Two prompts, the second after the first. Working hours are closed, so both wait.
    const first = await request('/queue', 'POST', {
      name: 'first.md',
      content: '# First\n',
      new_chain: true,
    });
    const second = await request('/queue', 'POST', {
      name: 'second.md',
      content: '# Second\n',
      after: [first.entry.id],
    });
    assert.equal(second.entry.requires_success, false, 'a new prompt runs anyway by default');
    await page.goto(app + '#prompts');

    const list = page.getByRole('list', {
      name: phone ? 'Queue as a vertical flow' : 'Queue as a list',
      exact: true,
    });
    const toggle = list.getByRole('switch', {name: NAME, exact: true});
    const view = (name) => page.getByRole('button', {name, exact: true}).click();
    const shows = (value) =>
      until(
        'the switch shows ' + value,
        async () => (await toggle.getAttribute('aria-checked')) === String(value),
        limit(8000),
      );
    const arrows = page.locator('.svelte-flow__edge');
    const special = page.locator('.svelte-flow__edge.edge-requires');
    const badge = page.locator('[data-requires-badge]');

    if (phone) {
      // 7. A phone has no canvas: the card has the switch, its helper and, once on, a chip.
      await toggle.waitFor();
      assert.equal(
        await list.getByRole('switch').count(),
        1,
        'only the prompt that waits has a switch',
      );
      await list.getByText(HELPER, {exact: true}).waitFor();
      await shows(false);
      assert.equal(await list.locator('[data-requires-chip]').count(), 0);
      await fits(page);
      await toggle.click();
      await shows(true);
      await storedIs(true);
      const chip = list.locator('[data-requires-chip]');
      await chip.waitFor();
      assert.equal(await chip.textContent(), BADGE);
      assert.equal(await chip.getAttribute('title'), RULE);
      const box = await toggle.boundingBox();
      assert.ok(box.width >= 44 && box.height >= 44, 'the switch is a target of 44 px on a phone');
      await fits(page);
      await toggle.click();
      await shows(false);
      await storedIs(false);
      await fits(page);
      assert.deepEqual(errors, []);
      return;
    }

    // 2. In the List, the switch is off; turning it on stores the value.
    await view('List');
    await toggle.waitFor();
    assert.equal(
      await list.getByRole('switch').count(),
      1,
      'only the prompt that waits has a switch',
    );
    await list.getByText(HELPER, {exact: true}).waitFor();
    await shows(false);
    await toggle.click();
    await shows(true);
    // 4. The stored value.
    await storedIs(true);

    // 3. In the Flow, the arrow is the special one: a badge in words, the rule as hover text
    // and in its accessible name, a thicker line and another head than a plain arrow has.
    await view('Flow');
    await special.waitFor({state: 'attached'});
    assert.equal(await arrows.count(), 1);
    assert.equal(
      await special.getAttribute('aria-label'),
      'From 1a first.md to 2a second.md. ' + RULE,
    );
    assert.equal(await special.locator('title').textContent(), RULE);
    await badge.waitFor();
    assert.equal(await badge.textContent(), BADGE);
    assert.equal(await badge.getAttribute('title'), RULE);
    // The badge stands in the gap between the two steps and covers neither.
    const clear = await page.evaluate(() => {
      const mark = document.querySelector('[data-requires-badge]').getBoundingClientRect();
      return [...document.querySelectorAll('.svelte-flow__node')].every((node) => {
        const box = node.getBoundingClientRect();
        return (
          mark.right <= box.left ||
          mark.left >= box.right ||
          mark.bottom <= box.top ||
          mark.top >= box.bottom
        );
      });
    });
    assert.ok(clear, 'the badge covers a step');
    const drawn = (edge) =>
      edge.locator('path.svelte-flow__edge-path').evaluate((path) => {
        const style = getComputedStyle(path);
        return {
          width: parseFloat(style.strokeWidth),
          head: path.getAttribute('marker-end') || '',
          animation: style.animationName,
        };
      });
    const thick = await drawn(special);
    assert.equal(thick.width, 2.5);
    assert.match(thick.head, /arrowclosed/);
    // 8. With reduced motion nothing of the arrow moves.
    assert.equal(thick.animation, 'none');
    assert.equal(
      await badge.evaluate((element) => getComputedStyle(element).animationName),
      'none',
    );
    const legend = page.getByRole('list', {name: 'Arrows', exact: true});
    assert.deepEqual(await legend.getByRole('listitem').allTextContents(), [
      'Thin arrow: runs when the previous step ends, also after a failure',
      'Thick arrow with ✓: runs only if the previous step succeeded',
    ]);
    await fits(page);

    // 5. Off again: the plain arrow, and the stored value is false.
    await view('List');
    await shows(true);
    await toggle.click();
    await shows(false);
    await storedIs(false);
    await view('Flow');
    await arrows.first().waitFor({state: 'attached'});
    await until(
      'the special arrow is gone',
      async () => (await special.count()) === 0,
      limit(8000),
    );
    assert.equal(await badge.count(), 0);
    const thin = await drawn(arrows.first());
    assert.ok(thin.width < thick.width, 'the plain arrow is thinner');
    assert.doesNotMatch(thin.head, /arrowclosed/);
    await legend.waitFor();

    // 6. A page that shows an older queue is refused with 412: it says so, reads the queue
    // again, and the switch shows the stored value and not the one that was asked for.
    await view('List');
    await shows(false);
    const {revision} = await request('/queue');
    const stale = await context.request.fetch(api + '/queue/' + second.entry.id, {
      method: 'PUT',
      data: {requires_success: true},
      headers: {'If-Match': '"0000000000000000"'},
    });
    assert.deepEqual([stale.status(), (await stale.json()).code], [412, 'queue_changed']);
    await page.route(
      '**/api/queue/' + second.entry.id,
      (route) =>
        route.continue({headers: {...route.request().headers(), 'if-match': '"0000000000000000"'}}),
      {times: 1},
    );
    const refused = page.waitForResponse(
      (reply) => reply.request().method() === 'PUT' && reply.status() === 412,
    );
    await toggle.click();
    await refused;
    await page.getByText(CHANGED, {exact: true}).first().waitFor();
    await shows(false);
    await storedIs(false);
    assert.equal((await request('/queue')).revision, revision, 'a refused change stored nothing');
    // The next try, under the revision the page has read again, is stored.
    await toggle.click();
    await shows(true);
    await storedIs(true);
    assert.deepEqual(errors, []);
  } catch (error) {
    await printPageState(page);
    throw error;
  }
}

async function main() {
  const browser = await launch();
  try {
    const port = Number(process.env.NIGHTAGENT_E2E_QUEUE_REQUIRES_PORT || 18424);
    for (const viewport of [
      {width: 1440, height: 1000},
      {width: 390, height: 844},
    ]) {
      await withService(
        browser,
        {basePath: '', port, schedule: dailySchedule(), viewport},
        exercise,
      );
    }
    console.log(
      'Last run must succeed: switch, arrow and stored value agree at desktop and phone widths.',
    );
  } finally {
    await browser.close();
  }
}

main().catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
