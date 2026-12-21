'use strict';

const $ = (selector, root = document) => root.querySelector(selector);
const page = $('#page');
const icons = {
  tonight: '<path d="M20 15.5A8 8 0 0 1 8.5 4 8.2 8.2 0 1 0 20 15.5Z"/>',
  runs: '<path d="M4 7h16M6 7v13h12V7M4 4h16v3H4zM10 11h4"/>',
  prompts: '<path d="M5 4h10l4 4v12H5zM14 4v5h5M8 13h8M8 16h6"/>',
  responses: '<rect x="4" y="5" width="16" height="14" rx="2"/><path d="M8 10h8M8 14h5"/>',
  info: '<circle cx="12" cy="12" r="9"/><path d="M12 11v5.5M12 7.5v.1"/>',
  settings: '<path d="M4 7h16M4 12h16M4 17h16M8 5v4M15 10v4M10 15v4"/>',
  clock: '<circle cx="12" cy="12" r="9"/><path d="M12 7v5l3 2"/>',
  play: '<path d="m8 5 11 7-11 7z"/>',
  plus: '<path d="M12 5v14M5 12h14"/>'
};
function icon(name) { return '<svg class="icon" viewBox="0 0 24 24" aria-hidden="true">' + icons[name] + '</svg>'; }
for (const marker of document.querySelectorAll('[data-icon]')) marker.innerHTML = icon(marker.dataset.icon);

let state = {runs: [], next: '', timezone: ''};
let connection;
let activeRoute = '';
let shownRoute = null; // the hash whose view is in #page
let routeVersion = 0;
let editor = null;
let settingsData = null;
let scrollLog = true;
let settingsMessage = ''; // the result of the last save or connection test
let clockSkew = 0;
let noticeTimer;
let linkTarget = ''; // the view a clicked link leads to, which opens at the top
const scrollPositions = new Map();
const busy = new WeakSet(); // buttons whose request is still running
const POLL_MS = 1500;
const PROMPT_POLLS = 4; // the inbox is read from the share, so it is polled less often
const LOG_LIMIT = 350000;
const NOTICE_MS = 6000;
const READ_TIMEOUT_MS = 10000; // an unanswered read must not stop the polling
let settingsChanged = false;
let settingsTab = 'schedule'; // the open section stays open across saves and other views
const base = new URL('.', location.href);
const recentRuns = 20;
const maxPageSize = 200; // The API's limit for one list.
const olderRuns = new Map(); // Runs loaded on request, beyond the recent ones in state.
let olderCursor = '';

