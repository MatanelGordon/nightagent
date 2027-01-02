// Every sketch page at 1440 and 390 px: no script error, no sideways scroll. Exit 1 on any.
const {chromium} = require(process.env.PW || 'playwright-core');
const dir = __dirname + '/../sketch/';
const pages = ['tonight','runs','run','step','report','logs','logs-sql','logs-ask','prompts','schedules','schedule-edit','responses','settings','index'];
(async () => {
  const browser = await chromium.launch();
  let bad = 0;
  for (const [w, h] of [[1440, 900], [390, 844]]) {
    const ctx = await browser.newContext({viewport: {width: w, height: h}});
    for (const name of pages) {
      const page = await ctx.newPage();
      const errors = [];
      page.on('pageerror', e => errors.push(e.message));
      await page.goto('file://' + dir + name + '.html', {waitUntil: 'load'});
      await page.waitForTimeout(250);
      const wide = await page.evaluate(() => document.documentElement.scrollWidth - innerWidth);
      if (wide > 0 || errors.length) { bad++; console.log(w, name, wide > 0 ? 'SIDEWAYS +' + wide : '', errors[0] || ''); }
      await page.close();
    }
    await ctx.close();
  }
  await browser.close();
  console.log(bad ? bad + ' problems' : 'all pages ok at 1440 and 390');
  process.exit(bad ? 1 : 0);
})();
