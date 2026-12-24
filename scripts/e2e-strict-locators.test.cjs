'use strict';

const assert = require('node:assert/strict');
const {readFileSync} = require('node:fs');
const path = require('node:path');
const test = require('node:test');

const script = (name) => readFileSync(path.join(__dirname, name), 'utf8');

test('empty run pages check every repeated reason, link and start button', () => {
  const runners = [
    ['e2e-reruns.cjs', /const expectedEmptyControls = route === 'runs' \? 2 : 1;/],
    ['e2e-notices.cjs', /const expectedEmptyControls = 2;/],
  ];
  for (const [name, expected] of runners) {
    const source = script(name);
    assert.match(source, expected);
    assert.match(source, /assert\.equal\(await reasons\.count\(\), expectedEmptyControls\);/);
    assert.match(
      source,
      /for \(const reason of await reasons\.all\(\)\) await reason\.waitFor\(\);/,
    );
    assert.match(source, /assert\.equal\(await addPrompts\.count\(\), expectedEmptyControls\);/);
    assert.match(
      source,
      /for \(const addPrompt of await addPrompts\.all\(\)\)\s+assert\.equal\(await addPrompt\.isVisible\(\), true\);/,
    );
    assert.match(source, /assert\.equal\(await starts\.count\(\), expectedEmptyControls\);/);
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
  assert.match(reruns, /assert\.equal\(await timings\.count\(\), expectedTimings\);/);
  assert.match(reruns, /for \(const timing of await timings\.all\(\)\) await timing\.waitFor\(\);/);
  assert.match(reruns, /assert\.equal\(await buttons\.count\(\), 1\);/);

  const notices = script('e2e-notices.cjs');
  assert.match(notices, /assert\.equal\(await retries\.count\(\), 1\);/);
  assert.doesNotMatch(notices, /name: 'Retry', exact: true\}\)\.first\(\)/);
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
