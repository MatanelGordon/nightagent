// Round 4 of the sketch: Run tabs, Step header on a phone, Logs filter alignment, the floating Settings save bar.
const {chromium} = require(process.env.PW || 'playwright-core');
const dir = 'file://' + __dirname + '/../sketch/';
const fail = (m) => { console.log('FAIL', m); process.exitCode = 1; };
const visible = (page, sel) => page.$eval(sel, (e) => e.offsetParent !== null && !e.closest('[hidden]'));
const overlap = (a, b) => a.x < b.x + b.width && b.x < a.x + a.width && a.y < b.y + b.height && b.y < a.y + a.height;

async function runTabs(ctx, w) {
  const page = await ctx.newPage(); await page.goto(dir + 'run.html');
  const tabs = await page.$$eval('[role=tablist] [role=tab]', (els) => els.map((e) => e.textContent.trim()));
  if (!tabs.some((t) => /^Steps/.test(t)) || !tabs.some((t) => /^Events/.test(t))) return fail(`run ${w}: tabs are ${JSON.stringify(tabs)}`);
  const panel = (name) => page.$eval(`[role=tab]:text-matches("^${name}")`, (t) => { const p = document.getElementById(t.getAttribute('aria-controls')); return p && p.offsetParent !== null && !p.hidden; });
  if (!(await panel('Steps')) || (await panel('Events'))) fail(`run ${w}: Steps should show first, alone`);
  await page.click('[role=tab]:text-matches("^Events")');
  if ((await panel('Steps')) || !(await panel('Events'))) fail(`run ${w}: the Events tab did not switch`);
  await page.close();
}
async function stepHeader(ctx) {
  const page = await ctx.newPage(); await page.goto(dir + 'step.html');
  const h1 = await page.$('main h1');
  const box = await h1.boundingBox();
  const lineHeight = await h1.evaluate((e) => parseFloat(getComputedStyle(e).lineHeight) || 30);
  if (box.height > lineHeight * 1.5) fail(`step 390: the title wraps (${box.height}px for a ${lineHeight}px line)`);
  for (const b of await page.$$('main header :is(button, a.btn, a.btn-primary, a.btn-quiet)')) {
    if (!(await b.isVisible())) continue;
    if (overlap(box, await b.boundingBox())) fail('step 390: the title overlaps an action: ' + (await b.textContent()).trim());
  }
  await page.close();
}
async function logsAlign(ctx, name) {
  const page = await ctx.newPage(); await page.goto(dir + name + '.html');
  const items = await page.$$eval('[data-filters] :is(button, input, [role=group] > button):not([hidden])', (els) => els.filter((e) => e.offsetParent !== null).map((e) => { const r = e.getBoundingClientRect(); return {t: (e.getAttribute('aria-label') || e.placeholder || e.textContent).trim().slice(0, 20), c: r.top + r.height / 2}; }));
  if (items.length < 4) return fail(`${name} 1440: [data-filters] holds ${items.length} controls`);
  const cs = items.map((i) => i.c);
  if (Math.max(...cs) - Math.min(...cs) > 3) fail(`${name} 1440: filters and search are not on one line: ${JSON.stringify(items)}`);
  await page.close();
}
async function saveBar(ctx, w) {
  const page = await ctx.newPage(); await page.goto(dir + 'settings.html');
  const ids = await page.$$eval('[data-section]', (els) => [...new Set(els.map((e) => e.dataset.section))]);
  if (ids.includes('chains')) fail('settings: a Chains section still exists');
  let first = null;
  for (const id of ids) {
    await page.click(`[data-section="${id}"]`);
    const bar = await page.$('[data-savebar]');
    if (!bar) return fail('settings: no [data-savebar]');
    const pos = await bar.evaluate((e) => getComputedStyle(e).position);
    if (pos !== 'fixed') fail(`settings ${w}: the save bar is ${pos}, not fixed`);
    await page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight));
    const r = await bar.boundingBox();
    if (first && (Math.abs(r.x - first.x) > 1 || Math.abs(r.y - first.y) > 1 || Math.abs(r.width - first.width) > 1)) fail(`settings ${w}: the save bar moves on ${id}`);
    first = first || r;
    const last = await page.$$eval(`[data-panel="${id}"] :is(input, select, textarea, button)`, (els) => Math.max(...els.filter((e) => e.offsetParent !== null).map((e) => e.getBoundingClientRect().bottom)));
    if (last > r.y - 8) fail(`settings ${w}: on ${id} the save bar covers a control (control bottom ${last}, bar top ${r.y})`);
    if (w === 390) { await page.click('[data-back]'); }
  }
  const sched = await page.$eval('[data-panel="schedule"]', (e) => e.textContent);
  for (const label of ['Prompts at once', 'Branch name']) if (!sched.includes(label)) fail(`settings: Schedule has no "${label}"`);
  await page.close();
}
(async () => {
  const browser = await chromium.launch();
  const desk = await browser.newContext({viewport: {width: 1440, height: 900}});
  const phone = await browser.newContext({viewport: {width: 390, height: 844}});
  await runTabs(desk, 1440); await runTabs(phone, 390);
  await stepHeader(phone);
  await logsAlign(desk, 'logs'); await logsAlign(desk, 'logs-ask');
  await saveBar(desk, 1440); await saveBar(phone, 390);
  await browser.close();
  if (!process.exitCode) console.log('round 4 ok');
})();
