// Round 5: Logs sources are System and Agent only; the list has a Session column that system rows leave empty.
const {chromium} = require(process.env.PW || 'playwright-core');
const dir = 'file://' + __dirname + '/../sketch/';
const fail = (m) => { console.log('FAIL', m); process.exitCode = 1; };
(async () => {
  const browser = await chromium.launch();
  const page = await (await browser.newContext({viewport: {width: 1440, height: 900}})).newPage();
  for (const name of ['logs', 'logs-ask', 'logs-sql']) {
    await page.goto(dir + name + '.html');
    const sources = await page.$$eval('[data-source]', (els) => els.map((e) => e.dataset.source + ':' + e.getAttribute('aria-pressed')));
    if (sources.join() !== 'system:true,agent:true') fail(`${name}: sources are ${JSON.stringify(sources)}, want system and agent, both on`);
    if (name === 'logs-sql') continue;
    const heads = await page.$$eval('[role=columnheader]', (els) => els.map((e) => e.textContent.trim().toLowerCase()));
    if (!heads.includes('session')) fail(`${name}: no Session column header (${heads.join(', ')})`);
    const cells = await page.$$eval('[data-row]', (rows) => rows.map((r) => { const c = r.querySelector('[data-col="session"]'); return c ? c.textContent.trim() : null; }));
    if (!cells.length || cells.includes(null)) fail(`${name}: ${cells.filter((c) => c === null).length} of ${cells.length} rows lack a session cell`);
    if (!cells.some((c) => /^[0-9a-f]{8}$/.test(c))) fail(`${name}: no row shows an 8-character session id`);
    if (!cells.some((c) => c === '—')) fail(`${name}: no system row shows — for its session`);
  }
  await browser.close();
  if (!process.exitCode) console.log('round 5 ok');
})();
