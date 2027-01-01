'use strict';

// One step with several next steps. In the browser: a diamond is added through the form, which says what a pick
// with a next step means; the Flow draws every arrow on a way of its own, with badges that cover nothing; the
// switch of one prompt changes only its arrow. Then the queue runs with one lane: the step that only misses a
// lane says so on the Queue and on the run page. On a phone every prompt can be picked, as a target of 44 px,
// without a horizontal scroll bar. Motion is reduced.

const assert = require('node:assert/strict');
const {launch} = require('./e2e-browser.cjs');
const {button, helpers, shots, stands, watch} = require('./e2e-chain-support.cjs');
const {held, holdCommand, release} = require('./e2e-hold-support.cjs');
const {atRest, until} = require('./e2e-locator.cjs');
const {printPageState} = require('./e2e-page-diagnostics.cjs');
const {dailySchedule, withService} = require('./e2e-schedule-support.cjs');
const {limit} = require('./e2e-time.cjs');

const LANE = 'Waiting for a free lane';
const LANE_HELP = 'It is ready. Prompts at once (Settings, Harness) are all in use.';
const RULE = '. Runs only if the previous step succeeded';
const prompt = (name) => `# ${name}\n\n[HOLD:${name}]\n`;

// The arrows of the canvas once they stand still: the name, the line, and whether it is the special one.
const arrowsOf = (page, count) =>
  atRest(count + ' arrows', () =>
    page.evaluate((expected) => {
      const found = [...document.querySelectorAll('.svelte-flow__edge')].map((edge) => ({
        name: edge.getAttribute('aria-label'),
        way: edge.querySelector('path.svelte-flow__edge-path').getAttribute('d'),
        special: edge.classList.contains('edge-requires'),
      }));
      return found.length === expected
        ? found.sort((a, b) => a.name.localeCompare(b.name))
        : undefined;
    }, count),
  );

// What covers what in the canvas: a badge over a step or over another badge, and an arrow behind a step.
const covered = (page) =>
  page.evaluate(() => {
    const box = (element) => element.getBoundingClientRect();
    const meet = (a, b) =>
      a.left < b.right - 1 && a.right > b.left + 1 && a.top < b.bottom - 1 && a.bottom > b.top + 1;
    const steps = [...document.querySelectorAll('.svelte-flow__node')];
    const badges = [...document.querySelectorAll('[data-requires-badge]')];
    const found = [];
    badges.forEach((badge, index) => {
      if (steps.some((step) => meet(box(badge), box(step)))) found.push('a badge covers a step');
      if (badges.slice(index + 1).some((other) => meet(box(badge), box(other))))
        found.push('a badge covers a badge');
    });
    for (const line of document.querySelectorAll('path.svelte-flow__edge-path')) {
      const length = line.getTotalLength();
      const matrix = line.getScreenCTM();
      for (let at = 8; at < length - 8; at += 4) {
        const point = line.getPointAtLength(at).matrixTransform(matrix);
        const spot = {left: point.x, right: point.x, top: point.y, bottom: point.y};
        if (steps.some((step) => meet(spot, box(step)))) {
          found.push(line.closest('.svelte-flow__edge').getAttribute('aria-label') + ' is hidden');
          break;
        }
      }
    }
    return found;
  });

const pick = (page, name) =>
  button(page, 'Run after ' + name)
    .locator('visible=true')
    .first()
    .click();

async function addThroughForm({page, goto, request, upload, add}) {
  await request('/queue', 'POST', {name: 'plan.md', content: prompt('plan'), new_chain: true});
  await goto('prompts');
  const hint = page.locator('[data-add-split]');

  await upload('build.md', prompt('build'));
  await pick(page, '1a plan.md');
  await add('build.md', 'Starts after 1a plan.md.');

  await upload('docs.md', prompt('docs'));
  assert.equal(await hint.count(), 0, 'there is a hint without a pick');
  await pick(page, '1a plan.md');
  await hint
    .getByText(
      '1a plan.md already has a next step: 2a build.md. Both start when it ends, side by side if a lane is free.',
      {exact: true},
    )
    .waitFor();
  await page
    .getByText('Runs after 1a plan.md finishes, on a chain of its own.', {exact: true})
    .waitFor();
  await add('docs.md', 'Starts after 1a plan.md.');

  await upload('join.md', prompt('join'));
  await pick(page, '2a build.md');
  await pick(page, '2b docs.md');
  await add('join.md', 'Starts after 2a build.md and 2b docs.md.');
  const {entries} = await request('/queue');
  assert.deepEqual(
    entries.map((entry) => entry.label + ' ' + entry.name),
    ['1a plan.md', '2a build.md', '2b docs.md', '3a join.md'],
  );
}

