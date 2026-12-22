'use strict';

const assert = require('node:assert/strict');
const {spawn} = require('node:child_process');
const {appendFile, cp, mkdir, mkdtemp, readFile, rm, unlink, writeFile} = require('node:fs/promises');
const {homedir, tmpdir} = require('node:os');
const path = require('node:path');
const {chromium} = require(process.env.NIGHTAGENT_PLAYWRIGHT || 'playwright-core');
const {desktopSchedules, phoneSchedules} = require('./e2e-schedules.cjs');

const root = path.resolve(__dirname, '..');
const port = process.env.NIGHTAGENT_E2E_PORT || '18080';
const modelPort = process.env.NIGHTAGENT_E2E_VLLM_PORT || '18991';
const url = 'http://127.0.0.1:' + port;
const screenshots = process.env.NIGHTAGENT_SCREENSHOTS || path.join(root, 'docs', 'screenshots');
const timeout = 15000;
const sleep = ms => new Promise(resolve => setTimeout(resolve, ms));

async function healthy(child, endpoint, lastOutput) {
  const end = Date.now() + 6000;
  while (Date.now() < end) {
    if (child.exitCode !== null) throw new Error(lastOutput());
    try { if ((await fetch(endpoint)).ok) return; } catch {}
    await sleep(100);
  }
  throw new Error('Service unavailable at ' + endpoint + '\n' + lastOutput());
}

