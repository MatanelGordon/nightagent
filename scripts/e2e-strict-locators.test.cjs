'use strict';

const assert = require('node:assert/strict');
const {readFileSync, readdirSync} = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const {expectCount, until, atRest} = require('./e2e-locator.cjs');

const script = (name) => readFileSync(path.join(__dirname, name), 'utf8');

test('browser runners do not wait for the replaceable bare Logs address', () => {
  const failures = [];
  const runners = readdirSync(__dirname).filter(
    (name) => name.endsWith('.cjs') && !name.endsWith('.test.cjs'),
  );
  for (const name of runners) {
    const source = script(name);
    if (/waitForFunction\([\s\S]{0,160}?location\.hash\s*===\s*['"]#logs['"]/.test(source))
      failures.push(`${name} waits directly for #logs`);

    const helpers = source.matchAll(
      /const\s+(\w+)\s*=\s*\((\w+)\)\s*=>\s*[^;]*waitForFunction\(\s*\((\w+)\)\s*=>\s*location\.hash\s*===\s*\3\s*,\s*\2\s*\)/g,
    );
    for (const match of helpers) {
      const call = new RegExp(`\\b${match[1]}\\(\\s*['"]#logs['"]\\s*\\)`);
      if (call.test(source)) failures.push(`${name} waits for #logs through ${match[1]}()`);
    }
  }
  assert.deepEqual(failures, []);
});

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
    ['e2e-reruns.cjs', /const expectedEmptyControls = 2;/],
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

test('Logs load waits include the ready scope before filtered rows are read', () => {
  for (const name of ['logs-list-flows-common.cjs', 'e2e-logs-frame.cjs']) {
    const source = script(name);
    assert.match(
      source,
      /logsDB\.state\.load > before && !logsDB\.state\.loading && document\.querySelector\('\[data-log-page\]\[data-scope-loaded="true"\]'\)/,
      name,
    );
  }

  const night = script('e2e-logs-night.cjs');
  const stepRoute = night.indexOf("await scopeLoaded(page, 'logs-step');");
  const stepRows = night.indexOf('const timeline = await shown(page);');
  const runRoute = night.indexOf("await scopeLoaded(page, 'logs-run');");
  const runRows = night.indexOf('const ofRun = await shown(page);');
  assert.ok(
    stepRoute >= 0 && stepRoute < stepRows,
    'the step rows are read before their scope is ready',
  );
  assert.ok(
    runRoute > stepRows && runRoute < runRows,
    'the run rows are read before their scope is ready',
  );
});

test('the notice picture waits for the service sidebar to recover', () => {
  const notices = script('e2e-notices.cjs');
  const failure = notices.indexOf('await actionNotice.waitFor();');
  const online = notices.indexOf(
    "await page.getByText('Service online', {exact: true}).waitFor();",
    failure,
  );
  const picture = notices.indexOf("await shotPair('notice');", failure);
  assert.ok(failure >= 0, 'the action notice is not shown');
  assert.ok(online > failure, 'the service recovery is not awaited after the notice appears');
  assert.ok(online < picture, 'the notice picture is taken before the service recovers');
});

test('retry checks state the expected helper and button counts', () => {
  const reruns = script('e2e-reruns.cjs');
  assert.match(reruns, /const expectedTimings = route\.startsWith\('step\/'\) \? 0 : 1;/);
  assert.match(reruns, /await heading\(expectedHeading\)\.waitFor\(\);/);
  assert.match(reruns, /await expectCount\(timings, expectedTimings\);/);
  assert.match(reruns, /await expectCount\(buttons, 1\);/);

  const notices = script('e2e-notices.cjs');
  assert.match(notices, /await expectCount\(retries, 1\);/);
  assert.doesNotMatch(notices, /name: 'Retry', exact: true\}\)\.first\(\)/);
});

test('the Prompts layout is settled after its run data and lazy canvas load', () => {
  const notices = script('e2e-notices.cjs');
  const route = notices.indexOf(
    "await goto('prompts');",
    notices.indexOf("await shotPair('run-again');"),
  );
  const heading = notices.indexOf("await heading('Prompts').waitFor();", route);
  const retry = notices.indexOf('await expectCount(retries, 1);', heading);
  const canvas = notices.indexOf("await page.locator('[data-flow-canvas]').waitFor();", retry);
  const layout = notices.indexOf(
    'requestAnimationFrame(() => requestAnimationFrame(resolve))',
    canvas,
  );
  const box = notices.indexOf('const before = await prompts.boundingBox();', layout);
  assert.ok(route >= 0, 'Prompts is not opened after the run-again screenshot');
  assert.ok(route < heading, 'Prompts is not identified before its data checks');
  assert.ok(heading < retry, 'the run data is not loaded before layout settles');
  assert.ok(retry < canvas, 'the lazy canvas is not loaded after the run data');
  assert.ok(canvas < layout, 'layout frames are not settled after the canvas loads');
  assert.ok(layout < box, 'Prompts is measured before the page settles');
});

test('the chain is measured at rest, and again after the page read its state twice', () => {
  const chain = script('e2e-chain.cjs');
  const rest = chain.indexOf('const before = await still(page);');
  const reads = chain.indexOf("response.url().endsWith('/api/status')", rest);
  const again = chain.indexOf('const after = await placed(page);', reads);
  const sameCanvas = chain.indexOf('assert.ok(after.same,', again);
  const samePlace = chain.indexOf('assert.deepEqual(after.boxes, before.boxes,', again);
  assert.ok(rest >= 0, 'the chain is not measured at rest');
  assert.ok(rest < reads, 'the page does not read its state after the first measure');
  assert.ok(reads < again, 'the chain is not measured after the reads');
  assert.ok(again < sameCanvas, 'a canvas that was made again would pass');
  assert.ok(again < samePlace, 'a chain that moved would pass');
});

test('the audited runners have no raw count or all reads', () => {
  for (const name of [
    'e2e-reruns.cjs',
    'e2e-notices.cjs',
    'e2e-logs-uifix.cjs',
    'e2e-logs-models.cjs',
    'e2e-logs-models-canvas.cjs',
  ]) {
    assert.doesNotMatch(script(name), /\.(?:count|all)\(\)/, name);
  }
});

test('the models canvas checks effective phone text and handle sizes', () => {
  const canvas = script('e2e-logs-models-canvas.cjs');
  assert.match(canvas, /getBoundingClientRect\(\)\.width \/ node\.offsetWidth/);
  assert.match(canvas, /parseFloat\(getComputedStyle\(node\)\.fontSize\)/);
  assert.match(canvas, /model-handle/);
  assert.match(canvas, /hit\.width >= 32 && hit\.height >= 32/);
});

test('the models canvas waits for attached arrows, verifies their endpoints, and clicks the path', () => {
  const canvas = script('e2e-logs-models-canvas.cjs');
  assert.match(canvas, /waitFor\(\{state: 'attached'\}\)/);
  assert.match(canvas, /getScreenCTM\(\)/);
  assert.match(canvas, /getPointAtLength\(0\)/);
  assert.match(canvas, /getPointAtLength\(path\.getTotalLength\(\)\)/);
  assert.match(canvas, /distance.*<= 9/);
  assert.match(canvas, /page\.mouse\.click/);
  assert.doesNotMatch(canvas, /logsArrow\.click\(\)/);
});

test('the prepare and Sources runners wait for sentences that their pages say', () => {
  const settings = script('../web/src/pages/settings/SourcesSettings.svelte');
  const [, onlyInbox] = /<Empty title="(Prompts come from [^"]+)"/.exec(settings) ?? [];
  assert.ok(onlyInbox, 'the Sources settings have no text for the Inbox alone');
  assert.ok(script('e2e-sources.cjs').includes(`getByText('${onlyInbox}')`), onlyInbox);

  const files = 'waiting files that run by their names';
  assert.ok(script('e2e-app-prepare.cjs').includes(`getByText(/Run now starts 4 ${files}\\./)`));
});

