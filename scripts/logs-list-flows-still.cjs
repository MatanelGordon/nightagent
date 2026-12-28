'use strict';

// The bars above the list keep still: nothing in them moves when counts, choices
// or rows arrive, when a source is switched, or while a load is slow, and a filter
// that is set or cleared leaves the top of the list where it is.

const assert = require('node:assert/strict');
const {
  MINUTE,
  HOUR,
  stateLine,
  body,
  logsPage,
  loads,
  settled,
  listed,
  STEPS,
  mixed,
} = require('./logs-list-flows-common.cjs');
const {limit} = require('./e2e-time.cjs');
const {openLogControls} = require('./e2e-locator.cjs');

// A door in front of the answers of a range: shut holds them back, open lets them go.
function door() {
  let wait = Promise.resolve();
  let open = () => {};
  return {
    pass: () => wait,
    shut() {
      wait = new Promise((resolve) => {
        open = resolve;
      });
    },
    open: () => open(),
  };
}

// The place and size of every control of the two bars, and of the list, on the page.
const boxes = (page) =>
  page.evaluate(async () => {
    await document.fonts.ready;
    const round = (value) => Math.round(value * 10) / 10;
    const bars = [
      document.querySelector('[data-area=range]').parentElement,
      document.querySelector('[data-filters]'),
    ];
    const found = {};
    for (const element of bars.flatMap((bar) => [
      ...bar.querySelectorAll(
        'button, input, summary, [data-pick], [data-area=range], [role=group]',
      ),
    ])) {
      const box = element.getBoundingClientRect();
      if (!box.width || !box.height || !element.checkVisibility()) continue; // not what a closed menu holds
      const name =
        element.dataset.log ||
        element.dataset.source ||
        element.dataset.logTab ||
        element.getAttribute('aria-label') ||
        element.querySelector('select')?.dataset.log ||
        element.innerText.trim();
      const key =
        (element.matches('[data-pick]') ? 'pick ' : '') +
        element.tagName.toLowerCase() +
        ' ' +
        name.replace(/ [\d,]+$/, '');
      found[key] = {
        x: round(box.x + scrollX),
        y: round(box.y + scrollY),
        width: round(box.width),
        height: round(box.height),
        right: round(box.right),
      };
    }
    const list = document.querySelector('[data-area=list] [role=grid]').getBoundingClientRect();
    found.list = {
      x: round(list.x + scrollX),
      y: round(list.y + scrollY),
      width: round(list.width),
      height: 0,
      right: round(list.right),
    };
    return found;
  });

// Fails if a box came, went, moved or changed its size by more than a pixel. Of the boxes that loose() names, only the top and the height are held.
function unmoved(before, after, label, loose = () => false) {
  assert.deepEqual(
    Object.keys(after).sort(),
    Object.keys(before).sort(),
    label + ': a control came or went',
  );
  const moved = Object.keys(before).flatMap((key) =>
    (loose(key) ? ['y', 'height'] : ['x', 'y', 'width', 'height'])
      .filter((side) => Math.abs(before[key][side] - after[key][side]) > 1)
      .map((side) => key + ' ' + side + ' ' + before[key][side] + ' → ' + after[key][side]),
  );
  assert.deepEqual(moved, [], label + ': moved');
}

