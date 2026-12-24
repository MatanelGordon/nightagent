'use strict';

const assert = require('node:assert/strict');
const {readFileSync} = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const {expectCount} = require('./e2e-locator.cjs');

const script = (name) => readFileSync(path.join(__dirname, name), 'utf8');

function fakeLocator(name, count, {waitError} = {}) {
  const waits = [];
  const locator = {
    count: async () => count,
    first: () => ({
      waitFor: async (options) => {
        waits.push({index: 0, options});
        if (waitError) throw waitError;
      },
    }),
    nth: (index) => ({
      waitFor: async (options) => {
        waits.push({index, options});
        if (waitError) throw waitError;
      },
    }),
    toString: () => name,
  };
  return {locator, waits};
}

test('expectCount waits for the last expected element and checks the exact count', async () => {
  const exact = fakeLocator('getByRole(button)', 2);
  await expectCount(exact.locator, 2);
  assert.deepEqual(exact.waits, [{index: 1, options: undefined}]);

  const tooMany = fakeLocator('locator(.notice)', 3);
  await assert.rejects(expectCount(tooMany.locator, 2), {
    name: 'AssertionError',
    message: /locator\(\.notice\).*exactly 2.*found 3/,
  });
});

test('expectCount reports the locator when too few elements arrive', async () => {
  const tooFew = fakeLocator('getByText(Runs now)', 1, {waitError: new Error('waiting failed')});
  await assert.rejects(expectCount(tooFew.locator, 2), {
    name: 'AssertionError',
    message: /getByText\(Runs now\).*exactly 2.*waiting failed/,
  });
});

test('expectCount waits for the first element to detach when zero are expected', async () => {
  const empty = fakeLocator('locator(input[type=file])', 0);
  await expectCount(empty.locator, 0);
  assert.deepEqual(empty.waits, [{index: 0, options: {state: 'detached'}}]);
});

test('empty run pages check every repeated reason, link and start button', () => {
  const runners = [
    ['e2e-reruns.cjs', /const expectedEmptyControls = route === 'runs' \? 2 : 1;/],
    ['e2e-notices.cjs', /const expectedEmptyControls = 2;/],
  ];
  for (const [name, expected] of runners) {
    const source = script(name);
    assert.match(source, expected);
    assert.match(source, /await expectCount\(reasons, expectedEmptyControls\);/);
    assert.match(
      source,
      /for \(let index = 0; index < expectedEmptyControls; index \+= 1\)\s+await reasons\.nth\(index\)\.waitFor\(\);/,
    );
    assert.match(source, /await expectCount\(addPrompts, expectedEmptyControls\);/);
    assert.match(
      source,
      /for \(let index = 0; index < expectedEmptyControls; index \+= 1\)\s+await addPrompts\.nth\(index\)\.waitFor\(\);/,
    );
    assert.match(source, /await expectCount\(starts, expectedEmptyControls\);/);
    assert.doesNotMatch(source, /\.(?:count|all)\(\)/);
  }
});

test('the first failed status poll is watched before its route is installed', () => {
  const notices = script('e2e-notices.cjs');
  const listener = notices.indexOf('const firstFailedPoll = page.waitForResponse(');
  const route = notices.indexOf("await page.route('**/api/status*'");
  const awaited = notices.indexOf('await firstFailedPoll;');
  assert.ok(listener >= 0, 'the first failed-poll listener is missing');
  assert.ok(listener < route, 'the first failed-poll listener is attached after the route');
  assert.ok(route < awaited, 'the first failed poll is awaited before the route is installed');
});

test('retry checks state the expected helper and button counts', () => {
  const reruns = script('e2e-reruns.cjs');
  assert.match(reruns, /const expectedTimings = route\.startsWith\('step\/'\) \? 2 : 1;/);
  assert.match(reruns, /await heading\(expectedHeading\)\.waitFor\(\);/);
  assert.match(reruns, /await expectCount\(timings, expectedTimings\);/);
  assert.match(reruns, /await expectCount\(buttons, 1\);/);

  const notices = script('e2e-notices.cjs');
  assert.match(notices, /await expectCount\(retries, 1\);/);
  assert.doesNotMatch(notices, /name: 'Retry', exact: true\}\)\.first\(\)/);
});

test('Tonight layout is settled after its run data and lazy canvas load', () => {
  const notices = script('e2e-notices.cjs');
  const route = notices.indexOf(
    "await goto('tonight');",
    notices.indexOf("await shotPair('run-again');"),
  );
  const heading = notices.indexOf("await heading('Tonight').waitFor();", route);
  const retry = notices.indexOf('await expectCount(retries, 1);', heading);
  const canvas = notices.indexOf("await page.locator('[data-flow-canvas]').waitFor();", retry);
  const layout = notices.indexOf(
    'requestAnimationFrame(() => requestAnimationFrame(resolve))',
    canvas,
  );
  const box = notices.indexOf('const before = await tonight.boundingBox();', layout);
  assert.ok(route >= 0, 'Tonight is not opened after the run-again screenshot');
  assert.ok(route < heading, 'Tonight is not identified before its data checks');
  assert.ok(heading < retry, 'the run data is not loaded before layout settles');
  assert.ok(retry < canvas, 'the lazy canvas is not loaded after the run data');
  assert.ok(canvas < layout, 'layout frames are not settled after the canvas loads');
  assert.ok(layout < box, 'Tonight is measured before the page settles');
});

test('the audited runners have no raw count or all reads', () => {
  for (const name of [
    'e2e-reruns.cjs',
    'e2e-notices.cjs',
    'e2e-logs-uifix.cjs',
    'e2e-logs-models.cjs',
  ]) {
    assert.doesNotMatch(script(name), /\.(?:count|all)\(\)/, name);
  }
});

test('rerun and notice failures print the page state before cleanup', () => {
  const diagnostics = script('e2e-page-diagnostics.cjs');
  assert.match(diagnostics, /--- browser address/);
  assert.match(diagnostics, /--- visible main text \(first 2000 characters\)/);
  assert.match(diagnostics, /--- visible notices/);
  assert.match(diagnostics, /\.slice\(0, 2000\)/);

  for (const name of ['e2e-reruns.cjs', 'e2e-notices.cjs']) {
    const source = script(name);
    assert.match(source, /require\('\.\/e2e-page-diagnostics\.cjs'\)/);
    assert.match(
      source,
      /catch \(error\) \{\n\s{4}if \(page\) await printPageState\(page\);\n\s{4}throw error;\n\s{2}\} finally/,
    );
  }
});