test('the prepare runner leaves the settings only after the last port is saved', () => {
  const prepare = script('e2e-app-prepare.cjs');
  const restored = prepare.indexOf('await portField.fill(savedPort);');
  const saved = prepare.indexOf("await page.getByText('Settings saved.').waitFor();", restored);
  assert.ok(restored >= 0, 'the port is not restored');
  assert.ok(saved > restored, 'the restored port is not known to be saved');
  assert.ok(saved < prepare.indexOf("await goto('prompts');", restored));
});

test('the Sources add flow tabs into a later group and keeps a device file in the Inbox', () => {
  const sources = script('e2e-sources.cjs');
  // The service refuses a change without a JSON body, and an empty chain has a second Add a prompt.
  assert.doesNotMatch(sources, /'DELETE'\)/);
  assert.doesNotMatch(sources, /name: 'Add a prompt'[^)]*\}\)\s*\.click/);
  assert.match(sources, /keyboard\.press\('Tab'\)/);
  assert.match(sources, /activeElement/);
  assert.match(sources, /kept-device\.md/);
  assert.match(sources, /readdir\(inbox\)/);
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

test('the prepare runner waits for completion and a ready report before refusal', () => {
  const prepare = script('e2e-app-prepare.cjs');
  const finished = prepare.indexOf(
    "const finished = Boolean(run?.finished && !run.finished.startsWith('0001-'));",
  );
  const readyReport = prepare.indexOf(
    "const reportReady = ['1a-budget.md', '1b-review.md', '1c-dropped.md'].every((name) =>",
  );
  const both = prepare.indexOf('if (finished && reportReady) break;');
  const emptyChain = prepare.indexOf('assert.deepEqual(chainAfterRun.entries, []);');
  const emptyInbox = prepare.indexOf('assert.deepEqual(waitingAfterRun.items, []);');
  const refused = prepare.indexOf("const refused = await fetch(url + '/night/api/runs'");
  assert.ok(finished >= 0, 'the prepare runner does not wait for a real finish time');
  assert.ok(readyReport > finished, 'the prepare runner does not wait for a ready report');
  assert.ok(both > readyReport, 'the prepare runner does not require both results together');
  assert.ok(both < emptyChain, 'the chain is checked before the run and report are ready');
  assert.ok(emptyChain < emptyInbox, 'the remaining inbox is checked before the chain');
  assert.ok(emptyInbox < refused, 'the refusal is checked before remaining work');
  assert.match(prepare, /The run did not finish\. Check the service output\./);
  assert.match(prepare, /The reports did not become ready\. Check Report generation/);
});