async function drawn({page, request}) {
  const before = await arrowsOf(page, 4);
  assert.deepEqual(
    before.map(({name, special}) => [name, special]),
    [
      ['From 1a plan.md to 2a build.md', false],
      ['From 1a plan.md to 2b docs.md', false],
      ['From 2a build.md to 3a join.md', false],
      ['From 2b docs.md to 3a join.md', false],
    ],
  );
  assert.equal(new Set(before.map(({way}) => way)).size, 4, 'two arrows take the same way');
  assert.deepEqual(await covered(page), []);

  // The switch of docs.md changes its own arrow, and not that of the prompt beside it.
  await button(page, 'List').click();
  const row = page
    .getByRole('list', {name: 'Queue as a list', exact: true})
    .getByRole('listitem')
    .filter({has: button(page, 'Details 2b docs.md')})
    .last();
  const toggle = row.getByRole('switch', {name: 'Last run must succeed', exact: true});
  await toggle.click();
  await until(
    'the value to be stored',
    async () =>
      (await request('/queue')).entries.find((entry) => entry.name === 'docs.md').requires_success,
    limit(8000),
  );
  await button(page, 'Flow').click();
  await page.locator('[data-requires-badge]').waitFor();
  const after = await arrowsOf(page, 4);
  assert.deepEqual(
    after.filter(({special}) => special).map(({name}) => name),
    ['From 1a plan.md to 2b docs.md' + RULE],
  );
  assert.equal(new Set(after.map(({way}) => way)).size, 4);
  assert.deepEqual(await covered(page), []);
  await shots(page, 'queue-split', () =>
    page.getByText('3a join.md').locator('visible=true').first().waitFor(),
  );
}

// One lane: both next steps are ready when plan.md ends, and one of them waits.
async function oneLane({page, goto, request, finished, state}) {
  const {id} = await request('/runs', 'POST', {});
  await held(state, 'plan');
  await goto('prompts');
  await stands(page, 'build.md', 'After plan.md');
  await release(state, 'plan');
  await held(state, 'build');
  await stands(page, 'build.md', /Running since/);
  await stands(page, 'docs.md', LANE);
  await stands(page, 'join.md', 'After build.md and docs.md');
  const pill = page.getByRole('status').filter({hasText: LANE}).locator('visible=true').first();
  assert.equal(await pill.getAttribute('title'), LANE_HELP);
  assert.equal(await pill.locator('use').getAttribute('href'), '#i-clock');
  await goto('run/' + id);
  await stands(page, 'docs.md', LANE);

  await release(state, 'build');
  await held(state, 'docs');
  await goto('prompts');
  await stands(page, 'docs.md', /Running since/);
  await release(state, 'docs');
  await release(state, 'join');
  const run = await finished(id);
  assert.deepEqual(
    run.steps.map((step) => [step.name, step.status]),
    [
      ['plan.md', 'done'],
      ['build.md', 'done'],
      ['docs.md', 'done'],
      ['join.md', 'done'],
    ],
  );
}

async function onPhone({page, goto, request, upload}) {
  const made = {};
  for (const [name, parents] of [
    ['plan', []],
    ['build', ['plan']],
    ['docs', ['plan']],
  ]) {
    const after = parents.map((parent) => made[parent]);
    const {entry} = await request('/queue', 'POST', {
      name: name + '.md',
      content: prompt(name),
      ...(after.length ? {after} : {new_chain: true}),
    });
    made[name] = entry.id;
  }
  await goto('prompts');
  await stands(page, '2b docs.md', 'After 1a plan.md');
  const fits = async (where) =>
    assert.ok(
      await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth),
      where + ' scrolls sideways at 390 px',
    );
  await fits('the Queue');
  await upload('new.md', '# New\n');
  const rows = page.getByRole('button', {name: /^Run after /}).locator('visible=true');
  await until('a row for each prompt', async () => (await rows.count()) === 3, limit(8000));
  for (const row of await rows.all()) {
    const box = await row.boundingBox();
    assert.ok(box.height >= 44 && box.width >= 44, 'a pick is smaller than 44 px');
  }
  const first = button(page, 'Run after 1a plan.md').locator('visible=true');
  assert.match(await first.innerText(), /next: 2a build\.md and 2b docs\.md/);
  await first.click();
  await page.locator('[data-add-split]').waitFor();
  await fits('Add a prompt');
}

async function exercise(service) {
  const {context, host, state} = service;
  const verify = watch(context, host);
  const page = await context.newPage();
  // The Queue opens as a List with three steps or fewer and keeps it; this script looks at the Flow.
  await page.addInitScript(() => localStorage.setItem('nightagent.flow.view.queue', 'flow'));
  await page.emulateMedia({reducedMotion: 'reduce'});
  const parts = {page, state, ...helpers(service, page)};
  try {
    if (page.viewportSize().width === 390) await onPhone(parts);
    else {
      await addThroughForm(parts);
      await drawn(parts);
      await oneLane(parts);
    }
    verify();
  } catch (error) {
    await printPageState(page);
    throw error;
  }
}

async function main() {
  const browser = await launch();
  try {
    const port = Number(process.env.NIGHTAGENT_E2E_QUEUE_FANOUT_PORT || 18425);
    const more = {harness: {command: holdCommand}, chains: {max_parallel_chains: 1}};
    for (const viewport of [
      {width: 1440, height: 1000},
      {width: 390, height: 844},
    ]) {
      await withService(
        browser,
        {basePath: '', port, schedule: dailySchedule(), viewport, more},
        exercise,
      );
    }
    console.log(
      'A split: the form, the arrows, the switch, one lane and the phone list work as written.',
    );
  } finally {
    await browser.close();
  }
}

main().catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
