'use strict';

// Settings > Sources browser workflow. This script is intentionally standalone.

const assert = require('node:assert/strict');
const {spawn} = require('node:child_process');
const {cp, mkdir, mkdtemp, rm, writeFile} = require('node:fs/promises');
const {tmpdir} = require('node:os');
const path = require('node:path');
const {chromium} = require(process.env.NIGHTAGENT_PLAYWRIGHT || 'playwright-core');

const root = path.resolve(__dirname, '..');
const port = Number(process.env.NIGHTAGENT_E2E_SOURCES_PORT || 18420);
const sleep = milliseconds => new Promise(resolve => setTimeout(resolve, milliseconds));

async function healthy(child, endpoint, output) {
  const deadline = Date.now() + 10000;
  while (Date.now() < deadline) {
    if (child.exitCode !== null) throw new Error(output());
    try {
      if ((await fetch(endpoint)).ok) return;
    } catch {
      // The service may still be opening its listener.
    }
    await sleep(100);
  }
  throw new Error('Service unavailable at ' + endpoint + '\n' + output());
}

async function stop(child) {
  if (!child || child.exitCode !== null) return;
  child.kill('SIGTERM');
  await Promise.race([new Promise(resolve => child.once('exit', resolve)), sleep(3000)]);
  if (child.exitCode === null) child.kill('SIGKILL');
}

async function main() {
  const temp = await mkdtemp(path.join(tmpdir(), 'nightagent-sources-'));
  const origin = 'http://127.0.0.1:' + port;
  const api = origin + '/api';
  const config = path.join(temp, 'nightagent.yaml');
  const team = path.join(temp, 'team');
  const archive = path.join(temp, 'archive');
  let child;
  let browser;
  let context;
  let output = '';
  try {
    await mkdir(path.join(temp, 'share', 'inbox'), {recursive:true});
    await mkdir(path.join(archive, 'inbox'), {recursive:true});
    await cp(path.join(root, 'templates'), path.join(temp, 'templates'), {recursive:true});
    await writeFile(config, JSON.stringify({
      schedule:{days:[], start:'22:30', stop_after:'', timezone:'UTC'},
      folders:{share:path.join(temp, 'share'), schedule_by_name:false},
      harness:{command:[path.join(root, 'build', 'fake-claude'), '-p', '{prompt}'], timeout:'8s'},
      server:{bind:'127.0.0.1', port},
    }));
    child = spawn(path.join(root, 'build', 'nightagent'), ['-config', config, 'serve'], {
      cwd:root,
      env:{...process.env, FAKE_CLAUDE_STATE:temp},
      stdio:['ignore', 'pipe', 'pipe'],
    });
    child.stdout.on('data', chunk => { output += chunk; });
    child.stderr.on('data', chunk => { output += chunk; });
    child.on('error', error => { output += error.message; });
    await healthy(child, origin + '/healthz', () => output);

    browser = await chromium.launch(
      process.env.NIGHTAGENT_CHROMIUM ? {executablePath:process.env.NIGHTAGENT_CHROMIUM} : {},
    );
    context = await browser.newContext({viewport:{width:1280, height:900}});
    const errors = [];
    const page = await context.newPage();
    page.setDefaultTimeout(18000);
    page.on('pageerror', error => errors.push(String(error)));
    page.on('console', message => {
      if (message.type() === 'error' && !/status of (400|409|412)/.test(message.text()))
        errors.push(message.text());
    });

    await page.goto(origin + '/#settings');
    await page.getByRole('tab', {name:'Sources'}).click();
    await page.getByText('Prompts come from the share only').waitFor();

    const openNewFolder = async (name, id, folder) => {
      await page.getByRole('button', {name:'Add source'}).click();
      const sheet = page.getByRole('dialog', {name:'Add source'});
      await sheet.getByLabel('Name').fill(name);
      await sheet.getByLabel('ID').fill(id);
      await sheet.getByLabel('Folder').fill(folder);
      return sheet;
    };

    // A missing folder gives an actionable failed test and cannot be saved.
    let sheet = await openNewFolder('Team share', 'team', team);
    assert.equal(await sheet.getByRole('button', {name:'Add source'}).isDisabled(), true);
    await sheet.getByRole('button', {name:'Test connection'}).click();
    await sheet.getByRole('alert').waitFor();
    assert.equal(await sheet.getByRole('button', {name:'Add source'}).isDisabled(), true);

    // The same draft passes once the folder exists; no fields are retyped.
    await mkdir(path.join(team, 'inbox'), {recursive:true});
    await sheet.getByRole('button', {name:'Test connection'}).click();
    await sheet.getByText('It works').waitFor();
    await sheet.getByRole('button', {name:'Add source'}).click();
    await page.getByRole('button', {name:'Edit Team share'}).waitFor();

    sheet = await openNewFolder('Archive', 'archive', archive);
    await sheet.getByRole('button', {name:'Test connection'}).click();
    await sheet.getByText('It works').waitFor();
    await sheet.getByRole('button', {name:'Add source'}).click();
    await page.getByRole('button', {name:'Edit Archive'}).waitFor();

    // New sources start last; arrows reorder without exposing priority numbers.
    await page.getByRole('button', {name:'Move Archive up'}).click();
    await page.getByRole('button', {name:'Move Archive up'}).waitFor({state:'attached'});
    assert.equal(await page.getByText(/priority/i).count(), 0);

    // Keep a queued copy so removal must offer both contracted choices.
    await writeFile(path.join(team, 'inbox', 'queued.md'), '# Queued from the team source.\n');
    const queued = await context.request.post(api + '/queue', {
      data:{source:'team', file:'queued.md', new_chain:true},
    });
    assert.equal(queued.status(), 201, 'could not queue a prompt from the added source');

    // Switching off explains that copies are held until it is on again.
    await page.getByRole('switch', {name:'Team share on'}).click();
    const off = page.getByRole('alertdialog', {name:'Switch off Team share?'});
    await off.getByText(/held.*on again/i).waitFor();
    await off.getByRole('button', {name:'Switch off'}).click();
    await page.getByRole('switch', {name:'Team share on'}).waitFor();

    // The queued prompt forces the explicit keep/drop choice when removing its source.
    await page.getByRole('button', {name:'Edit Team share'}).click();
    sheet = page.getByRole('dialog', {name:'Edit Team share'});
    await sheet.getByRole('button', {name:'Remove this source'}).click();
    const remove = page.getByRole('alertdialog', {name:'Remove Team share?'});
    await remove.getByRole('radio', {name:/Let them run/}).waitFor();
    await remove.getByRole('radio', {name:/Take them out/}).check();
    await remove.getByRole('button', {name:'Remove source'}).click();
    await page.getByRole('button', {name:'Edit Team share'}).waitFor({state:'detached'});

    await page.setViewportSize({width:390, height:844});
    assert.ok(
      await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth),
      'Sources settings overflow at 390 px',
    );
    await page.getByRole('button', {name:'Edit Archive'}).click();
    await page.getByRole('dialog', {name:'Edit Archive'}).waitFor();
    assert.ok(
      await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth),
      'Source sheet overflows at 390 px',
    );
    assert.deepEqual(errors, []);
    console.log('Sources settings browser workflow passed.');
  } finally {
    if (context) await context.close();
    if (browser) await browser.close();
    await stop(child);
    await rm(temp, {recursive:true, force:true});
  }
}

main().catch(error => {
  console.error(error);
  process.exitCode = 1;
});
