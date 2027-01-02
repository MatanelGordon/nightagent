'use strict';

// The chain, second part: a prompt waits for a step that already runs and starts when that step is done; when the
// step fails the prompt says so and Run anyway starts it; and a step that made no attempt before the working
// hours closed goes on in the chain by itself. e2e-chain.cjs runs both.

const assert = require('node:assert/strict');
const {
  button,
  card,
  helpers,
  hours,
  phone,
  desktop,
  role,
  runLink,
  shots,
  stands,
  watch,
  whenItStarts,
} = require('./e2e-chain-support.cjs');
const {until} = require('./e2e-locator.cjs');
const {held, release} = require('./e2e-hold-support.cjs');
const {printPageState} = require('./e2e-page-diagnostics.cjs');
const {opening, withService} = require('./e2e-schedule-support.cjs');
const {limit, limitSetting} = require('./e2e-time.cjs');

const minute = 60000;
const names = (run) => run.steps.map((step) => [step.name, step.status]);

// runOf answers the run that has a step of this name, once there is one.
async function runOf(page, api, step) {
  return until('a run with the step ' + step, () =>
    page.evaluate(
      async ({endpoint, name}) => {
        const status = await (await fetch(endpoint)).json();
        return status.runs?.find((run) => run.steps.some((item) => item.name === name))?.id;
      },
      {endpoint: api + '/status?limit=20', name: step},
    ),
  );
}