async function still(t, width) {
  const page = await logsPage(t, width);
  const runs = ['2026-12-18_1700', '2026-12-19_0724'];
  const start = Date.now() - 50 * MINUTE;
  const lines = mixed(runs, start);
  const answers = door();
  page.serve('range', async () => {
    await answers.pass();
    return body(
      stateLine(
        runs[0],
        {started: start, finished: start + HOUR},
        STEPS.map((step) => ({step, status: 'done', session: 'kept'})),
      ),
      lines,
    );
  });
  const list = page.locator('[data-area=list]');
  const stop = list.locator('[data-log=stop]');
  const count = (name) => list.getByRole('button', {name, exact: true}).waitFor();

  // 1. The first load: the bars are whole before the rows and counts arrive, and do not move when they do.
  answers.shut();
  await page.goto(t.url + '#activity');
  await page.locator('[data-filters]').waitFor();
  await openLogControls(page);
  await page.waitForFunction(() => window.logsDB?.state.loading);
  for (
    const deadline = Date.now() + limit(10000);
    !page.seen.ranges.length;
    await page.waitForTimeout(20)
  )
    assert.ok(Date.now() < deadline, 'the range was not asked for');
  const loading = await boxes(page);
  assert.equal(
    Object.keys(loading).filter((key) => key.startsWith('pick ')).length,
    4,
    'Run, Step, Source and Events are not all there while the rows load: ' +
      Object.keys(loading).join(', '),
  );
  await t.shot(page, 'logs-filters-loading-' + width);
  answers.open();
  await settled(page);
  await listed(page, 300);
  await count('All 300');
  const loaded = await boxes(page);
  unmoved(loading, loaded, 'the counts and rows arrived');
  await t.shot(page, 'logs-filters-loaded-' + width);

  // One family: the four filter buttons have one height and one border; nothing is cut off; a phone has room for a finger.
  const picks = await list.locator('[data-pick]').evaluateAll((items) =>
    items.map((item) => ({
      height: getComputedStyle(item).height,
      border: getComputedStyle(item).borderColor,
      radius: getComputedStyle(item).borderRadius,
    })),
  );
  assert.equal(picks.length, 4);
  for (const pick of picks)
    assert.deepEqual(
      pick,
      picks[0],
      'Run, Step, Source and Events differ: ' + JSON.stringify(picks),
    );
  const cut = Object.entries(loaded)
    .filter(([, box]) => box.x < -1 || box.right > width + 1)
    .map(([key]) => key);
  assert.deepEqual(cut, [], 'cut off at ' + width + ' pixels');
  if (width < 620) {
    const small = Object.entries(loaded)
      .filter(
        ([key, box]) =>
          /^(pick|input|button (All|Problems|error|warn|info|debug)$)/.test(key) && box.height < 44,
      )
      .map(([key, box]) => key + ' ' + box.height);
    assert.deepEqual(small, [], 'too low for a finger');
  }

  // 2. A filter that is set or cleared: only the filter buttons give way to each other, and the list stays where it is.
  const inPicks = (key) => key.startsWith('pick ');
  await list.getByLabel('Run', {exact: true}).selectOption(runs[0]);
  await listed(page, 150);
  unmoved(loaded, await boxes(page), 'a run was chosen', inPicks);
  if (width < 800) {
    const label = await list.locator('[data-pick]:has([data-log=run]) > span').evaluate((text) => ({
      shown: text.innerText,
      needs: text.scrollWidth,
      has: text.clientWidth,
    }));
    assert.equal(label.shown, runs[0]);
    assert.ok(
      label.needs <= label.has,
      'the chosen run is cut on a phone: ' + JSON.stringify(label),
    );
  }
  await list.getByLabel('Step', {exact: true}).selectOption(runs[0] + '/' + STEPS[0]);
  await listed(page, 50);
  await list.getByRole('button', {name: 'Problems'}).click();
  await page.waitForFunction(
    () =>
      document.querySelector('[data-area=list] [aria-pressed=true]')?.innerText.trim() ===
      'Problems',
  );
  assert.deepEqual(
    await list
      .locator('[role=group][aria-label=Level] [aria-pressed=true]')
      .evaluateAll((items) => items.map((item) => item.innerText.trim())),
    ['Problems'],
    'more than Problems is highlighted',
  );
  await page.waitForFunction(() => {
    const port = document.querySelector('[data-area=list] .logs-viewport');
    return port && port.dataset.drawn === String(Math.round(port.scrollTop));
  });
  unmoved(loaded, await boxes(page), 'a run, a step and Problems were chosen', inPicks);
  await t.shot(page, 'logs-filters-set-' + width);
  await list.getByRole('button', {name: 'Clear filters'}).first().click();
  await listed(page, 300);
  unmoved(loaded, await boxes(page), 'the filters were cleared');

  // 3. A source is switched off and on: nothing moves, and Stop never shows in the first second of a load.
  // The page itself notes when a source was clicked, when Stop came and when the load ended.
  await page.evaluate(() => {
    const watch = (window.stopWatch = {clicked: 0, stops: [], began: false, ended: 0, had: false});
    document.addEventListener(
      'click',
      (event) => {
        if (event.target.closest('[data-source]'))
          Object.assign(watch, {clicked: performance.now(), stops: [], began: false, ended: 0});
      },
      true,
    );
    new MutationObserver(() => {
      const has = Boolean(document.querySelector('[data-area=list] [data-log=stop]'));
      if (has && !watch.had) watch.stops.push(performance.now() - watch.clicked);
      watch.had = has;
      const busy = document.querySelector('[data-log-page]').getAttribute('aria-busy') === 'true';
      if (busy) watch.began = true;
      else if (watch.began && !watch.ended) watch.ended = performance.now() - watch.clicked;
    }).observe(document.querySelector('[data-log-page]'), {
      subtree: true,
      childList: true,
      attributes: true,
      attributeFilter: ['aria-busy'],
    });
  });
  const stopWatch = () => page.evaluate(() => ({...window.stopWatch}));
  for (const source of ['ui', 'ui', 'agent', 'agent']) {
    const before = await loads(page);
    await page.locator('[data-source=' + source + ']').click();
    unmoved(loaded, await boxes(page), source + ' was switched');
    await settled(page, before);
    await page.waitForFunction(() => window.stopWatch.ended);
    unmoved(loaded, await boxes(page), source + ' was switched and its rows came');
    const seen = await stopWatch();
    const about = 'switching ' + source + ': ' + JSON.stringify(seen);
    assert.ok(
      seen.stops.every((after) => after >= 1000),
      'Stop came in the first second of ' + about,
    );
    if (seen.ended < 1000) assert.deepEqual(seen.stops, [], 'Stop came in a quick load, ' + about);
  }

  // 4. Large numbers take the room of small ones: the counts go from three digits to six.
  await page.evaluate(() => {
    const real = logsDB.counts.bind(logsDB);
    const large = (value) => value * 1000 + 456;
    logsDB.counts = async (filter) => {
      const counts = await real(filter);
      return {
        ...counts,
        total: large(counts.total),
        levels: Object.fromEntries(
          Object.entries(counts.levels).map(([level, value]) => [level, large(value)]),
        ),
      };
    };
  });
  const before = await loads(page);
  await page.locator('[data-source=ui]').click();
  await settled(page, before);
  await count('All 300,456');
  assert.equal(
    await list
      .getByRole('button', {name: 'All 300,456', exact: true})
      .locator('[data-count]')
      .getAttribute('data-count'),
    '300k',
  );
  unmoved(loaded, await boxes(page), 'the counts grew to six digits');
  await t.shot(page, 'logs-filters-large-' + width);

  // 5. A slow load: after about a second the line under the list says so and offers Stop; nothing moves, and Stop ends the load.
  answers.shut();
  await page.locator('[data-source=ui]').click();
  await stop.waitFor();
  await list.getByText('Loading…', {exact: true}).waitFor();
  const slow = await stopWatch();
  assert.ok(
    slow.stops.length === 1 && slow.stops[0] >= 1000,
    'Stop came in the first second of a slow load: ' + JSON.stringify(slow),
  );
  unmoved(loaded, await boxes(page), 'a slow load shows Stop');
  await t.shot(page, 'logs-loading-long-' + width);
  await stop.click();
  await page.waitForFunction(() => !logsDB.state.loading);
  await stop.waitFor({state: 'detached'});
  answers.open();

  await t.sideways(page);
  await page.close();
}

module.exports = {still};
