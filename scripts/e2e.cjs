'use strict';

const assert = require('node:assert/strict');
const {spawn} = require('node:child_process');
const {mkdir, mkdtemp, readFile, rm, writeFile} = require('node:fs/promises');
const {tmpdir} = require('node:os');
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
    const config = path.join(temp,'nightagent.yaml');
    await writeFile(config,JSON.stringify({
      schedule:{days:[],stop_after:''},recurring:{enabled:true,scripts_enabled:true,scan_interval:'1s'},budget:{retry_minutes:0.005,max_retries:0},
      harness:{command:[path.join(root,'build','fake-claude'),'-p','{prompt}'],timeout:'8s',
        night_note:path.join(root,'templates','night-note.txt'),continue_prompt:path.join(root,'templates','continue.txt')},
      report:{
        url:'http://127.0.0.1:' + modelPort, model:'e2e-model', retry_interval:'250ms',
        map_template:path.join(root,'templates','map.txt'),reduce_template:path.join(root,'templates','reduce.txt'),
        final_template:path.join(root,'templates','final.txt'),html_template:path.join(root,'templates','report.html')
      },
      server:{bind:'127.0.0.1',port:Number(port),base_path:'/night'}
    }));
    await writeFile(path.join(temp,'share','inbox','1a-budget.md'),'[BUDGET:1] [SLEEP:1s] Simulate an overnight step.');
    await writeFile(path.join(temp,'share','inbox','2a-follow-up.md'),'Run after the budget wait.');
    await writeFile(path.join(temp,'share','inbox','1b-review.md'),'[SLEEP:1s] Run independently.');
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
    const shot = async name => {
      await page.evaluate(async () => { await document.fonts.ready; window.scrollTo(0, 0); });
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
    await shot('prompts-desktop');
    await goto('settings');
    await heading('Settings').waitFor();
    await page.getByLabel('Max retries',{exact:true}).fill('1');
    await page.getByRole('button',{name:'Save settings'}).click();
    await page.getByText('Settings saved.',{exact:true}).first().waitFor();
    assert.match(await readFile(config,'utf8'),/max_retries: 1/);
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
    const original = await field('Command').inputValue();
    await page.getByRole('button',{name:'Codex',exact:true}).click();
    await page.getByText(/Codex is filled in.*Without --dangerously-bypass-approvals-and-sandbox/).waitFor();
    assert.match(await field('Command').inputValue(),/^\["codex","exec"/);
    assert.match(await field('Resume command').inputValue(),/^codex exec .*resume .*\{session_id\}/);
    assert.equal(await field('Extra args').inputValue(),'');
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
    await goto('tonight');
    await page.getByRole('button',{name:'Run now'}).click();
    await page.getByRole('link',{name:/budget 1a-budget/}).waitFor();
    await shot('tonight-desktop');
    await page.getByRole('link',{name:/budget 1a-budget/}).click();
    await page.getByRole('heading',{name:'Live log'}).waitFor();
    await page.getByText(/Fake Claude started/).waitFor();
    await page.getByRole('button',{name:'Pause scrolling'}).click();
    await page.getByRole('button',{name:'Resume scrolling'}).waitFor();
    await shot('step-desktop');
    const stepRoute = new URL(page.url()).hash.slice(1);
    await page.getByRole('link',{name:'Back to run'}).click();
    await heading('Chain a').waitFor({timeout:500}).catch(() => page.getByText('Chain a',{exact:true}).waitFor());
    const runRoute = new URL(page.url()).hash.slice(1);
    await shot('run-desktop');
    await goto('runs');
    await page.getByRole('link',{name:'Night overview'}).waitFor();
    await shot('runs-desktop');
    await goto('responses');
    await page.waitForFunction(() => [...document.querySelectorAll('a')].filter(link => link.textContent === 'Open report').length === 4);
    await shot('responses-desktop');
    const report = await page.locator('a[href$="/1a-budget.html"]').getAttribute('href');
    await page.goto(report);
    await heading('Overnight session summary').waitFor();
    await shot('report-desktop');
    const scheduled = path.join(temp,'share','scheduled');
    await desktopSchedules({page,goto,heading,shot,scheduled});
    await page.setViewportSize({width:390,height:844});
    for (const [name, route] of [
      ['tonight','tonight'],['runs','runs'],['run',runRoute],['step',stepRoute],
      ['prompts','prompts'],['responses','responses'],['settings','settings']
    ]) {
      await goto(route);
      await page.locator('h1').first().waitFor();
      assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth),name + ' overflows');
      await shot(name+'-phone');
    }
    await phoneSchedules({page,goto,heading,shot});
    await page.setViewportSize({width:390,height:844});
    await page.goto(report);
    await heading('Overnight session summary').waitFor();
    await shot('report-phone');
    assert.deepEqual(external,[]);
    assert.deepEqual(errors,[]);
    assert.equal(model.exitCode,null,modelOutput());
    console.log('Browser workflow, recurring prompts and 23 desktop/phone screenshots passed. No external requests.');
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