const visibleTip = '.tip:visible';
// One tab per section. All of them are one form, so a change, a save or an error can be in a tab that is not open.
async function settingsTabs(page, values) {
  const tab = name => page.getByRole('tab',{name,exact:true});
  const field = name => page.getByRole('tabpanel').getByLabel(name,{exact:true}); // in the open tab
  const about = name => page.getByRole('button',{name:'About ' + name,exact:true});
  const save = () => page.getByRole('button',{name:'Save settings'}).click();
  const saved = () => page.locator('#settings-result').getByText('Settings saved.',{exact:true}).waitFor();
  const opened = async name => {
    assert.deepEqual(await page.locator('[role=tab][aria-selected=true]').allInnerTexts(),[name]);
    assert.equal(await page.getByRole('tabpanel').count(),1,'more than one section shows');
    assert.equal(await page.getByRole('tabpanel',{name,exact:true}).count(),1,'the tab shows another section');
  };
  const focused = locator => locator.evaluate(element => element === document.activeElement);
  const names = ['Schedule','Budget & retries','Chains & Git','Harness','Claude setup','Report model','Logs','Recurring prompts','Folders','Server'];
  assert.deepEqual(await page.getByRole('tab').allInnerTexts(),names);
  const shown = [];
  for (const name of names) {
    await tab(name).click();
    await opened(name);
    const fields = page.locator('[data-key]:visible');
    shown.push(...await fields.evaluateAll(inputs => inputs.map(input => input.dataset.key)));
    assert.equal(await page.getByRole('button',{name:/^About /}).count(),await fields.count(),name + ' has a setting without an "i"');
  }
  const settings = await values();
  assert.deepEqual(shown.sort(),Object.entries(settings).flatMap(([section,items]) => Object.keys(items).map(key => section + '.' + key)).sort());
  const unexplained = await page.locator('[data-key]').evaluateAll(inputs => inputs.filter(input =>
    (document.getElementById(input.getAttribute('aria-describedby'))?.textContent || '').length < 20).map(input => input.dataset.key));
  assert.deepEqual(unexplained,[]);
  // The "i" explains on hover and on focus.
  await tab('Budget & retries').click();
  assert.equal(await page.locator(visibleTip).count(),0);
  await about('Max retries').hover();
  await page.locator(visibleTip).getByText(/ordinary failure/).waitFor();
  await page.locator(visibleTip).hover();
  assert.equal(await page.locator(visibleTip).count(),1,'the text closes when the pointer moves onto it');
  await page.getByRole('heading',{name:'Settings',exact:true}).hover();
  assert.equal(await page.locator(visibleTip).count(),0,'the text stays after the pointer left');
  await about('Cutoff').focus();
  await page.locator(visibleTip).getByText(/usage limit/).waitFor();
  await about('Max retries').hover();
  assert.match((await page.locator(visibleTip).allInnerTexts()).join('|'),/^[^|]*ordinary failure[^|]*$/,'two texts show at once');
  await page.getByRole('heading',{name:'Settings',exact:true}).hover();
  await page.locator(visibleTip).getByText(/usage limit/).waitFor();
  await page.keyboard.press('Escape');
  assert.equal(await page.locator(visibleTip).count(),0,'Escape does not close the text');
  // The pointer may rest on an "i" while the keyboard moves on. The last one used wins.
  await about('Max retries').hover();
  await page.locator(visibleTip).getByText(/ordinary failure/).waitFor();
  await about('Backoff').focus();
  assert.match((await page.locator(visibleTip).allInnerTexts()).join('|'),/^[^|]*doubles with each[^|]*$/,'a resting pointer hides the text of the focused "i"');
  await field('Cutoff').focus();
  await page.getByRole('heading',{name:'Settings',exact:true}).hover();
  await about('Max retries').hover();
  await page.locator(visibleTip).getByText(/ordinary failure/).waitFor();
  await page.keyboard.press('Escape');
  assert.equal(await page.locator(visibleTip).count(),0,'Escape does not close a text that the pointer opened');
  await page.getByRole('heading',{name:'Settings',exact:true}).hover();
  await about('Max retries').hover();
  await page.locator(visibleTip).click();
  assert.equal(await page.locator(visibleTip).count(),0,'a click does not close the text that covers the page');
  // Closed with Escape, it opens again when the keyboard comes back, and then stays.
  await about('Cutoff').focus();
  await page.keyboard.press('Escape');
  await page.keyboard.press('Tab');
  await page.keyboard.press('Shift+Tab');
  await page.mouse.move(5,5);
  await page.mouse.move(9,9);
  await page.locator(visibleTip).getByText(/usage limit/).waitFor();
  await page.keyboard.press('Tab');
  await page.getByRole('heading',{name:'Settings',exact:true}).hover();
  // The keyboard moves between the tabs.
  await tab('Server').focus();
  for (const [key,name] of [['ArrowRight','Schedule'],['ArrowLeft','Server'],['Home','Schedule'],['End','Server'],['ArrowLeft','Folders']]) {
    await page.keyboard.press(key);
    await opened(name);
    assert.ok(await focused(tab(name)),key + ' leaves the focus on another tab');
  }
  assert.equal(await page.locator('[role=tab][tabindex="0"]').count(),1,'the Tab key stops at every tab');
  // Alt+Left is Back in most browsers, so it is not for the tabs.
  await tab('Folders').dispatchEvent('keydown',{key:'ArrowLeft',altKey:true});
  await opened('Folders');
  // Changes in two tabs are saved together, and the open tab stays.
  await tab('Budget & retries').click();
  await field('Max retries').fill('2');
  await tab('Harness').click();
  await field('Model').fill('two-tabs');
  await tab('Budget & retries').click();
  assert.equal(await field('Max retries').inputValue(),'2','another tab dropped a change');
  await save();
  await saved();
  await opened('Budget & retries');
  assert.deepEqual([(await values()).budget.max_retries,(await values()).harness.model],[2,'two-tabs']);
  await page.getByRole('link',{name:'Runs',exact:true}).click();
  await page.getByRole('heading',{name:'Runs',exact:true}).first().waitFor();
  await page.getByRole('link',{name:'Settings',exact:true}).click();
  await page.getByRole('heading',{name:'Settings',exact:true}).waitFor();
  await opened('Budget & retries');
  // A mistake in a tab that is not open opens it, whether the page or the service finds it.
  for (const [name,label,typed,message] of [
    ['Budget & retries','Retry minutes','',/Retry minutes requires a number/],
    ['Schedule','Days','Sunday',/Days requires a JSON array/],
    ['Chains & Git','Pattern','one',/chains\.pattern needs three capture groups/],
    ['Chains & Git','Max parallel chains','0',/chains\.max_parallel_chains must be at least 1/],
    ['Report model','Temperature','3',/report\.temperature must be from 0 to 2/]
  ]) {
    await tab(name).click();
    const before = await field(label).inputValue();
    await field(label).fill(typed);
    await tab('Server').click();
    await save();
    await page.locator('#notice').getByText(message).waitFor();
    await opened(name);
    assert.ok(await focused(field(label)),'the mistake in ' + label + ' is not in focus');
    await field(label).fill(before);
  }
  await tab('Budget & retries').click();
  await field('Max retries').fill('1');
  await tab('Harness').click();
  await field('Model').fill('');
  await save();
  await saved();
}
// On a phone every tab and every explanation stays inside the screen, and a save stays where it was.
async function settingsTips(page) {
  await page.mouse.move(0,0);
  for (const name of await page.getByRole('tab').allInnerTexts()) {
    await page.getByRole('tab',{name,exact:true}).click();
    for (const info of await page.getByRole('button',{name:/^About /}).all()) {
      for (const atTop of [false,true]) {
        await info.evaluate((element,top) => { element.blur(); if (top) element.scrollIntoView({block:'start'}); element.focus({preventScroll:top}); },atTop);
        const box = await page.locator(visibleTip).boundingBox();
        const label = await info.getAttribute('aria-label') + (atTop ? ' at the top of the screen' : '');
        assert.ok(box.x >= 0 && box.x + box.width <= 390 && box.y >= 0 && box.y + box.height <= 844,label + ' is cut off: ' + JSON.stringify(box));
      }
    }
    assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth),name + ' overflows');
  }
  await page.getByRole('tab',{name:'Budget & retries',exact:true}).click();
  const saveButton = page.getByRole('button',{name:'Save settings'});
  await saveButton.scrollIntoViewIfNeeded();
  const top = async () => (await saveButton.boundingBox()).y;
  const before = await top();
  await saveButton.click();
  await page.locator('#settings-result').getByText('Settings saved.',{exact:true}).waitFor();
  assert.ok(Math.abs(await top() - before) < 60,'saving moves the page from ' + before + ' to ' + await top());
}

