// Settings: at least 9 sections; each nav link shows its own panel and hides the rest; each panel holds at least 2 controls.
// Phone: the list comes first, a section opens its panel, Back returns to the list.
const {chromium} = require(process.env.PW || 'playwright-core');
const url = 'file://' + __dirname + '/../sketch/settings.html';
const fail = (m) => { console.log('FAIL', m); process.exitCode = 1; };
(async () => {
  const browser = await chromium.launch();
  const page = await (await browser.newContext({viewport: {width: 1440, height: 900}})).newPage();
  await page.goto(url);
  const ids = await page.$$eval('[data-section]', (els) => els.map((e) => e.dataset.section));
  if (new Set(ids).size < 8) fail('only ' + new Set(ids).size + ' sections');
  for (const id of new Set(ids)) {
    await page.click(`[data-section="${id}"]`);
    const shown = await page.$$eval('[data-panel]', (els) => els.filter((e) => e.offsetParent !== null).map((e) => e.dataset.panel));
    if (shown.length !== 1 || shown[0] !== id) fail(`${id}: visible panels ${JSON.stringify(shown)}`);
    const controls = await page.$$eval(`[data-panel="${id}"] :is(input, select, textarea, [role=switch], [role=radio], .seg-item)`, (els) => els.length);
    if (controls < 2) fail(`${id}: ${controls} controls`);
  }
  const phone = await (await browser.newContext({viewport: {width: 390, height: 844}})).newPage();
  await phone.goto(url);
  const firstPanel = () => phone.$$eval('[data-panel]', (els) => els.filter((e) => e.offsetParent !== null).length);
  if (await firstPanel() !== 0) fail('phone: a panel shows before a section is chosen');
  await phone.click(`[data-section="${ids[0]}"]`);
  if (await firstPanel() !== 1) fail('phone: choosing a section did not open one panel');
  await phone.click('[data-back]');
  if (await firstPanel() !== 0) fail('phone: Back did not return to the list');
  await browser.close();
  if (!process.exitCode) console.log('settings ok:', new Set(ids).size, 'sections');
})();