// linked works inside working hours that are open all day.
async function linked(service) {
  const {context, host, api, state} = service;
  const verify = watch(context, host);
  const page = await context.newPage();
  // The Queue opens as a List with three steps or fewer; this script looks at the Flow.
  await page.addInitScript(() => localStorage.setItem('nightagent.flow.view.queue', 'flow'));
  const {request, goto, finished, upload, add} = helpers(service, page);
  const queue = async () => (await request('/queue')).entries;
  try {
    // A runs.
    await request('/queue', 'POST', {
      name: 'first.md',
      content: '# First\n\n[HOLD:first]\n',
      new_chain: true,
    });
    await held(state, 'first');
    await goto('prompts');
    await stands(page, 'first.md', /Running since/);
    const first = decodeURIComponent((await runLink(page).getAttribute('href')).slice(5));
    const link = {run: first, step: 'first.md'};

    // B is added after the step that runs: the step can be picked, and says where it stands.
    await upload('second.md', '# Second\n\n[HOLD:second]\n');
    const pick = button(page, 'Run after first.md');
    await page
      .locator('.svelte-flow__node')
      .filter({has: pick})
      .filter({hasText: /Running since/})
      .waitFor();
    // Nobody has to pick it: without a pick the prompt waits for nothing and can be added as it is.
    await role(page, 'status', 'What it waits for')
      .filter({hasText: 'Waits for nothing.'})
      .waitFor();
    assert.equal(await pick.getAttribute('aria-pressed'), 'false', 'a step is picked by itself');
    assert.equal(
      await role(page, 'switch', 'New chain').count(),
      0,
      'the form still asks for a chain',
    );
    assert.ok(
      await button(page, 'Add to queue').isEnabled(),
      'a prompt that waits for nothing cannot be added',
    );
    await pick.click();
    assert.equal(await pick.getAttribute('aria-pressed'), 'true');
    await whenItStarts(page).filter({hasText: 'Starts after first.md.'}).waitFor();
    await shots(page, 'pick-running', () => pick.getByText('Picked', {exact: true}).waitFor());
    // The node has room for its name, where it stands and the button: no text lies under the button.
    const under = await page
      .locator('.svelte-flow__node')
      .filter({has: pick})
      .evaluate((node) => {
        const button = node.querySelector('button[aria-pressed]');
        const edge = button.getBoundingClientRect();
        const texts = [];
        const walker = document.createTreeWalker(node, NodeFilter.SHOW_TEXT);
        while (walker.nextNode()) {
          const text = walker.currentNode;
          if (!text.textContent.trim() || button.contains(text)) continue;
          const range = document.createRange();
          range.selectNodeContents(text);
          const box = range.getBoundingClientRect();
          const apart =
            box.right <= edge.left ||
            box.left >= edge.right ||
            box.bottom <= edge.top ||
            box.top >= edge.bottom;
          if (box.width && box.height && !apart) texts.push(text.textContent.trim());
        }
        return texts;
      });
    assert.deepEqual(under, [], 'text of the step lies under its Pick button');
    await page.setViewportSize(phone);
    await pick.filter({hasText: /Running since/}).waitFor();
    const height = await pick.evaluate((element) => element.offsetHeight);
    assert.ok(height >= 44, `the step to pick is ${height} px high on a phone`);
    await page.setViewportSize(desktop);
    await add('second.md', 'Starts after first.md.');
    await stands(page, 'second.md', 'After first.md');
    const [waiting] = await queue();
    // It carries on the line of the step it waits for.
    assert.deepEqual(
      [waiting.name, waiting.label, waiting.after_steps, waiting.when.code],
      ['second.md', '2a', [link], 'after'],
    );
    assert.equal((await request('/status')).runs.length, 1, 'the second prompt started too early');

    // When A is done, B starts by itself.
    await release(state, 'first');
    await held(state, 'second');
    const firstRun = await finished(first);
    assert.deepEqual(names(firstRun), [['first.md', 'done']]);
    const second = await runOf(page, api, 'second.md');
    await stands(page, 'second.md', /Running since/);
    assert.deepEqual(await queue(), []);
    await release(state, 'second');
    const secondRun = await finished(second);
    assert.deepEqual(names(secondRun), [['second.md', 'done']]);
    assert.deepEqual(secondRun.steps[0].after_steps, [link]);
    assert.ok(
      Date.parse(secondRun.started) >= Date.parse(firstRun.finished),
      'the second prompt started before the step it waited for was done',
    );

    // A fails: B stays in the chain and says so.
    await request('/queue', 'POST', {
      name: 'broken.md',
      content: '# Broken\n\n[HOLD:broken]\n\n[FAIL]\n',
      new_chain: true,
    });
    await held(state, 'broken');
    const broken = {run: await runOf(page, api, 'broken.md'), step: 'broken.md'};
    // By default a prompt runs after a failed step too. This one needs the step to succeed, as the switch
    // "Last run must succeed" sets it, so the failure holds it.
    await request('/queue', 'POST', {
      name: 'waits.md',
      content: '# Waits\n\nGo on from broken.',
      after_steps: [broken],
      requires_success: true,
    });
    await page.reload();
    await stands(page, 'waits.md', 'After broken.md');
    await release(state, 'broken');
    assert.deepEqual(names(await finished(broken.run)), [['broken.md', 'failed']]);
    await stands(page, 'waits.md', 'broken failed');
    // Retry is offered once the step can be retried: its report may still be written.
    await until('Retry for the prompt that waits for the failed step', () =>
      page.evaluate(
        async (endpoint) => (await (await fetch(endpoint)).json()).entries[0]?.when.retry === true,
        api + '/queue',
      ),
    );
    const [blocked] = await queue();
    const {code, issue, step, retry} = blocked.when;
    assert.deepEqual([code, issue, step, retry], ['blocked', 'broken failed', broken, true]);
    assert.equal(
      (await request('/status')).runs.length,
      3,
      'the prompt started after a failed step',
    );
    // Nothing new that needs its success can wait for the step that failed.
    const refused = await context.request.post(api + '/queue', {
      data: {name: 'late.md', content: '# Late', after_steps: [broken], requires_success: true},
    });
    assert.deepEqual([refused.status(), (await refused.json()).code], [409, 'step_failed']);
    await shots(page, 'chain-blocked', () => stands(page, 'waits.md', 'broken failed'));

    // The prompt offers two ways on, and Run anyway starts it.
    await page.getByRole('button', {name: /^Details \S+ waits\.md$/}).click();
    const ways = role(page, 'group', 'The step it waits for');
    await ways.getByText(/^broken failed, and this prompt waits for it\./).waitFor();
    await button(ways, 'Retry broken').waitFor();
    await shots(page, 'chain-blocked-entry', () => button(ways, 'Run anyway').waitFor());
    await button(ways, 'Run anyway').click();
    const anyway = await finished(await runOf(page, api, 'waits.md'));
    assert.deepEqual(names(anyway), [['waits.md', 'done']]);
    assert.deepEqual(await queue(), []);
    await page.keyboard.press('Escape');
    await stands(page, 'waits.md', /Done/);
    verify();
  } catch (error) {
    await printPageState(page);
    throw error;
  }
}