async function main() {
  const temp = await mkdtemp(path.join(tmpdir(), 'nightagent-e2e-'));
  const children = [];
  let browser;
  const boot = (bin, args, extra = {}) => {
    let text = '';
    const child = spawn(path.join(root,'build',bin),args,{
      cwd:root,env:{...process.env,...extra},
      stdio:['ignore','pipe','pipe']
    });
    child.stdout.on('data',chunk => { text += chunk; });
    child.stderr.on('data',chunk => { text += chunk; });
    child.on('error',error => { text += error.message; });
    children.push(child);
    return [child,() => text];
  };
  try {
    await mkdir(path.join(temp,'share','inbox'),{recursive:true});
    await mkdir(screenshots,{recursive:true});
    // Next to the configuration, as installed, so Settings shows no path of this computer.
    await cp(path.join(root,'templates'),path.join(temp,'templates'),{recursive:true});
    const config = path.join(temp,'nightagent.yaml');
    await writeFile(config,JSON.stringify({
      schedule:{days:[],stop_after:''},recurring:{enabled:true,scripts_enabled:true,scan_interval:'1s'},budget:{retry_minutes:0.005,max_retries:0,exit_codes:null}, // null: a list that the user left empty in the file
      harness:{command:[path.join(root,'build','fake-claude'),'-p','{prompt}'],timeout:'8s'},
      report:{
        url:'http://127.0.0.1:' + modelPort, model:'e2e-model', retry_interval:'250ms'
      },
      server:{bind:'127.0.0.1',port:Number(port),base_path:'/night'}
    }));
    await writeFile(path.join(temp,'share','inbox','1a-budget.md'),'[BUDGET:1] [SLEEP:1s] Simulate an overnight step.');
    await writeFile(path.join(temp,'share','inbox','2a-follow-up.md'),'[HTML] Run after the budget wait.');
    await writeFile(path.join(temp,'share','inbox','1b-review.md'),'[SLEEP:6s] Run independently.');
    const [model,modelOutput] = boot('fake-vllm',['-address','127.0.0.1:' + modelPort]);
    const [agent,output] = boot('nightagent',['-config',config,'serve'],{
      VLLM_URL:'http://127.0.0.1:' + modelPort,VLLM_MODEL:'e2e-model',FAKE_CLAUDE_STATE:temp
    });
    await healthy(agent,url+'/healthz',output);
    browser = await chromium.launch({
      ...(process.env.NIGHTAGENT_CHROMIUM ? {executablePath:process.env.NIGHTAGENT_CHROMIUM} : {})
    });
    const context = await browser.newContext({viewport:{width:1440,height:1000}});
    const errors = [];
    const external = [];
    context.on('request',request => {
      if (!request.url().startsWith(url + '/') && !request.url().startsWith('data:')) external.push(request.url());
    });
    const page = await context.newPage();
    page.on('pageerror',error => errors.push(String(error)));
    // The schedule scenarios provoke refusals, which the browser reports as errors.
    const refusal = /status of (404|409|412|422) /;
    page.on('console',message => { if (message.type() === 'error' && !refusal.test(message.text())) errors.push(message.text()); });
    page.setDefaultTimeout(timeout);
    const goto = hash => page.goto(url + '/night/' + (hash ? '#' + hash : ''));
    const heading = title => page.getByRole('heading',{name:title,exact:true}).first();
    const openTab = name => page.getByRole('tab',{name,exact:true}).click();
    const shot = async name => {
      await page.evaluate(async () => { await document.fonts.ready; window.scrollTo(0, 0); });
      for (const frame of page.frames()) {
        const text = await frame.evaluate(() => document.body.innerText + [...document.querySelectorAll('input,textarea')].filter(field => field.offsetHeight).map(field => field.value));
        assert.ok(!text.includes(homedir()),name + ' shows the home folder'); // The screenshots are public.
      }
      await page.screenshot({path:path.join(screenshots,name+'.png'),fullPage:true,animations:'disabled'});
    };
    await goto('prompts');
    await heading('Prompts').waitFor();
    await page.getByRole('button',{name:'New prompt'}).click();
    await page.getByLabel('Filename').fill('3a-local-check.md');
    await page.getByLabel('Markdown').fill('## Check\n\n**Review** the new prompt.');
    await page.getByRole('button',{name:'Save prompt'}).click();
    await heading('local-check').waitFor();
    await page.getByRole('button',{name:'Move 3a-local-check.md up'}).click();
    await page.getByText('2a-local-check.md',{exact:true}).waitFor();
    assert.equal(await page.evaluate(() => document.activeElement.getAttribute('aria-label')),'Move 2a-local-check.md up','moving a prompt dropped the focus');
    await shot('prompts-desktop');
    // A prompt dropped in the share shows up by itself, and an open draft survives that,
    // leaving the page, and a Close that is not confirmed.
    await page.getByRole('button',{name:'New prompt'}).click();
    await page.getByLabel('Filename').fill('9d-draft.md');
    await page.getByLabel('Markdown').fill('A long draft');
    await writeFile(path.join(temp,'share','inbox','1c-dropped.md'),'Dropped from the share');
    await page.getByText('1c-dropped.md',{exact:true}).waitFor();
    assert.equal(await page.getByLabel('Markdown').inputValue(),'A long draft');
    page.once('dialog',dialog => dialog.dismiss());
    await page.getByRole('button',{name:'Close',exact:true}).click();
    await page.getByRole('link',{name:'Runs',exact:true}).click();
    await heading('Runs').waitFor();
    await page.getByRole('link',{name:'Prompts',exact:true}).click();
    assert.equal(await page.getByLabel('Markdown').inputValue(),'A long draft');
    page.once('dialog',dialog => dialog.accept());
    await page.getByRole('button',{name:'Close',exact:true}).click();
    await page.getByLabel('Markdown').waitFor({state:'detached'});
    // The focus stays on a prompt when a chain before it goes away.
    await writeFile(path.join(temp,'share','inbox','1d-late.md'),'Dropped later');
    const late = page.locator('article',{hasText:'1d-late.md'}).getByRole('button',{name:'Edit'});
    await late.focus();
    await rm(path.join(temp,'share','inbox','1c-dropped.md'));
    await page.getByText('1c-dropped.md',{exact:true}).waitFor({state:'detached'});
    assert.equal(await late.evaluate(element => element === document.activeElement),true,'a removed chain dropped the focus');
    await rm(path.join(temp,'share','inbox','1d-late.md'));
    await page.getByText('1d-late.md',{exact:true}).waitFor({state:'detached'});
    // One failed load does not leave the page stuck on its error.
    await goto('runs');
    await page.route('**/api/prompts',request => request.abort(),{times:1});
    await page.getByRole('link',{name:'Prompts',exact:true}).click();
    await heading('This page could not be loaded').waitFor();
    await heading('local-check').waitFor();
    errors.splice(0,errors.length,...errors.filter(text => !/ERR_FAILED/.test(text)));
    // A slow view keeps the old one on screen until it is ready.
    await page.route('**/api/settings',async request => { await sleep(500); await request.continue(); },{times:1});
    await page.getByRole('link',{name:'Settings',exact:true}).click();
    await sleep(200);
    assert.equal(await heading('Prompts').isVisible(),true,'the page went blank while Settings loaded');
    await heading('Settings').waitFor();
    await openTab('Budget & retries');
    await page.getByLabel('Max retries',{exact:true}).fill('1');
    await page.getByRole('button',{name:'Save settings'}).click();
    await page.getByText('Settings saved.',{exact:true}).first().waitFor();
    const message = await page.locator('#notice').boundingBox();
    assert.ok(message.y >= 0 && message.y + message.height <= 1000,'the message is off screen');
    await page.getByRole('button',{name:'Dismiss message'}).click();
    await page.locator('#notice').waitFor({state:'hidden'});
    assert.match(await readFile(config,'utf8'),/max_retries: 1/);
    await openTab('Harness');
    await page.getByLabel('Extra args',{exact:true}).fill('--dangerously-skip-permissions --note "two words"');
    await page.getByRole('button',{name:'Save settings'}).click();
    await page.getByText('Settings saved.',{exact:true}).first().waitFor();
    assert.match(await readFile(config,'utf8'),/- --dangerously-skip-permissions\n\s+- --note\n\s+- two words/);
    const field = name => page.getByLabel(name,{exact:true});
    const save = () => page.getByRole('button',{name:'Save settings'}).click();
    const savedFlags = async () => (await (await context.request.get(url + '/night/api/settings')).json()).values.harness.extra_args;
    assert.equal(await field('Extra args').inputValue(),'--dangerously-skip-permissions --note "two words"');
    for (const [typed,message] of [['--note "open',/unclosed quote/],['--note "say \\"hi\\""',/escape/],['[] --flag',/without brackets/]]) {
      await field('Extra args').fill(typed);
      await save();
      await page.locator('#notice').getByText(message).waitFor();
      assert.ok(await page.evaluate(() => document.querySelector('#notice').getBoundingClientRect().top >= 0),'the error is off screen');
    }
    for (const [typed,flags] of [["[--resume, 'a b', --x]",['--resume','a b','--x']],['["--json","a, b"]',['--json','a, b']],['',[]]]) {
      await field('Extra args').fill(typed);
      await save();
      await page.getByText('Settings saved.',{exact:true}).first().waitFor();
      assert.deepEqual(await savedFlags(),flags);
    }
    await openTab('Recurring prompts');
    assert.deepEqual([await field('Enabled').isEnabled(),await field('Scripts enabled').isEnabled()],[true,false],'only the host may allow scripts');
    await settingsTabs(page,async () => (await (await context.request.get(url + '/night/api/settings')).json()).values);
    const refused = errors.filter(text => /status of 400/.test(text)); // the three values that only the service can refuse
    assert.equal(refused.length,3,'the service accepted a wrong setting');
    errors.splice(0,errors.length,...errors.filter(text => !refused.includes(text)));
    await openTab('Harness');
    const original = await field('Command').inputValue();
    await page.getByRole('button',{name:'Codex',exact:true}).click();
    await page.getByText(/Codex is filled in.*Without --dangerously-bypass-approvals-and-sandbox/).waitFor();
    assert.match(await field('Command').inputValue(),/^\["codex","exec"/);
    assert.match(await field('Resume command').inputValue(),/^codex exec .*resume .*\{session_id\}/);
    assert.equal(await field('Extra args').inputValue(),'');
    await page.getByRole('button',{name:'About Extra args',exact:true}).focus();
    await shot('settings-desktop');
    assert.doesNotMatch(await readFile(config,'utf8'),/codex/);
    await page.getByRole('button',{name:'Test harness',exact:true}).click();
    await page.getByText(/Save your changes first/).waitFor();
    await field('Command').fill('/opt/tools/claude -p {prompt}');
    await page.getByRole('button',{name:'Claude Code',exact:true}).click();
    assert.match(await field('Command').inputValue(),/^\/opt\/tools\/claude -p --output-format/);
    await save();
    await page.getByText('Settings saved.',{exact:true}).first().waitFor();
    await page.getByRole('button',{name:'Pi',exact:true}).click();
    assert.match(await field('Command').inputValue(),/^pi /);
    await page.getByRole('button',{name:'Claude Code',exact:true}).click();
    assert.match(await field('Command').inputValue(),/^\/opt\/tools\/claude /);
    await field('Command').fill(original);
    await save();
    await page.getByText('Settings saved.',{exact:true}).first().waitFor();
    await page.getByRole('button',{name:'Test harness',exact:true}).click();
    await page.getByText(/fake-claude · ## Summary[\s\S]*The simulated task completed successfully/).waitFor();
    await page.getByRole('button',{name:'Test vLLM connection'}).click();
    await page.getByText(/e2e-model ·/).waitFor();
    // The result of a test is shown, also after a save or another view in the meantime.
    const result = page.locator('#settings-result');
    const slowTest = async () => {
      await page.route('**/api/test/vllm',async request => { await sleep(1200); await request.continue(); },{times:1});
      await page.getByRole('button',{name:'Test vLLM connection'}).click();
      await result.getByText('Testing…').waitFor();
    };
    await slowTest();
    await page.getByRole('link',{name:'Runs',exact:true}).click();
    await heading('Runs').waitFor();
    await page.getByRole('link',{name:'Settings',exact:true}).click();
    await result.getByText('Testing…').waitFor({timeout:900});
    await result.getByText(/e2e-model ·/).waitFor({timeout:3000});
    await slowTest();
    await save();
    await result.getByText('Settings saved.',{exact:true}).waitFor();
    await result.getByText(/e2e-model ·/).waitFor({timeout:3000});
    // A test result does not hide that a saved port waits for a restart.
    await openTab('Server');
    const savedPort = await field('Port').inputValue();
    await field('Port').fill('26399');
    await save();
    const restart = page.locator('#restart-note');
    await restart.waitFor();
    await page.getByRole('button',{name:'Test vLLM connection'}).click();
    await result.getByText(/e2e-model ·/).waitFor();
    assert.match(await restart.innerText(),/Restart NightAgent/,'a test result hides the restart note');
    await page.getByRole('link',{name:'Runs',exact:true}).click();
    await heading('Runs').waitFor();
    await page.getByRole('link',{name:'Settings',exact:true}).click();
    await heading('Settings').waitFor();
    await restart.waitFor();
    assert.match(await result.innerText(),/e2e-model ·/,'the restart note hides a test result');
    // The note goes as soon as nothing waits for a restart, whatever the last message was.
    await save();
    await result.getByText('Settings saved.',{exact:true}).waitFor();
    await restart.waitFor();
    await page.route('**/api/settings',async request => {
      const response = await request.fetch();
      await request.fulfill({response,json:{...await response.json(),restart_required:false}});
    },{times:1});
    await page.getByRole('link',{name:'Runs',exact:true}).click();
    await heading('Runs').waitFor();
    await page.getByRole('link',{name:'Settings',exact:true}).click();
    await heading('Settings').waitFor();
    assert.doesNotMatch(await page.locator('#content').innerText(),/Restart NightAgent/,'the page asks for a restart that has happened');
    await openTab('Server');
    await field('Port').fill(savedPort);
    await save();
    await restart.waitFor({state:'detached'});
    // A click on the link of the open view changes nothing, also not for the next save.
    await openTab('Report model');
    await page.setViewportSize({width:1440,height:400});
    await page.evaluate(() => window.scrollTo(0,300));
    await page.evaluate(() => [...document.querySelectorAll('.sidebar nav a')].find(link => link.dataset.page === 'settings').click());
    await sleep(100);
    await page.evaluate(() => document.querySelector('#settings-form').requestSubmit());
    await result.getByText('Settings saved.',{exact:true}).waitFor();
    assert.equal(await page.evaluate(() => window.scrollY),300,'a save moved the page');
    await page.setViewportSize({width:1440,height:1000});
    await openTab('Harness');
    // One failed load does not leave Settings stuck on its error.
    await goto('runs');
    await page.route('**/api/settings',request => request.abort(),{times:1});
    await page.getByRole('link',{name:'Settings',exact:true}).click();
    await heading('This page could not be loaded').waitFor();
    await heading('Settings').waitFor({timeout:5000});
    errors.splice(0,errors.length,...errors.filter(text => !/ERR_FAILED/.test(text)));
    // Leaving while a save is on its way does not bring Settings back.
    await page.route('**/api/settings',async request => { await sleep(500); await request.continue(); },{times:1});
    await page.getByRole('button',{name:'Save settings'}).click();
    await page.getByRole('link',{name:'Runs',exact:true}).click();
    await page.getByText('Settings saved.',{exact:true}).first().waitFor();
    assert.equal(await heading('Runs').isVisible(),true,'a finished save replaced the page');
    const scheduled = path.join(temp,'share','scheduled');
    await desktopSchedules({page,goto,heading,shot,scheduled});
    errors.splice(0,errors.length,...errors.filter(text => !/ERR_FAILED/.test(text)));
    await page.setViewportSize({width:390,height:844});
    for (const [name, route] of [['prompts','prompts'],['settings','settings']]) {
      await goto(route);
      await page.locator('h1').first().waitFor();
      assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth),name + ' overflows');
      await shot(name+'-phone');
      if (name === 'settings') await settingsTips(page);
    }
    await phoneSchedules({page,goto,heading,shot});
    assert.deepEqual(external,[]);
    assert.deepEqual(errors,[]);
    assert.equal(model.exitCode,null,modelOutput());
    console.log('Prompt, settings and schedule browser workflows passed. No external requests.');
  } finally {
    if (browser) await browser.close();
    for (const child of children) {
      if (child.exitCode === null) {
        child.kill();
        await Promise.race([new Promise(resolve => child.once('exit',resolve)),sleep(3000)]);
      }
    }
    await rm(temp,{recursive:true,force:true});
  }
}

main().catch(error => { console.error(error); process.exitCode=1; });
