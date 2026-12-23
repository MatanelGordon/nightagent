'use strict';

// Holds the QA browser open between the calls of browse.cjs, which starts it with "start" (docs/PR-QA.md).
// It launches Chrome, answers the app's login with the password that serve.sh made for this run, and
// appends to build/pr-qa/events.jsonl what every page reports: console errors, CSP violations, failed
// requests and requests to other hosts. It ends when Chrome closes ("browse.cjs stop").

const {appendFileSync, rmSync} = require('node:fs');
const {CHROME_CACHE, FILES, readJson, writeJson} = require('./state.cjs');

process.env.PUPPETEER_CACHE_DIR ??= CHROME_CACHE;
const puppeteer = require('puppeteer');

const WIDTH = 1440;
const HEIGHT = 900;
// A page that logs in a loop must not fill the disk.
const MAX_EVENTS = 5000;
// The hosts that stay reachable: this machine, and the app's own (a container's address in CI).
const LOCAL = ['127.0.0.1', 'localhost'];
// Requests that are part of the page itself and not of any host.
const BUILT_IN = /^(data|blob|about|chrome|chrome-error|devtools):/;
// Chrome logs these for every failed request, which the request events below already report.
const REQUEST_NOISE = /^Failed to load resource:/;
const CSP = /Content Security Policy/i;

let recorded = 0;

// offline makes every other host unreachable: its name does not resolve.
function offline(server) {
  const host = server?.url ? new URL(server.url).hostname : '';
  const kept = host && !LOCAL.includes(host) ? [...LOCAL, host] : LOCAL;
  return (
    '--host-resolver-rules=MAP * ~NOTFOUND, ' + kept.map((name) => 'EXCLUDE ' + name).join(', ')
  );
}

function record(kind, page, text) {
  if (recorded >= MAX_EVENTS) return;
  recorded++;
  const event = {time: new Date().toISOString(), kind, page: page.url(), text: String(text)};
  appendFileSync(FILES.events, JSON.stringify(event) + '\n');
}

// login answers the app's Basic login on this page, and only the app's: the pattern leaves every
// other request alone, and a challenge from anywhere else is cancelled.
async function login(page, server) {
  if (!server?.username) return;
  const origin = new URL(server.url).origin;
  const session = await page.createCDPSession();
  session.on('Fetch.requestPaused', ({requestId}) => {
    session.send('Fetch.continueRequest', {requestId}).catch(() => {});
  });
  session.on('Fetch.authRequired', ({requestId, request}) => {
    const ours = new URL(request.url).origin === origin;
    const authChallengeResponse = ours
      ? {response: 'ProvideCredentials', username: server.username, password: server.password}
      : {response: 'CancelAuth'};
    session.send('Fetch.continueWithAuth', {requestId, authChallengeResponse}).catch(() => {});
  });
  await session.send('Fetch.enable', {
    handleAuthRequests: true,
    patterns: [{urlPattern: origin + '/*'}],
  });
}

async function watch(page, server) {
  const origin = server?.url ? new URL(server.url).origin : null;
  const isOurs = (url) => BUILT_IN.test(url) || (origin !== null && url.startsWith(origin + '/'));
  page.on('console', (message) => {
    if (message.type() !== 'error' || REQUEST_NOISE.test(message.text())) return;
    record(CSP.test(message.text()) ? 'csp' : 'console', page, message.text());
  });
  page.on('pageerror', (error) => record('console', page, 'Uncaught ' + (error?.message || error)));
  page.on('request', (request) => {
    if (!isOurs(request.url())) record('outside', page, request.method() + ' ' + request.url());
  });
  page.on('requestfailed', (request) => {
    const reason = request.failure()?.errorText || 'failed';
    // An aborted request belongs to a page that moved on; other hosts are reported above.
    if (reason === 'net::ERR_ABORTED' || !isOurs(request.url())) return;
    record('request', page, reason + ' ' + request.method() + ' ' + request.url());
  });
  page.on('response', (response) => {
    if (response.status() < 400 || !isOurs(response.url())) return;
    record(
      'request',
      page,
      response.status() + ' ' + response.request().method() + ' ' + response.url(),
    );
  });
  await login(page, server);
}

async function main() {
  const server = readJson(FILES.server);
  const args = ['--window-size=' + WIDTH + ',' + HEIGHT, '--lang=en-US', offline(server)];
  // For containers that cannot give Chrome its own sandbox. GitHub's runners can (see pr-qa.yml).
  if (process.env.PR_QA_NO_SANDBOX === '1') args.push('--no-sandbox');
  const browser = await puppeteer.launch({headless: true, defaultViewport: null, args});
  const watched = new WeakSet();
  const follow = async (page) => {
    if (!page || watched.has(page)) return;
    watched.add(page);
    await watch(page, server);
  };
  browser.on('targetcreated', (target) => {
    if (target.type() !== 'page') return;
    target
      .page()
      .then(follow)
      .catch((error) => console.error('keeper: cannot watch a new page: ' + error.message));
  });
  for (const page of await browser.pages()) await follow(page);
  browser.on('disconnected', () => {
    rmSync(FILES.browser, {force: true});
    process.exit(0);
  });
  writeJson(FILES.browser, {endpoint: browser.wsEndpoint(), pid: process.pid});
  console.log('keeper: ' + (await browser.version()) + ' is ready');
}

main().catch((error) => {
  console.error('keeper: ' + (error?.stack || error));
  process.exit(1);
});