// closingHours are working hours of every day that are open now and close at a whole minute, at least forty
// seconds from now: time enough to start a run before they close.
function closingHours(now) {
  const clock = (time) => new Date(time).toISOString().slice(11, 16);
  return {
    days: ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday'],
    start: clock(now.getTime() - 2 * minute),
    stop_after: clock(Math.ceil((now.getTime() + 40000) / minute) * minute),
    timezone: 'UTC',
  };
}

async function closing(now, schedule, service) {
  const {context, host, api, state} = service;
  const verify = watch(context, host);
  const page = await context.newPage();
  // The Queue opens as a List with three steps or fewer; this script looks at the Flow.
  await page.addInitScript(() => localStorage.setItem('nightagent.flow.view.queue', 'flow'));
  const {request, goto, finished} = helpers(service, page);
  const {text: at} = opening(now, schedule.start);
  try {
    // Two prompts wait behind a run, so one run takes both: the first is held, the second waits for it.
    const post = (name, content, where) =>
      request('/queue', 'POST', {name, content: `# ${name}\n\n${content}\n`, ...where});
    await post('block.md', '[HOLD:block]', {new_chain: true});
    await held(state, 'block');
    await goto('prompts');
    const {entry: first} = await post('first.md', '[HOLD:first]', {new_chain: true});
    await post('second.md', 'Go on from first.', {after: [first.id]});
    await release(state, 'block');
    await held(state, 'first');
    const run = await runOf(page, api, 'second.md');
    await stands(page, 'second.md', /After \S*first\.md/);

    // The hours close while the first step still runs. The second made no attempt: it goes on in the chain,
    // and waits there for the step that is still finishing.
    await until(
      'the step of run ' + run + ' to go on in the chain',
      () =>
        page.evaluate(
          async ({endpoint, id}) => {
            const status = await (await fetch(endpoint)).json();
            const found = status.runs?.find((item) => item.id === id);
            return found?.steps.some((step) => step.status === 'moved');
          },
          {endpoint: api + '/status?limit=20', id: run},
        ),
      limit(150000),
    );
    const [back, ...others] = (await request('/queue')).entries;
    assert.deepEqual(others, []);
    assert.deepEqual(
      [back.name, back.from, back.went_on, back.after_steps, back.when.code],
      ['second.md', 'run', {run, step: 'second.md'}, [{run, step: 'first.md'}], 'after'],
    );
    await card(page, 'second.md').filter({hasText: 'Went on in the queue'}).waitFor();
    await card(page, 'second.md').filter({hasText: 'After first.md'}).waitFor();
    assert.equal(
      await page.getByRole('region', {name: /Needs attention/}).count(),
      0,
      'a step that went on in the chain asks for attention',
    );
    await shots(page, 'chain-went-on', () =>
      card(page, 'second.md').filter({hasText: 'After first.md'}).waitFor(),
    );

    // The step that ran ends its run. The prompt then stands in the chain with the time the hours open next.
    await release(state, 'first');
    assert.deepEqual(names(await finished(run)), [
      ['first.md', 'done'],
      ['second.md', 'moved'],
    ]);
    await hours(page)
      .filter({hasText: `Queued prompts start ${at}.`})
      .waitFor();
    await card(page, 'second.md').filter({hasText: at}).waitFor();
    assert.equal((await request('/queue')).entries[0].when.code, 'hours');
    assert.equal((await request('/status')).runs.length, 2, 'a step ran a second time');

    // In its run the step cannot be started a second time.
    await goto(`step/${encodeURIComponent(run)}/second.md`);
    await role(page, 'link', 'See it in the queue').waitFor();
    assert.equal(await button(page, 'Retry').count(), 0, 'a step that went on can be retried');
    verify();
  } catch (error) {
    await printPageState(page);
    throw error;
  }
}

// closingTime starts a service whose working hours close within two minutes. The first step is held past that
// moment, which counts against the time limit of the harness.
async function closingTime(browser, service) {
  const now = new Date();
  const schedule = closingHours(now);
  const more = {...service.more, harness: {...service.more.harness, timeout: limitSetting(240)}};
  await withService(browser, {...service, more, schedule}, (running) =>
    closing(now, schedule, running),
  );
}

module.exports = {closingTime, linked};
