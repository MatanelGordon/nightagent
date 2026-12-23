'use strict';

// Holds the QA browser open between the calls of browse.cjs, which starts it with "start" (docs/PR-QA.md).
// It launches Chrome, answers the app's login with the password that serve.sh made for this run, and
// appends to build/pr-qa/events.jsonl what every page reports: console errors, CSP violations, failed
// requests and requests to other hosts, which never get there. It ends when Chrome closes
// ("browse.cjs stop").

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
// A proxy that is not there: nothing listens on port 9, and only root could, so whatever goes to it fails.
const NO_PROXY = 'http://127.0.0.1:9';
// Requests that are part of the page itself and not of any host.
const BUILT_IN = /^(data|blob|about|chrome|chrome-error|devtools):/;
// Chrome logs these for every failed request, which the request events below already report.
const REQUEST_NOISE = /^Failed to load resource:/;
const CSP = /Content Security Policy/i;

let recorded = 0;

// isolated returns the flags that make every other host unreachable, not only recorded. Every request
// goes to a proxy that is not there, IP literals and WebSockets included, unless it is for a kept host.
// <-loopback> drops Chrome's own exceptions (loopback, and link-local such as a cloud's metadata
// service), so only the kept hosts are reached directly. As a second layer, the names of other hosts do
// not resolve, and WebRTC may not send UDP around the proxy.
function isolated(server) {
  const host = server?.url ? new URL(server.url).hostname : '';
  const kept = host && !LOCAL.includes(host) ? [...LOCAL, host] : LOCAL;
  return [
    '--proxy-server=' + NO_PROXY,
    '--proxy-bypass-list=' + ['<-loopback>', ...kept].join(';'),
    '--host-resolver-rules=MAP * ~NOTFOUND, ' + kept.map((name) => 'EXCLUDE ' + name).join(', '),
    '--force-webrtc-ip-handling-policy=disable_non_proxied_udp',
  ];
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

// watchSockets records WebSockets to other hosts, which the request events above do not see.
async function watchSockets(page, isOurs) {
  const session = await page.createCDPSession();
  session.on('Network.webSocketCreated', ({url}) => {
    // ws: and wss: stand for http: and https: when the address is compared with the app's.
    if (!isOurs(url.replace(/^ws/, 'http'))) record('outside', page, 'WebSocket ' + url);
  });
  await session.send('Network.enable');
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
  await watchSockets(page, isOurs);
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
  const args = ['--window-size=' + WIDTH + ',' + HEIGHT, '--lang=en-US', ...isolated(server)];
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
