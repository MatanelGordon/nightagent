'use strict';

const {limit} = require('./e2e-time.cjs');

async function visibleText(locator) {
  try {
    return await locator.innerText({timeout: limit(1000)});
  } catch {
    return '(unavailable)';
  }
}

async function printPageState(page) {
  const main = (await visibleText(page.locator('main'))).slice(0, 2000);
  const noticeText = await visibleText(page.getByRole('region', {name: 'Notices', exact: true}));
  const notices = noticeText.trim() || '(none)';
  console.error('--- browser address\n' + page.url());
  console.error('--- visible main text (first 2000 characters)\n' + main);
  console.error('--- visible notices\n' + notices);
}

module.exports = {printPageState};