test('the Logs night runner waits for its finish record as well as run completion', () => {
  const night = script('e2e-logs-night.cjs');
  const finished = night.indexOf("const finished = run && !run.finished.startsWith('0001-');");
  const finishRecord = night.indexOf("row.event === 'run.finished' && row.run === started.id");
  const both = night.indexOf('return hasFinishRecord ? run : null;');
  assert.ok(finished >= 0, 'the Logs night runner does not check run completion');
  assert.ok(finishRecord > finished, 'the Logs night runner does not check the finish record');
  assert.ok(both > finishRecord, 'the Logs night runner does not require both results together');
});

test('the Logs model runner uses the Ask panel markup for its chat host', () => {
  const models = script('e2e-logs-models.cjs');
  assert.match(models, /document\.querySelector\('#logs-panel-ask \.chat-host'\)/);
  assert.doesNotMatch(models, /\[aria-label="Ask"\]/);
});

test('the Logs settings runner expects the template path supplied by its harness', () => {
  const settings = script('e2e-logs-settings.cjs');
  assert.match(settings, /t\.settings\(\)\.logs\.chat_template/);
  assert.doesNotMatch(settings, /'templates\/logs-chat\.txt'/);
});

// The first argument of every call of name( in source, as text.
function firstArguments(source, name) {
  const found = [];
  for (let at = source.indexOf(name + '('); at >= 0; at = source.indexOf(name + '(', at + 1)) {
    let depth = 0;
    let end = at + name.length;
    for (; end < source.length; end++) {
      const char = source[end];
      if ('([{'.includes(char)) depth++;
      else if (')]}'.includes(char) && --depth === 0) break;
      else if (char === ',' && depth === 1) break;
    }
    found.push({
      line: source.slice(0, at).split('\n').length,
      text: source.slice(at + name.length + 1, end),
    });
  }
  return found;
}

test('no browser runner hands waitForFunction a function that answers with a promise', () => {
  // Playwright takes the promise itself for a true answer and returns at once, whatever it resolves to.
  const failures = [];
  for (const name of readdirSync(__dirname).filter(
    (file) => file.endsWith('.cjs') && !file.endsWith('.test.cjs'),
  )) {
    for (const {line, text} of firstArguments(script(name), 'waitForFunction')) {
      if (/^\s*async\b|\bawait\b|\bfetch\(|\.then\(|new Promise\b/.test(text))
        failures.push(`${name}:${line}`);
    }
  }
  assert.deepEqual(
    failures,
    [],
    'use until() of e2e-locator.cjs to wait for an answer that takes time',
  );
});

test('until asks again until the answer is true, and names what it waited for when it gives up', async () => {
  const answers = [undefined, false, 0, {id: 'r1'}];
  assert.deepEqual(await until('a run', async () => answers.shift()), {id: 'r1'});
  assert.deepEqual(answers, []);
  await assert.rejects(
    until('the run r2 to finish', () => false, 1),
    /Timed out after 1 ms waiting for the run r2 to finish\.\nThe last answer: false/,
  );
});

test('atRest takes a place only when everything is shown and two looks in a row agree', async () => {
  // A flow that is built anew: first a handle is not shown, then it still moves.
  const handle = {x: 40, y: 20, width: 12, height: 12};
  const looks = [null, {x: 10, y: 20}, {x: 30, y: 20}, {x: 30, y: 20}, {x: 99, y: 99}];
  const asked = [];
  const boxes = await atRest('two handles', async () => {
    asked.push(looks[0]);
    return [looks.shift(), handle];
  });
  assert.deepEqual(boxes, [{x: 30, y: 20}, handle]);
  assert.equal(asked.length, 4, 'a box was taken before it stood still');
  await assert.rejects(
    atRest('a handle that is never shown', () => [null], 1),
    /waiting for a handle that is never shown to be there and stand still/,
  );
});