const esc = value => String(value ?? '').replace(/[&<>"']/g, ch => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[ch]));
const encode = encodeURIComponent;
const routeURL = path => new URL(path, base).href;
const fileStem = name => name.replace(/\.[^.]*$/, '');
const path = (...parts) => parts.map(encode).join('/');
const human = status => String(status || '').replaceAll('_', ' ').replace(/^./, ch => ch.toUpperCase());
const valid = date => date && !date.startsWith('0001-');
const reportPending = step => ['queued','generating'].includes(step?.report);
const terminal = status => ['done','failed','skipped','not_started','canceled'].includes(status);
const stepHref = (run, step) => '#step/' + path(run.id, step.name);
const documents = {
  report: {label: 'Report', open: 'Open report', url: (run, step) => routeURL('responses/' + path(run.id, fileStem(step.name) + '.html')), ready: step => step.report === 'ready'},
  page: {label: 'Page', open: 'Open page', url: (run, step) => routeURL('pages/' + path(run.id, fileStem(step.name) + '.html')), ready: step => step.page},
  raw: {label: 'Raw output', open: 'Raw output', url: (run, step) => routeURL('results/' + path(run.id, fileStem(step.name) + '.md')), ready: step => step.status === 'done' || step.report === 'ready'}
};
const documentHref = (kind, run, step) => '#' + kind + '/' + path(run.id, step.name);
const documentLinks = (run, step, kinds = Object.keys(documents)) => kinds.filter(kind => documents[kind].ready(step))
  .map(kind => link(documents[kind].open, documentHref(kind, run, step))).join('');
const runViews = ['run','step','night',...Object.keys(documents)]; // their route names a run
const nightHref = run => '#night/' + encode(run.id);
const now = () => Date.now() + clockSkew;
const pill = status => '<span class="pill ' + esc(status) + '"><i></i>' + esc(human(status)) + '</span>';
const button = (label, action, options = {}) => '<button type="button" class="btn ' + (options.primary ? 'primary' : options.danger ? 'danger' : '') + '" data-action="' + esc(action) + '"' + (options.key ? ' data-key="' + options.key + '"' : '') + (options.value !== undefined ? ' data-value="' + esc(options.value) + '"' : '') + (options.title ? ' aria-label="' + esc(options.title) + '"' : '') + '>' + (options.icon ? icon(options.icon) : '') + esc(label) + '</button>';
const link = (label, url, attributes = '') => '<a class="btn" href="' + esc(url) + '"' + attributes + '>' + esc(label) + '</a>';
const header = (title, description, actions = '') => '<header class="heading"><div><h1>' + esc(title) + '</h1>' + (description ? '<p>' + esc(description) + '</p>' : '') + '</div><div class="actions">' + actions + '</div></header>';
const empty = (title, description, actions = '') => '<section class="panel empty"><span class="empty-icon">' + icon('tonight') + '</span><h2>' + esc(title) + '</h2><p class="subtle">' + esc(description) + '</p><div class="actions">' + actions + '</div></section>';

function time(date, options = {}) {
  if (!valid(date)) return '—';
  return new Intl.DateTimeFormat(undefined, {timeZone: state.timezone || undefined, day:'numeric', month:'short', hour:'2-digit', minute:'2-digit', ...options}).format(new Date(date));
}
function duration(ms) {
  const seconds = Math.max(0, Math.floor(ms / 1000));
  if (seconds < 60) return seconds + 's';
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return minutes + 'm ' + (seconds % 60) + 's';
  return Math.floor(minutes / 60) + 'h ' + (minutes % 60) + 'm';
}
function getRoute() {
  try { return location.hash.slice(1).split('/').map(decodeURIComponent); }
  catch { return ['tonight']; }
}
function decoded(url) { try { return decodeURIComponent(url); } catch { return url; } }
function notify(message = '', failed = false) {
  const panel = $('#notice');
  clearTimeout(noticeTimer);
  panel.hidden = !message;
  panel.classList.toggle('failed', failed);
  $('span', panel).textContent = message;
  if (message && !failed) noticeTimer = setTimeout(notify, NOTICE_MS);
}
async function request(endpoint, method = 'GET', body, headers = {}) {
  const response = await fetch(routeURL('api/' + endpoint), {
    method, ...(method === 'GET' ? {signal: AbortSignal.timeout?.(READ_TIMEOUT_MS)} : {headers: {'Content-Type':'application/json', ...headers}, body: JSON.stringify(body ?? {})})
  });
  const skew = Date.parse(response.headers.get('Date')) - Date.now();
  clockSkew = Math.abs(skew) > 2000 ? skew : 0;
  const result = await response.json();
  if (!response.ok) throw Object.assign(new Error(result.error || 'Request failed'), {status: response.status, code: result.code, fields: result.fields});
  return {result, tag: response.headers.get('ETag')?.replace(/^W\//, '')};
}
async function api(...options) { return (await request(...options)).result; }
async function refresh(draw = true) {
  try {
    const latest = await api('status?limit=' + recentRuns);
    await refreshOlderRuns(latest.runs);
    const [view, id] = getRoute();
    if (runViews.includes(view) && !latest.runs.some(run => run.id === id)) await loadRun(id);
    state = latest; // Last, so an open run that is not in it any more never disappears.
    $('#zone').textContent = state.timezone;
    $('#service-status').textContent = state.healthy ? 'Service online' : 'State unavailable';
    $('.service').classList.toggle('offline', !state.healthy);
    if (draw && !page.inert) renderLive(); // While a view opens, route() draws it.
  } catch (error) {
    $('#service-status').textContent = 'Service disconnected';
    $('.service').classList.add('offline');
    if (!page.hasChildNodes()) notify(error.message, true);
  }
}
const allRuns = () => [...state.runs, ...[...olderRuns.values()].filter(run => !state.runs.some(recent => recent.id === run.id))].sort((a, b) => new Date(b.started) - new Date(a.started));
const findRun = id => allRuns().find(run => run.id === id);
// A waiting inbox snapshot is newer than the run it waits for, so take the oldest.
const activeRun = () => state.runs.filter(run => !valid(run.finished)).pop();
async function loadRun(id) {
  if (!id) return; // That address is the list.
  try { olderRuns.set(id, await api('runs/' + encode(id))); }
  catch (error) {
    if (error.status !== 404) throw error;
    olderRuns.delete(id);
  }
}
// Keeps runs on the page when newer ones push them out of the status response.
async function refreshOlderRuns(recent) {
  if (!olderRuns.size) return;
  for (const run of recent) olderRuns.set(run.id, run);
  const isChanging = run => !valid(run.finished) || run.steps.some(reportPending);
  if (![...olderRuns.values()].some(run => isChanging(run) && !recent.some(({id}) => id === run.id))) return;
  const {items} = await api('runs?limit=' + maxPageSize);
  for (const run of items) if (olderRuns.has(run.id)) olderRuns.set(run.id, run);
}
async function loadOlderRuns() {
  const version = routeVersion;
  const result = await api('runs?limit=50' + (olderCursor ? '&cursor=' + olderCursor : ''));
  for (const run of result.items) olderRuns.set(run.id, run);
  olderCursor = result.next_cursor;
  if (version === routeVersion) renderLive();
}
const olderRunsButton = () => state.runs.length >= recentRuns && olderCursor !== null ? button('Load older runs', 'older-runs') : '';
function groups(items) {
  const result = new Map();
  for (const item of items) {
    const chain = item.ignored ? 'ignored' : item.chain || 'default';
    if (!result.has(chain)) result.set(chain, []);
    result.get(chain).push(item);
  }
  return result;
}
function lanes(items, render) {
  return '<div class="lane-grid">' + [...groups(items)].map(([chain, steps]) =>
    '<section class="lane" data-key="lane-' + esc(chain) + '"><div class="lane-title"><strong>' + (chain === 'ignored' ? 'Ignored files' : 'Chain ' + esc(chain)) +
    '</strong><small>' + steps.length + (steps.length === 1 ? ' step' : ' steps') + '</small></div>' +
    steps.map(render).join('') + '</section>').join('') + '</div>';
}
function waitTime(step) {
  let total = 0;
  for (let i = 0; i < step.events.length; i++) {
    if (step.events[i].status === 'waiting_for_budget') {
      const end = step.events[i + 1]?.at;
      total += (end ? +new Date(end) : now()) - +new Date(step.events[i].at);
    }
  }
  return total;
}
function stepCard(run, step) {
  const next = valid(step.next) ? ' · next in ' + duration(+new Date(step.next) - now()) : '';
  const elapsed = valid(step.started) ? duration((valid(step.finished) ? +new Date(step.finished) : now()) - +new Date(step.started)) : '';
  return '<a class="card" href="' + esc(stepHref(run, step)) + '"><h3>' + esc(step.slug) + '</h3><div class="mono">' + esc(step.name) +
    '</div><div class="row">' + pill(step.status) + '<small>' + esc(elapsed) + '</small></div><div class="row"><small>' +
    step.attempts + (step.attempts === 1 ? ' attempt' : ' attempts') + esc(next) + '</small></div></a>';
}
const pauseButton = run => button(run.paused ? 'Resume run' : 'Pause run', run.paused ? 'resume' : 'pause', {key:'pause'});
function tonight() {
  const run = activeRun() || state.runs[0];
  const live = run && !valid(run.finished);
  const actions = live ? pauseButton(run) :
    button('Run now', 'start', {primary:true,icon:'play'});
  const next = valid(state.next) ? 'Next inbox run in ' + duration(+new Date(state.next) - now()) : 'No scheduled inbox runs';
  const {start, stop_after: stop} = state.schedule || {};
  const hours = start && valid(state.next) ? ' · ' + start + (stop ? '–' + stop : '') + ' local' : '';
  const schedule = '<div class="schedule">' + icon('clock') + '<strong>' + esc(next) + '</strong><span>' + esc((valid(state.next) ? time(state.next) : state.timezone) + hours) + '</span></div>' + recurringStrip(state.recurring);
  if (!run) return header('Tonight', 'Monitor the overnight queue and active chains.', actions) + schedule +
    empty('Ready for the first run', 'Add prompts to the shared inbox. They’ll appear here as soon as the run starts.', link('Open prompts', '#prompts'));
  const stats = [
    ['Complete', run.steps.filter(s => s.status === 'done').length],
    ['Working', run.steps.filter(s => s.status === 'running').length],
    ['Budget waits', run.steps.reduce((n, s) => n + s.waits, 0)],
    ['Needs attention', run.steps.filter(s => ['failed','canceled','not_started'].includes(s.status)).length]
  ];
  return header('Tonight', live ? (run.paused ? 'Run paused' : 'Run in progress') : 'Latest run complete', actions) + schedule +
    '<div class="stats">' + stats.map(([label,n]) => '<div class="stat"><small>' + label + '</small><strong>' + n + '</strong></div>').join('') +
    '</div><div class="section-title"><h2>Chains</h2>' + originLink(run) + '<a class="mono" href="#run/' + encode(run.id) + '">' + esc(run.id) + '</a></div>' +
    lanes(run.steps, step => stepCard(run, step));
}
function runsList() {
  return header('Runs', 'Review previous nights and reopen a run for details.') +
    (state.runs.length ? allRuns().map(run => {
      const done = run.steps.filter(s => s.status === 'done').length;
      const failed = run.steps.filter(s => s.status === 'failed').length;
      const skipped = run.steps.filter(s => ['skipped','not_started','canceled'].includes(s.status)).length;
      return '<article class="list-row" data-key="' + esc(run.id) + '"><div class="row"><div><h3><a href="#run/' + encode(run.id) + '">' + esc(run.id) +
        '</a></h3><small>' + done + ' complete · ' + failed + ' failed · ' + skipped + ' skipped or stopped · ' +
        duration(run.steps.reduce((n, s) => n + waitTime(s), 0)) + ' budget wait</small> ' + originLink(run) + '</div>' +
        link('Night overview', nightHref(run)) + '</div></article>';
    }).join('') + olderRunsButton() : empty('No runs yet', 'Scheduled and manual runs will appear here.', link('Back to Tonight', '#tonight')));
}
function runDetail(run) {
  if (!run) return empty('Run unavailable', 'This run could not be found.', link('View runs', '#runs'));
  const actions = link('Night overview', nightHref(run)) + (!valid(run.finished) ? pauseButton(run) : '');
  return header(run.id, time(run.started) + (valid(run.finished) ? ' · Finished ' + time(run.finished) : ' · In progress'),actions) + originLink(run) +
    lanes(run.steps, step => stepCard(run, step));
}
function responses() {
  return header('Responses', 'Open morning reports and raw output.') +
    (state.runs.length ? allRuns().map(run => '<section class="panel" data-key="' + esc(run.id) + '"><div class="section-title"><h2>' + esc(run.id) +
      '</h2>' + originLink(run) + link('Night overview', nightHref(run)) + '</div>' +
      run.steps.map(step => '<article class="list-row"><div class="row"><div><h3><a href="' + esc(stepHref(run,step)) + '">' +
      esc(step.slug) + '</a></h3><small class="mono">' + esc(step.name) + '</small></div><div class="actions">' +
      pill(step.report || step.status) + documentLinks(run, step) + '</div></div></article>').join('') + '</section>').join('') + olderRunsButton() : empty('No responses yet', 'A report is queued when a prompt finishes.'));
}
function detailInfo(run, step, rerun = false) {
  const actions = terminal(step.status) ?
    button('Retry step', 'retry') + button('Rerun chain from here', 'rerun', {primary:rerun}) + (step.attempts ? button('Regenerate report', 'report') : '') :
    button('Cancel step', 'cancel', {danger:true});
  return header(step.slug, step.name, actions) +
    '<div class="actions">' + link('Back to run', '#run/' + encode(run.id)) + pill(step.status) + originLink(run) +
    documentLinks(run, step) + '</div>';
}
function detailFacts(run, step) {
  return '<h2>Run details</h2><dl class="meta">' + [
    ['Chain', step.chain], ['Harness', step.harness || '—'], ['Session', step.session || '—'], ['Attempts', step.attempts], ['Budget waits', step.waits],
    ['Started', time(step.started)], ['Finished', time(step.finished)], ['Branch', step.branch || '—']
  ].map(([label,value]) => '<dt>' + label + '</dt><dd>' + esc(value) + '</dd>').join('') +
    '</dl><hr><h2>Timeline</h2><ol class="events">' + step.events.map(event =>
      '<li><strong>' + esc(human(event.status)) + '</strong> · ' + esc(time(event.at)) +
      (event.note ? '<span class="event-note">' + esc(event.note) + '</span>' : '') + '</li>').join('') + '</ol>';
}
// Shows a report, an HTML page from Claude, raw output or a night overview without leaving the app.
function viewer(kind, run, step) {
  const steps = kind === 'night' ? [] : run.steps.filter(documents[kind].ready);
  const index = steps.indexOf(step);
  const url = kind === 'night' ? routeURL('responses/' + path(run.id) + '/') : documents[kind].url(run, step);
  const title = kind === 'night' ? 'Night overview' : step.slug;
  const neighbor = (label, other) => other ? link(label, documentHref(kind, run, other), ' data-key="' + label + '" title="' + esc(other.slug) + '"') : '';
  const tabs = kind === 'night' ? '' : '<nav class="tabs" aria-label="Views of this step">' + Object.keys(documents).filter(name => documents[name].ready(step)).map(name =>
    '<a data-key="tab-' + name + '" href="' + esc(documentHref(name, run, step)) + '"' + (name === kind ? ' aria-current="page"' : '') + '>' + documents[name].label + '</a>').join('') + '</nav>';
  return '<div class="viewer"><header class="viewer-bar"><div class="viewer-title"><h1>' + esc(title) + '</h1><small>' + esc(run.id) + '</small></div>' + tabs +
    '<div class="actions">' + neighbor('Previous', steps[index - 1]) + neighbor('Next', steps[index + 1]) +
    (step ? link('Step details', stepHref(run, step)) : '') + link('Night overview', nightHref(run), kind === 'night' ? ' hidden' : '') +
    link('Open in new tab', url, ' target="_blank" rel="noopener"') + '</div></header>' +
    '<iframe class="document" title="' + esc(title) + '" src="' + esc(url) + '" data-version="' + esc(documentVersion(kind, run, step)) + '"></iframe></div>';
}
// Changes when the document behind a viewer was written again.
const documentVersion = (kind, run, step) => kind === 'night' ? run.steps.map(item => [item.status, item.report === 'ready', item.page, item.attempts, item.waits].join()).join(' ') :
  kind === 'report' ? step.report_at : [step.finished, step.attempts].join(' ');
// Links inside a report lead to other views of the app, or to a tab of their own.
function adoptLinks(frame) {
  let links;
  try { links = frame.contentDocument?.links ?? []; } catch { return; } // Claude's own page is another origin
  for (const anchor of links) {
    const target = new URL(anchor.href);
    const [, folder, id, file] = /^(responses|pages|results)\/([^/]+)\/([^/]+)\.(?:html|md)$/.exec(target.href.startsWith(base.href) ? decoded(target.href.slice(base.href.length)) : '') || [];
    const run = folder && findRun(id);
    const step = run?.steps.find(item => fileStem(item.name) === file);
    const kind = {responses:'report', pages:'page', results:'raw'}[folder];
    if (step) anchor.href = routeURL(documentHref(kind, run, step));
    const leaves = target.origin !== base.origin;
    anchor.target = leaves ? '_blank' : '_top';
    if (leaves) anchor.rel = 'noopener';
    else anchor.addEventListener('click', event => openAtTop(event, anchor));
  }
}
const liveViews = {
  tonight, runs: runsList, responses,
  run: id => runDetail(findRun(id))
};
for (const kind of ['night', ...Object.keys(documents)]) liveViews[kind] = (id, name) => {
  const run = findRun(id);
  const step = run?.steps.find(item => item.name === name);
  if (run && (kind === 'night' || step && documents[kind].ready(step))) return viewer(kind, run, step);
  return empty(reportPending(step) ? 'The report is being written' : 'Nothing to show here',
    'This view opens by itself as soon as it is ready.', link('Back to Responses', '#responses'));
};
function renderLive() {
  const [name, ...rest] = getRoute();
  const view = name || 'tonight';
  if (view === 'step') renderStep(...rest);
  else if (liveViews[view]) render(liveViews[view](...rest));
}
function renderStep(id, name, intent) {
  const run = findRun(id);
  const step = run?.steps.find(item => item.name === name);
  if (!step) { render(empty('Step unavailable', 'This step could not be found.', link('View runs', '#runs'))); return; }
  const fill = () => {
    patch($('#detail-header'), detailInfo(run, step, intent === 'rerun'));
    patch($('#detail-facts'), detailFacts(run,step));
  };
  if (shownRoute === location.hash && $('#detail-header')) fill();
  else {
    shownRoute = null;
    render('<div id="detail-header"></div><div class="details-grid" style="margin-top:14px"><section class="panel"><div class="section-title"><h2>Live log</h2>' +
      button('Pause scrolling','scroll') + '</div><pre class="log" id="log" tabindex="0" aria-label="Harness log"></pre></section><section class="panel" id="detail-facts"></section></div>', fill);
    openLog(id, name);
  }
}

// Puts a view in #page. The same view is updated in place; a new one replaces it, is completed by fill,
// and gets its scroll position.
function render(html, fill) {
  if (shownRoute === location.hash) {
    const version = $('iframe.document')?.dataset.version;
    patch(page, html);
    frameViewer();
    const frame = $('iframe.document');
    if (version && frame && frame.dataset.version !== version) reloadFrame(frame);
    return;
  }
  if (connection) { connection.close(); connection = null; }
  shownRoute = location.hash;
  page.dataset.view = activeRoute;
  page.innerHTML = html;
  lastRendered.set(page, html);
  fill?.();
  frameViewer();
  page.classList.remove('enter');
  void page.offsetWidth; // restarts the animation
  page.classList.add('enter');
  if (linkTarget === shownRoute) scrollPositions.delete(shownRoute); // at the top already, no scroll event would say so
  scrollTo(0, scrollPositions.get(shownRoute) || 0);
  linkTarget = '';
}
// A reload keeps the scroll position, but a page of another origin (one Claude wrote, or a browser error) refuses it.
function reloadFrame(frame) {
  try { frame.contentWindow.location.reload(); } catch { frame.replaceWith(frame.cloneNode()); }
}
function frameViewer() { document.body.classList.toggle('viewing', !!$('.viewer')); }
// Updates element to match html and keeps every node that stays, so a live update does not
// drop focus, hover, a text selection or a loaded document.
const lastRendered = new WeakMap();
function patch(element, html) {
  if (lastRendered.get(element) === html) return;
  lastRendered.set(element, html);
  const next = document.createElement('template');
  next.innerHTML = html;
  const focused = document.activeElement;
  patchChildren(element, next.content);
  restoreFocus(focused);
}
// Moving or disabling an element drops its focus. A keyboard user should stay where they were.
function restoreFocus(element) {
  if (element?.isConnected && document.activeElement === document.body) element.focus({preventScroll: true});
}
function nodeKey(node) {
  if (node?.nodeType !== Node.ELEMENT_NODE) return '';
  return node.id || node.dataset.key || (node.dataset.action ? node.dataset.action + (node.dataset.value || '') : '') || node.getAttribute('src') || node.getAttribute('href') || '';
}
function patchChildren(from, to) {
  const wanted = [...to.childNodes];
  const keys = new Set(wanted.map(nodeKey));
  for (const node of [...from.childNodes]) if (nodeKey(node) && !keys.has(nodeKey(node))) node.remove();
  wanted.forEach((node, index) => {
    const key = nodeKey(node);
    let current = from.childNodes[index];
    if (current && nodeKey(current) !== key) {
      const moved = key && [...from.childNodes].slice(index + 1).find(item => nodeKey(item) === key);
      current = from.insertBefore(moved || node, current);
    }
    if (!current) from.append(node);
    else if (current === node) return;
    else if (current.nodeName !== node.nodeName) current.replaceWith(node);
    else if (node.nodeType === Node.ELEMENT_NODE) { patchAttributes(current, node); patchChildren(current, node); }
    else if (current.nodeValue !== node.nodeValue) current.nodeValue = node.nodeValue;
  });
  while (from.childNodes.length > wanted.length) from.lastChild.remove();
}
function patchAttributes(current, next) {
  const held = name => name === 'disabled' && busy.has(current);
  for (const {name} of [...current.attributes]) if (!next.hasAttribute(name) && !held(name)) current.removeAttribute(name);
  for (const {name, value} of next.attributes) if (current.getAttribute(name) !== value) current.setAttribute(name, value);
}

function setScrolling(on) {
  scrollLog = on;
  const toggle = $('[data-action=scroll]');
  if (toggle) toggle.textContent = on ? 'Pause scrolling' : 'Resume scrolling';
}
function openLog(id, name) {
  setScrolling(true);
  const log = $('#log');
  let size = 0;
  connection = new EventSource(routeURL('api/log/' + path(id,name) + '/stream?tail=' + LOG_LIMIT));
  connection.onmessage = event => {
    const text = JSON.parse(event.data);
    log.append(text);
    size += text.length;
    while (size > LOG_LIMIT && log.childNodes.length > 1) { size -= log.firstChild.length; log.firstChild.remove(); }
    if (scrollLog) log.scrollTop = log.scrollHeight;
  };
  // Reading back pauses the log; returning to the end follows it again.
  let lastLogTop = 0;
  log.addEventListener('wheel', event => { if (event.deltaY < 0 && log.scrollHeight > log.clientHeight) setScrolling(false); }, {passive: true});
  log.addEventListener('scroll', () => {
    const atEnd = log.scrollHeight - log.scrollTop - log.clientHeight < 24;
    if (!atEnd) setScrolling(false);
    else if (!scrollLog && log.scrollTop > lastLogTop) setScrolling(true);
    lastLogTop = log.scrollTop;
  }, {passive: true});
}

function promptList(prompts) {
  return prompts.length ? lanes(prompts, item => {
    const peers = prompts.filter(p => p.chain === item.chain && !p.ignored);
    const index = peers.indexOf(item);
    return '<article class="card" data-key="' + esc(item.name) + '"><h3>' + esc(item.slug) + '</h3><div class="mono">' + esc(item.name) +
      '</div>' + (item.issue ? '<p class="error-text">' + esc(item.issue) + '</p>' : '') +
      '<div class="actions" style="margin-top:10px">' + button('Edit','edit',{value:item.name}) +
      (index > 0 ? button('↑','swap',{key:'up',value:JSON.stringify([item.name,peers[index-1].name]),title:'Move ' + item.name + ' up'}) : '') +
      (index >= 0 && index < peers.length - 1 ? button('↓','swap',{key:'down',value:JSON.stringify([item.name,peers[index+1].name]),title:'Move ' + item.name + ' down'}) : '') +
      '</div></article>';
  }) : empty('Inbox is empty', 'Create a prompt or drop a Markdown file into the shared inbox.');
}
async function promptsView(version) {
  const prompts = await api('prompts');
  if (version !== routeVersion) return;
  const fill = () => patch($('#prompt-list'), promptList(prompts));
  if (shownRoute !== location.hash) {
    render(header('Prompts', 'Edit the shared inbox and preview chain order. Each prompt here runs once.', link('Recurring prompts','#schedules') + button('New prompt','new',{primary:true,icon:'plus'})) +
      '<div id="prompt-editor"></div><div id="prompt-list"></div>', () => { if (editor) renderEditor(); fill(); });
  } else fill();
}
const hasDraft = () => !!editor && (editor.name !== editor.saved.name || editor.content !== editor.saved.content);
const mayDiscard = () => !hasDraft() || confirm('Discard your unsaved changes to ' + (editor.name || 'the new prompt') + '?');
function closeEditor() { editor = null; renderEditor(); }
function renderEditor() {
  const element = $('#prompt-editor');
  if (!element) return;
  element.innerHTML = editor ? '<section class="panel"><h2>' + (editor.original ? 'Edit prompt' : 'Create prompt') +
    '</h2><form id="prompt-form"><div class="field"><label for="prompt-name">Filename</label><input class="mono" id="prompt-name" required value="' +
    esc(editor.name) + '"><small id="filename-hint">Filename determines the step number and chain.</small></div><div class="editor-grid"><div class="field"><label for="prompt-content">Markdown</label>' +
    '<textarea class="editor mono" id="prompt-content" required>' + esc(editor.content) + '</textarea></div><div><h3>Preview</h3><div class="preview" id="preview"></div></div></div><div class="actions">' +
    '<button class="btn primary" type="submit">Save prompt</button>' + button('Close','close-editor') +
    (editor.original ? button('Delete prompt','delete',{danger:true,value:editor.original}) : '') + '</div></form></section>' : '';
  if (editor) { preview(); updateFilenameHint(); }
}
function updateFilenameHint() {
  const hint = $('#filename-hint');
  const name = $('#prompt-name')?.value;
  if (!hint || !name) return;
  try {
    const pattern = new RegExp(state.pattern);
    const match = pattern.exec(name);
    hint.textContent = match ? 'Chain ' + (match[2] || 'default') + ' · step ' + match[1] : 'This filename will be ignored with the current pattern.';
  } catch { hint.textContent = 'Filename validation runs on the server.'; }
}
function preview() {
  const input = $('#prompt-content');
  if (input) $('#preview').innerHTML = renderMarkdown(input.value);
}
function renderMarkdown(text) {
  const format = line => esc(line).replace(/\*\*([^*]+)\*\*/g,'<strong>$1</strong>').replace(/`([^`]+)`/g,'<code>$1</code>');
  let fenced = false;
  const lines = text.replace(/^---\r?\n[\s\S]*?\r?\n---(?:\r?\n|$)/, '').split(/\r?\n/);
  return lines.map(line => {
    if (line.startsWith('```')) { fenced = !fenced; return fenced ? '<pre>' : '</pre>'; }
    if (fenced) return esc(line) + '\n';
    const heading = /^(#{1,6})\s+(.*)/.exec(line);
    if (heading) return '<strong>' + format(heading[2]) + '</strong><br>';
    if (/^[-*]\s+/.test(line)) return '• ' + format(line.slice(2)) + '<br>';
    return format(line) + '<br>';
  }).join('');
}
// Reads a JSON array, words with quotes around spaces, or a list as YAML writes it.
function parseWords(text, name) {
  text = text.trim();
  let word = /(?:[^\s"']|"[^"]*"|'[^']*')+/g;
  if (text.startsWith('[')) {
    try { return JSON.parse(text); } catch { /* not JSON */ }
    if (!text.endsWith(']')) throw new Error(name + ': type the words without brackets.');
    text = text.slice(1,-1);
    word = /(?:[^\s,"']|"[^"]*"|'[^']*')+/g;
  }
  if (/\\["'\s]/.test(text)) throw new Error(name + ': a backslash does not escape here. Use the other kind of quote, or a JSON array.');
  const quoted = /"([^"]*)"|'([^']*)'/g;
  if (/["']/.test(text.replace(quoted,''))) throw new Error(name + ' has an unclosed quote.');
  return (text.match(word) || []).map(item => item.replace(quoted,(_, double, single) => double ?? single));
}
// Shows words the way parseWords reads them, or as JSON when that would lose something.
function formatWords(words) {
  const text = words.map(word => /^[^\s"'\\]+$/.test(word) ? word : '"' + word + '"').join(' ');
  try {
    if (!/[\r\n]/.test(text) && JSON.stringify(parseWords(text,'')) === JSON.stringify(words)) return text;
  } catch { /* needs JSON */ }
  return JSON.stringify(words);
}
function presetButtons(presets) {
  return '<div class="field"><strong id="preset-label">Fill in a harness</strong><div class="actions" role="group" aria-labelledby="preset-label">' +
    presets.map(preset => button(preset.name,'preset',{value:preset.name})).join('') +
    '</div><small id="preset-note" role="status">Fills the command fields below. Nothing changes until you save.</small></div>';
}
function applyPreset(name) {
  const preset = settingsData.harness_presets.find(item => item.name === name);
  const values = {command:preset.command,resume_command:preset.resume_command,resume_args:preset.resume_args,extra_args:[],model:''};
  const fields = Object.keys(values).map(key => [key,$('#setting-harness-' + key)]);
  const locked = fields.filter(([,input]) => input.dataset.environment).map(([key]) => settingsData.environment['harness.' + key]);
  if (locked.length) {
    $('#preset-note').textContent = 'Set by the environment: ' + locked.join(', ') + '. Remove it there to switch harness here.';
    return;
  }
  // Keep a full path to the same program: the service may not find it by name.
  const saved = settingsData.values.harness;
  const programs = [saved.command[0],(saved.resume_command || [])[0]];
  try { programs.unshift(parseWords($('#setting-harness-command').value,'')[0]); } catch { /* the field is being replaced */ }
  const installed = programs.find(program => String(program).split('/').pop() === preset.command[0]);
  if (installed) {
    for (const key of ['command','resume_command']) if (values[key].length) values[key] = [installed,...values[key].slice(1)];
  }
  for (const [key,input] of fields) input.value = Array.isArray(values[key]) ? formatWords(values[key]) : values[key];
  settingsChanged = true;
  $('#settings-result').textContent = '';
  $('#preset-note').textContent = name + ' is filled in, and the extra args and model are cleared. ' +
    (preset.unattended ? 'Without ' + preset.unattended + ' in Extra args it usually cannot change files, because nobody is there to approve. ' : 'It does not ask for permission. ') +
    'Save settings, then press Test harness.';
}
// A test can end after a save or after another view, so the message outlives the element that shows it.
function showSettingsMessage(text) {
  settingsMessage = text;
  const output = $('#settings-result');
  if (output) output.textContent = text;
}
async function settingsView(version) {
  settingsData = await api('settings');
  if (version !== routeVersion) return;
  settingsChanged = false;
  const settings = settingsData;
  shownRoute = null; // saved values replace what is in the form
  render(header('Settings', 'Configure this NightAgent service.') +
    '<section class="panel"><div class="actions">' + button('Test harness','test',{value:'harness'}) + button('Test vLLM connection','test',{value:'vllm'}) +
    '</div><p id="settings-result" class="settings-result" role="status">' + esc(settingsMessage) + '</p>' +
    (settings.restart_required ? '<p id="restart-note" class="settings-result">Restart NightAgent to apply listener or path changes.</p>' : '') + '</section>' +
    '<form id="settings-form" novalidate><div class="tabs settings-tabs" role="tablist" aria-label="Settings">' +
    Object.entries(settingTabs).map(([section,title]) => '<button type="button" role="tab" id="tab-' + section + '" data-tab="' + section + '" aria-controls="panel-' + section + '">' + esc(title) + '</button>').join('') + '</div>' +
    Object.keys(settingTabs).map(section => '<section class="panel" role="tabpanel" id="panel-' + section + '" aria-labelledby="tab-' + section + '">' + (section === 'harness' ? presetButtons(settings.harness_presets) : '') +
      '<div class="settings-grid">' + Object.keys(settingHelp[section]).map(name => settingField(section, name)).join('') + '</div></section>').join('') +
    '<div class="actions"><button class="btn primary" type="submit">Save settings</button><small>Saves the changes in all tabs.</small></div></form>', () => showTab(settingsTab));
}
const hostOnly = ['recurring.scripts_enabled'];
function settingField(section, name) {
  const key = section + '.' + name;
  const value = settingsData.values[section][name] ?? []; // only a list that is empty in the file comes as null
  const origin = settingsData.environment[key];
  const locked = origin || hostOnly.includes(key);
  const id = 'setting-' + section + '-' + name;
  const type = Array.isArray(value) ? 'list' : typeof value;
  const shown = type !== 'list' ? value : section === 'harness' ? formatWords(value) : JSON.stringify(value);
  const kind = ['report.token','server.password'].includes(key) ? 'password' : type === 'number' ? 'number' : 'text';
  return '<div class="field' + (type === 'list' || name.endsWith('pattern') ? ' wide' : '') + '"><div class="field-label"><label for="' + id + '">' + esc(human(name)) + '</label>' +
    '<span class="help"><button type="button" class="info" aria-label="About ' + esc(human(name)) + '" aria-describedby="' + id + '-help">' + icon('info') + '</button>' +
    '<span class="tip" role="tooltip" id="' + id + '-help">' + esc(settingHelp[section][name]) + '</span></span></div>' +
    '<input id="' + id + '" aria-describedby="' + id + '-help" data-key="' + esc(key) + '" data-type="' + type + '"' + (locked ? ' data-environment="true"' : '') +
    (type === 'boolean' ? ' type="checkbox"' + (value ? ' checked' : '') + (locked ? ' disabled' : '') :
      ' type="' + kind + '"' + (type === 'number' ? ' step="any"' : '') + ' class="mono" value="' + esc(shown) + '"' + (locked ? ' readonly' : '')) + '>' +
    (origin ? '<small class="mono">Environment · ' + esc(origin) + '</small>' : '') + '</div>';
}
function showTab(section) {
  settingsTab = section;
  for (const tab of page.querySelectorAll('[role=tab]')) {
    const open = tab.dataset.tab === section;
    tab.setAttribute('aria-selected', open);
    tab.tabIndex = open ? 0 : -1;
    $('#' + tab.getAttribute('aria-controls')).hidden = !open;
  }
}
function readSetting(input, name, isCommand) {
  if (input.dataset.type === 'boolean') return input.checked;
  if (input.dataset.type === 'number' && input.value === '') throw new Error(name + ' requires a number.');
  if (input.dataset.type === 'number') return Number(input.value);
  if (input.dataset.type !== 'list') return input.value;
  let items;
  try { items = isCommand ? parseWords(input.value,name) : JSON.parse(input.value); }
  catch (error) { throw isCommand ? error : new Error(name + ' requires a JSON array.'); }
  if (!Array.isArray(items)) throw new Error(name + ' requires a JSON array.');
  return items;
}
// A mistake can be in a tab that is not open.
function showMistake(input) {
  if (!input) return;
  showTab(input.dataset.key.split('.')[0]);
  input.focus();
}
// Every error of the service about a setting names it, such as "server.port".
const namedSetting = message => (message.match(/[a-z]+\.[a-z_]+/g) || []).map(key => $('[data-key="' + key + '"]',page)).find(Boolean);
async function route() {
  if (!leaveScheduleEditor()) return;
  const version = ++routeVersion;
  const [view] = getRoute();
  activeRoute = view || 'tonight';
  const parent = ['run','step'].includes(activeRoute) ? 'runs' : ['night',...Object.keys(documents)].includes(activeRoute) ? 'responses' : activeRoute;
  for (const element of document.querySelectorAll('.sidebar nav a')) {
    if (element.dataset.page === parent) element.setAttribute('aria-current','page');
    else element.removeAttribute('aria-current');
  }
  $('#crumb').textContent = parent === activeRoute ? human(activeRoute) : human(parent) + ' / ' + (documents[activeRoute]?.label || (activeRoute === 'night' ? 'Night overview' : human(activeRoute)));
  notify();
  const viewerLink = document.activeElement?.closest('.viewer-bar a[data-key]:focus-visible')?.dataset.key;
  // The old view stays until the new one is ready. CSS dims it if that takes a moment.
  page.inert = true;
  page.setAttribute('aria-busy', 'true');
  try {
    if (activeRoute === 'prompts') await promptsView(version);
    else if (activeRoute === 'settings') await settingsView(version);
    else if (activeRoute === 'schedules') await schedulesView(version);
    else if (liveViews[activeRoute] || activeRoute === 'step') {
      if (runViews.includes(activeRoute) && !findRun(getRoute()[1])) await loadRun(getRoute()[1]);
      if (version === routeVersion) renderLive();
    }
    else location.replace('#tonight');
  } catch (error) {
    if (version !== routeVersion) return;
    render(empty('This page could not be loaded', error.message, link('Back to Tonight', '#tonight')));
    shownRoute = null; // the next successful load replaces this message
  } finally {
    if (version === routeVersion) {
      page.inert = false;
      page.removeAttribute('aria-busy');
      // The keyboard goes on from the same link in the next document, or from its tab at the last one.
      if (viewerLink) ($('.viewer-bar [data-key="' + viewerLink + '"]') || $('.viewer-bar [aria-current]'))?.focus({preventScroll: true});
    }
  }
}
page.addEventListener('input', event => {
  if (event.target.form?.id === 'settings-form') settingsChanged = true;
  if (event.target.id === 'prompt-content') { editor.content = event.target.value; preview(); }
  if (event.target.id === 'prompt-name') { editor.name = event.target.value; updateFilenameHint(); }
  scheduleInput(event.target);
});
// One text of an "i" is open at a time, for the one that the pointer or the keyboard used last.
// It opens above its setting, or below when it would leave the screen.
function openTip(help) {
  const open = $('.help.open',page);
  if (open === help) return;
  open?.classList.remove('open');
  if (!help) return;
  help.classList.add('open');
  const tip = $('.tip',help);
  tip.classList.remove('below');
  tip.classList.toggle('below',tip.getBoundingClientRect().top < 0);
}
let closedTip = null; // closed by the user, so it stays closed until another one or none is in use
function closeTip() {
  closedTip = $('.help.open',page);
  openTip(null);
}
document.addEventListener('pointermove', event => { // not pointerover, which also comes when the page moves under a resting pointer
  const used = event.target.closest?.('.help') || document.activeElement.closest('.help');
  if (used !== closedTip) closedTip = null;
  openTip(closedTip ? null : used);
});
document.addEventListener('click', event => {
  if (event.target.closest('.tip')) return closeTip(); // it covers what is under it
  closedTip = null;
  openTip(event.target.closest('.help'));
});
document.addEventListener('keydown', event => { if (event.key === 'Escape') closeTip(); });
page.addEventListener('focusin', event => {
  const help = event.target.closest('.help');
  if (help) closedTip = null;
  openTip(help);
});
page.addEventListener('focusout', () => openTip(null));
page.addEventListener('keydown', event => {
  if (event.altKey || event.ctrlKey || event.metaKey || !event.target.matches('[role=tab]')) return;
  const tabs = [...event.target.parentNode.children];
  const index = tabs.indexOf(event.target);
  const last = tabs.length - 1;
  const next = tabs[{ArrowRight: index === last ? 0 : index + 1, ArrowLeft: index === 0 ? last : index - 1, Home: 0, End: last}[event.key]];
  if (!next) return;
  event.preventDefault();
  showTab(next.dataset.tab);
  next.focus();
});
page.addEventListener('click', async event => {
  const tab = event.target.closest('[role=tab]');
  if (tab) showTab(tab.dataset.tab);
  const target = event.target.closest('button[data-action]');
  if (!target) return;
  const {action, value} = target.dataset;
  const version = routeVersion; // a view opened while a request runs must stay
  const focused = document.activeElement === target;
  notify();
  busy.add(target);
  target.disabled = true;
  try {
    if (scheduleActions[action]) {
      await scheduleActions[action](value);
    } else if (action === 'older-runs') {
      await loadOlderRuns();
    } else if (action === 'scroll') {
      setScrolling(!scrollLog);
      if (scrollLog) $('#log').scrollTop = $('#log').scrollHeight;
    } else if (action === 'new' || action === 'edit') {
      if (!mayDiscard()) return;
      const result = action === 'edit' ? await api('prompts/' + encode(value)) : {name:'',content:''};
      if (version !== routeVersion) return;
      editor = {...result,original:result.name,saved:result};
      renderEditor();
      $('#prompt-name').focus();
    } else if (action === 'close-editor') {
      if (mayDiscard()) closeEditor();
    } else if (action === 'delete') {
      if (!confirm('Delete ' + value + ' from the inbox?')) return;
      await api('prompts/' + encode(value),'DELETE');
      closeEditor();
      await promptsView(version);
      notify('Prompt deleted.');
    } else if (action === 'swap') {
      const [first,second] = JSON.parse(value);
      const renamed = editor && [first,second].includes(editor.original);
      if (renamed && !mayDiscard()) return;
      const card = target.closest('article');
      const lane = card.parentNode;
      const place = [...lane.children].indexOf(card) + (target.dataset.key === 'up' ? -1 : 1);
      await api('prompts/reorder','POST',{first,second});
      if (renamed) closeEditor();
      await promptsView(version);
      // The prompt has a new name and card. Keep the focus on it, so it can move again.
      const moved = focused && version === routeVersion && lane.children[place];
      if (moved) ($('[data-key=' + target.dataset.key + ']', moved) || $('[data-action=swap]', moved))?.focus();
      notify('Chain order updated.');
    } else if (action === 'preset') {
      applyPreset(value);
    } else if (action === 'test' && settingsChanged) {
      $('#settings-result').textContent = 'Save your changes first. The test uses the saved settings.';
    } else if (action === 'test') {
      showSettingsMessage('Testing…');
      try {
        const result = await api('test/' + value,'POST');
        showSettingsMessage([result.harness,result.model,result.result,result.latency_ms + ' ms'].filter(Boolean).join(' · '));
      } catch (error) { showSettingsMessage(error.message); }
    } else if (action === 'start') {
      await api('runs','POST');
      await refresh();
    } else {
      const [, id, name] = getRoute();
      const runID = id || activeRun()?.id;
      if (!runID) throw new Error('No active run.');
      if (['cancel','rerun'].includes(action) && !confirm(action === 'cancel' ? 'Cancel this step?' : 'Rerun this step and all following steps in its chain?')) return;
      const suffix = name ? path(runID,name,action) : path(runID,action);
      await api('runs/' + suffix,'POST');
      await refresh();
    }
  } catch (error) { notify(error.message, true); }
  finally {
    busy.delete(target);
    target.disabled = false;
    if (focused) restoreFocus(target);
  }
});
page.addEventListener('submit', async event => {
  event.preventDefault();
  const form = event.target;
  const submit = $('button[type=submit]',form);
  const version = routeVersion;
  if (submit) submit.disabled = true;
  notify();
  try {
    if (form.id === 'schedule-form') {
      await saveSchedule();
    } else if (form.id === 'prompt-form') {
      const name = $('#prompt-name').value.trim();
      const submitted = editor;
      const sent = {name:editor.name,content:editor.content};
      await api('prompts/' + encode(name),'PUT',{content:sent.content,original:editor.original});
      if (editor === submitted) {
        submitted.original = name;
        submitted.saved = sent;
        if (!hasDraft()) closeEditor(); // text typed during the save stays open
      }
      await promptsView(version);
      notify('Prompt saved.');
    } else if (form.id === 'settings-form') {
      $('#settings-result').textContent = '';
      const result = {};
      for (const input of form.querySelectorAll('[data-key]:not([data-environment])')) {
        const [section,key] = input.dataset.key.split('.');
        try { (result[section] ||= {})[key] = readSetting(input,human(key),section === 'harness'); }
        catch (error) { showMistake(input); throw error; }
      }
      const saved = await api('settings','PUT',result).catch(error => { showMistake(namedSetting(error.message)); throw error; });
      settingsMessage = 'Settings saved.';
      if (version === routeVersion) await settingsView(version);
      notify(saved.restart_required ? 'Settings saved. Restart NightAgent to apply listener or path changes.' : 'Settings saved.');
    }
  } catch (error) { notify(error.message, true); }
  finally { if (submit) submit.disabled = false; }
});
page.addEventListener('load', async event => {
  const frame = event.target;
  if (!frame.matches('iframe.document')) return;
  if (frame.contentDocument) { adoptLinks(frame); return; }
  // Another origin: a page Claude wrote, or the browser's error page. Only asking again tells them apart.
  if (frame.src.includes('/pages/') && await answers(frame.src)) return;
  setTimeout(() => { if (frame.isConnected) frame.replaceWith(frame.cloneNode()); }, POLL_MS);
}, true);
const answers = url => fetch(url, {method: 'HEAD', signal: AbortSignal.timeout?.(READ_TIMEOUT_MS)}).then(() => true, () => false);
// Remembers the view that a click leads to. A link to the open view leads nowhere.
function openAtTop(event, anchor) {
  if (anchor.hash !== location.hash && !(event.ctrlKey || event.metaKey || event.shiftKey)) linkTarget = anchor.hash;
}
document.addEventListener('click', event => {
  const anchor = event.target.closest('a[href^="#"]');
  if (anchor) openAtTop(event, anchor);
});
$('.skip-link').addEventListener('click', event => { event.preventDefault(); $('#content').focus(); });
$('#notice button').addEventListener('click', () => notify());
history.scrollRestoration = 'manual';
window.addEventListener('scroll', () => { if (shownRoute === location.hash) scrollPositions.set(shownRoute, scrollY); }, {passive: true});
window.addEventListener('beforeunload', event => { if (hasDraft()) event.preventDefault(); });
window.addEventListener('hashchange',route);

async function poll(count = 1) {
  if (!document.hidden) {
    await refresh();
    if (activeRoute === 'prompts' && count % PROMPT_POLLS === 0) await promptsView(routeVersion).catch(() => {}); // refresh() shows a lost connection
    else if (activeRoute === 'settings' && !shownRoute && !page.inert) await settingsView(routeVersion).catch(() => {}); // after a failed load
  }
  setTimeout(poll, POLL_MS, count + 1);
}
document.addEventListener('visibilitychange', () => { if (!document.hidden) refresh(); });
setInterval(() => { if (!document.hidden && shownRoute === location.hash) renderLive(); }, 1000); // clocks
refresh(false).then(route).then(() => setTimeout(poll, POLL_MS));
