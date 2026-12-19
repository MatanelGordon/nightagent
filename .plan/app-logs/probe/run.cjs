// Proof that SQLite and Monaco work under NightAgent's content security policy.
// It is an experiment to copy from, not part of the product.
//
//   NIGHTAGENT_PLAYWRIGHT=/path/to/playwright-core node run.cjs SQLJS MONACO
//
// SQLJS and MONACO are the unpacked npm packages sql.js 1.17.0 and monaco-editor
// 0.58.0 (addresses and checksums are in plan.md). Prints what it measured and
// leaves with code 1 if something that the specification relies on is not so.
const http = require('http'), fs = require('fs'), path = require('path');
const { chromium } = require(process.env.NIGHTAGENT_PLAYWRIGHT || 'playwright-core');

const [sqljs, monaco] = process.argv.slice(2);
if (!sqljs || !monaco) { console.error('usage: node run.cjs SQLJS MONACO'); process.exit(2); }

// The policy of server.go. Only the worker file may compile WebAssembly.
const policy = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; font-src 'self' data:; img-src 'self' data:; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'";
const workerPolicy = policy.replace("script-src 'self'", "script-src 'self' 'wasm-unsafe-eval'");
const types = { '.html': 'text/html', '.js': 'text/javascript', '.css': 'text/css', '.wasm': 'application/wasm' };
const page = '<!doctype html><meta charset=utf-8><title>probe</title><link rel=stylesheet href="/vs/editor/editor.main.css">' +
  '<div id=editor style="width:800px;height:200px"></div><script defer src="/vs/loader.js"></script><script defer src="/page.js"></script>';

function locate(url) {
  if (url.startsWith('/vs/')) return path.join(monaco, 'min', url);
  if (url.startsWith('/sql-wasm.')) return path.join(sqljs, 'dist', url);
  return path.join(__dirname, path.basename(url));
}

const failures = [];
function expect(what, ok, shown) {
  console.log((ok ? 'ok   ' : 'FAIL ') + what + (shown === undefined ? '' : ': ' + shown));
  if (!ok) failures.push(what);
}

(async () => {
  const sent = new Map();
  const server = http.createServer((req, res) => {
    const url = req.url.split('?')[0];
    const body = url === '/' ? Buffer.from(page) : fs.existsSync(locate(url)) ? fs.readFileSync(locate(url)) : null;
    if (!body) { sent.set(url, 'missing'); res.writeHead(404).end(); return; }
    sent.set(url, body.length);
    res.writeHead(200, {
      'Content-Type': types[path.extname(url) || '.html'], 'X-Content-Type-Options': 'nosniff',
      'Content-Security-Policy': url === '/sqlite-worker.js' ? workerPolicy : policy });
    res.end(body);
  });
  await new Promise(done => server.listen(0, '127.0.0.1', done));
  const browser = await chromium.launch();
  const tab = await browser.newPage();
  const messages = [];
  tab.on('console', m => messages.push(m.type() + ': ' + m.text().slice(0, 200)));
  tab.on('pageerror', e => messages.push('error: ' + String(e).slice(0, 200)));
  await tab.goto(`http://127.0.0.1:${server.address().port}/`);

  const db = await tab.evaluate(() => window.probeSQLite());
  for (const [what, ms] of Object.entries(db.times)) console.log('     ' + what.padEnd(46) + String(ms).padStart(6) + ' ms');
  expect('SQLite version', db.version === '3.54.1', db.version);
  expect('memory of SQLite below 300 MB', db.memory > 50e6 && db.memory < 300e6, Math.round(db.memory / 1e6) + ' MB');
  expect('every jump in the list below 100 ms', db.slowestJump < 100, db.slowestJump.toFixed(1) + ' ms');
  expect('delete is refused', db.refused.plain === 'only select, with and explain', db.refused.plain);
  expect('with … delete is refused', /readonly/.test(db.refused.with), db.refused.with);
  expect('a second statement is refused', db.refused.two === 'more than one statement', db.refused.two);
  expect('a pragma behind a comment is refused', db.refused.pragma === 'only select, with and explain', db.refused.pragma);
  expect('nor behind explain', [db.refused.explain, db.refused.explainPlain].every(x => x === 'only select, with and explain'), db.refused.explain);
  expect('nor through Show in list', /readonly/.test(db.refused.list), db.refused.list);
  expect('the guard is still on after all of them', db.refused.stillOn === 1);
  expect('Show in list finds the rows of a query', db.listed === db.errors && db.errors > 0, db.listed);
  expect('the pragma cannot be switched by a function', db.refused.function !== 'NOT refused', db.refused.function);
  expect('a filter changes nothing that queries see', db.rowsAfter === db.rows, db.rowsAfter);
  expect('a misspelled column names itself', /no such column: levl/.test(db.message), db.message);
  expect('an endless query is ended and the rows are back', db.refilled.rows === db.rows && db.refilled.same, db.refilled.ms + ' ms to fill again');
  expect('a query that waited behind it still runs', db.waited === db.rows, db.waited);
  expect('the page itself cannot compile WebAssembly', db.pageWasm === 'blocked', db.pageWasm);
  messages.length = 0; // That refusal is reported on the console too.

  const started = Date.now();
  await tab.evaluate(() => window.probeMonaco());
  console.log('     Monaco loaded and drawn'.padEnd(51) + String(Date.now() - started).padStart(6) + ' ms');
  await tab.waitForSelector('.squiggly-error');
  expect('SQL is coloured', await tab.locator('.view-line span span').count() > 3);
  await tab.click('.view-line');
  await tab.keyboard.press('End');
  await tab.keyboard.type(' lev');
  await tab.waitForSelector('.suggest-widget .monaco-list-row');
  expect('completion', (await tab.locator('.suggest-widget .monaco-list-row').allInnerTexts()).join().includes('level'));
  await tab.keyboard.press('Escape');
  await tab.hover('.view-line span span');
  await tab.waitForSelector('.monaco-hover .hover-contents');
  expect('hover', (await tab.locator('.monaco-hover').first().innerText()).includes('hint'));
  expect('no errors and nothing blocked', messages.length === 0, messages.join(' | ') || 'none');
  expect('no file missing', ![...sent.values()].includes('missing'));

  console.log('\nfiles:');
  for (const [url, size] of sent) console.log(String(size).padStart(10) + '  ' + url);
  await browser.close();
  server.close();
  if (failures.length) { console.error('\n' + failures.length + ' failed'); process.exit(1); }
})().catch(e => { console.error(e); process.exit(1); });
