'use strict';

// What the scripts of the chain share: how they find a step or a prompt, take the pictures and talk to the
// service.

const assert = require('node:assert/strict');
const {until} = require('./e2e-locator.cjs');
const {capture} = require('./e2e-screenshot-support.cjs');
const {limit} = require('./e2e-time.cjs');

const desktop = {width: 1440, height: 1000};
const phone = {width: 390, height: 844};

const role = (scope, kind, name) => scope.getByRole(kind, {name, exact: true});
const button = (scope, name) => role(scope, 'button', name);
const heading = (page, name) => role(page, 'heading', name).first();
const escaped = (name) => name.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
const whenItStarts = (page) => role(page, 'status', 'When it starts');
const hours = (page) => page.locator('[data-chain-status]').getByRole('status');
const runLink = (page) => page.locator('[data-chain-status] a[href^="#run/"]').first();
const notice = (page, text) =>
  role(page, 'region', 'Notices').getByText(text, {exact: true}).waitFor();

// A step of a run or a prompt of the chain: its node in the graph, or its line in the list of a phone.
function card(page, name) {
  const named = new RegExp('(^|\\s)' + escaped(name) + '(,|$)');
  return page.locator('.svelte-flow__node, ol[aria-label$="steps, in order"] > li').filter({
    has: page.getByRole('link', {name: named}).or(page.getByRole('button', {name: named})),
  });
}
const stands = (page, name, where) => card(page, name).filter({hasText: where}).waitFor();

async function settled(page) {
  await page.evaluate(async () => {
    await document.fonts.ready;
    await new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)));
  });
}

// shots takes one picture at each width, once ready says that the page shows what the picture is for, and
// checks that nothing scrolls sideways.
async function shots(page, name, ready) {
  for (const size of [desktop, phone]) {
    await page.setViewportSize(size);
    await ready();
    await settled(page);
    assert.ok(
      await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth),
      `${name} scrolls sideways at ${size.width} px`,
    );
    await capture(page, `${name}-${size === phone ? 'phone' : 'desktop'}`);
  }
  await page.setViewportSize(desktop);
  await ready();
}

function watch(context, host) {
  const errors = [];
  context.on('page', (page) => {
    page.on('pageerror', (error) => errors.push('page error: ' + error));
    page.on('console', (message) => {
      // A reload ends the reads that were on their way.
      if (message.type() === 'error' && !/ERR_ABORTED/.test(message.text()))
        errors.push('console error: ' + message.text());
    });
  });
  context.on('request', (request) => {
    if (!request.url().startsWith(host + '/') && !request.url().startsWith('data:'))
      errors.push('outside request: ' + request.url());
  });
  return () => assert.deepEqual(errors, []);
}

function helpers({context, app, api}, page) {
  const request = async (endpoint, method = 'GET', data) => {
    const reply = await context.request.fetch(api + endpoint, {method, data});
    assert.ok(reply.ok(), `${method} ${endpoint} answered ${reply.status()}`);
    return reply.json();
  };
  return {
    request,
    goto: (route) => page.goto(app + '#' + route),
    names: async () => (await request('/queue')).entries.map((entry) => entry.name),
    // finished answers the run once every one of its steps has ended.
    finished: async (id, timeout = limit(30000)) => {
      await until(
        'the run ' + id + ' to finish',
        () =>
          page.evaluate(
            async ({endpoint, run}) => {
              const status = await (await fetch(endpoint)).json();
              const found = status.runs?.find((item) => item.id === run);
              return found?.finished && !found.finished.startsWith('0001-');
            },
            {endpoint: api + '/status?limit=20', run: id},
          ),
        timeout,
      );
      return (await request('/status?limit=20')).runs.find((run) => run.id === id);
    },
    upload: async (name, content) => {
      // The link of the top bar; an empty chain offers a second one, a button on the page.
      await page
        .locator('header')
        .first()
        .getByRole('link', {name: 'Add a prompt', exact: true})
        .click();
      await heading(page, 'Add a prompt').waitFor();
      await button(page, 'Upload').click();
      await page
        .getByLabel('Choose a Markdown file')
        .setInputFiles({name, mimeType: 'text/markdown', buffer: Buffer.from(content)});
    },
    // The page says when the prompt starts before it is added, and the same afterwards.
    add: async (name, starts) => {
      await whenItStarts(page).filter({hasText: starts}).waitFor();
      const sentence = (await whenItStarts(page).innerText()).trim();
      // The button names what happens: a prompt that starts right away runs now.
      await button(
        page,
        sentence.startsWith('Starts right away') ? 'Run now' : 'Add to queue',
      ).click();
      await notice(page, `${name} was added. ${sentence}`);
      return sentence;
    },
  };
}

module.exports = {
  button,
  card,
  desktop,
  heading,
  helpers,
  hours,
  notice,
  phone,
  role,
  runLink,
  settled,
  shots,
  stands,
  watch,
  whenItStarts,
};
