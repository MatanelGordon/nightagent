'use strict';

// The Logs page (specification, sections 4 and 5): the frame with its areas, the
// addresses #logs, #logs/run/<run> and #logs/step/<run>/<step>, and how the parts
// talk. The parts are logs-range.js ('range'), logs-list.js ('list'), logs-sql.js
// ('sql') and logs-chat.js ('ask'). Each is one function that calls itself,
// leaves nothing global and registers here; the parts know only logsPage and
// logsDB. A part is {open(element, frame), leave(), show(input), stop()}, all
// optional: open gets its area each time the page is shown, and the whole frame,
// whose data-area="tools" (beside the title) and data-area="banner" (the yellow
// lines) are free for the parts. Elements of the page use data-log and never
// data-action, which app.js sends to the run API. Events of logsPage.on: load,
// progress, reading (Continue or an added session began to read), rows, filter
// and info.

(() => {
  const AREAS = ['range', 'list', 'sql', 'ask'];
  const MINUTE = 60 * 1000;
  const DAY = 24 * 60 * MINUTE;
  const INFO_MS = MINUTE; // GET api/logs again
  const RETRY_MS = 5000; // after a failure
  const WIDE = matchMedia('(min-width: 1100px)'); // the chat is a column from here on

  const parts = new Map();
  const listeners = new Map();
  let info = null;
  let infoTimer = null;
  let frame = null;
  let shown = false; // the page is on the screen
  let loadedFor = null; // the address whose range is loaded
  let tab = 'list'; // in front: list, sql, or ask on a narrow screen
  let mainTab = 'list'; // list or sql, under the chat
  let askClosed = true; // on a wide screen the chat floats over the page, and opens on request

  const $ = (selector, root = frame) => root.querySelector(selector);
  const number = n => Number(n || 0).toLocaleString('en-US');
  const megabytes = bytes => (bytes / 1048576).toFixed(1) + ' MB';
  const when = date => date && !String(date).startsWith('0001-') ? Date.parse(date) : NaN;
  const zone = () => info?.timezone || document.getElementById('zone')?.textContent || Intl.DateTimeFormat().resolvedOptions().timeZone;
  const area = name => frame && $('[data-area="' + name + '"]');

  function emit(name, value) {
    for (const listener of [...(listeners.get(name) || [])]) {
      try { listener(value); } catch (error) { console.error(error); }
    }
  }

  function on(name, listener) {
    if (!listeners.has(name)) listeners.set(name, new Set());
    listeners.get(name).add(listener);
    return () => listeners.get(name).delete(listener);
  }

  function register(name, part) {
    parts.set(name, part || {});
    if (shown && logsDB.supported && AREAS.includes(name)) part?.open?.(area(name), frame);
  }

  async function stopParts() {
    await Promise.all([...parts.values()].map(part => Promise.resolve(part.stop?.()).catch(error => console.error(error))));
  }

  // ---- What the parts call ---------------------------------------------------

  async function loadRange(range) {
    await stopParts();
    emit('load', range);
    const result = await logsDB.load({...range, zone: range.zone || zone()}, progress => emit('progress', progress));
    if (result.reason !== 'replaced') emit('rows', result);
    return result;
  }

  // A new range replaces the rows. The address no longer says what is loaded:
  // that of a run or a step becomes #logs, so Back to it shows these rows again
  // and the run's address loads the run.
  function load(range) {
    loadedFor = null;
    if (shown && /^#logs\/(run|step)\//.test(location.hash)) {
      const before = location.hash;
      history.replaceState(history.state, '', '#logs');
      if (typeof shownRoute === 'string' && shownRoute === before) shownRoute = location.hash; // the global of app.js, which keeps scroll positions by it
    }
    return loadRange(range);
  }

  // The progress of Continue or an added session, whose start is the event
  // 'reading', so that the range part offers Stop while it reads.
  const reading = value => emit(value.started ? 'reading' : 'progress', value);

  // continue: the rest of the range behind the last rows; from: replaces the rows
  // and goes on behind them, so the range then starts there, as in logsDB;
  // follow: like continue, with the end of the range open.
  async function more(kind) {
    const range = logsDB.state.range;
    if (!range) return {rows: 0, reason: 'empty'};
    const progress = value => { if (!value.started) emit('progress', value); }; // a Follow round says nothing until rows come
    let result;
    if (kind === 'from') {
      const from = Date.parse(logsDB.state.moreFrom);
      if (!Number.isFinite(from)) return {rows: 0, reason: 'empty'}; // nothing to go on from
      await stopParts();
      emit('load', {...range, from, preset: 'custom'});
      result = await logsDB.loadFrom(progress);
    } else {
      result = await logsDB.add({app: range.app, steps: range.steps, allSteps: range.allSteps, ...(kind === 'follow' ? {to: null} : {})}, kind === 'follow' ? progress : reading);
    }
    if (result.reason !== 'replaced') emit('rows', result);
    return result;
  }

  // Adds the session of a step to the load → {rows, events, session, added,
  // reason, message}, where session is kept, cut, removed or none, as the server
  // knows it, and added says whether the session is loaded now.
  async function addStep(run, step) {
    const result = await logsDB.add({steps: [run + '/' + step]}, reading);
    if (result.reason !== 'replaced') emit('rows', result);
    const literal = text => "'" + String(text).replace(/'/g, "''") + "'";
    const session = await logsDB.query('select session from steps where run = ' + literal(run) + ' and step = ' + literal(step), {owner: 'page', limit: 1})
      .then(answer => answer.rows[0]?.[0] ?? null, () => null);
    return {...result, rows: result.rows, events: result.events || {}, session};
  }

  async function setFilter(filter) {
    const answer = await logsDB.view(filter);
    emit('filter', {filter, count: answer.count});
    return answer;
  }

  // Brings a part to the front.
  function select(name) {
    if (name === 'ask') {
      askClosed = false;
      tab = 'ask';
    } else {
      tab = mainTab = name;
    }
    layout();
  }

  // Brings a part to the front and gives it what it should show.
  function front(name, input) {
    select(name);
    parts.get(name)?.show?.(input);
  }

  // ---- What GET api/logs says ------------------------------------------------

  async function readInfo() {
    clearTimeout(infoTimer);
    try {
      const [answer, registry] = await Promise.all(['api/logs', 'api/logs/events'].map(async address => {
        const response = await fetch(address, {cache: 'no-store'});
        if (!response.ok) throw new Error(address + ' answered ' + response.status);
        return response.json();
      }));
      info = {...answer, events: registry.events};
      emit('info', info);
      summary();
      if (shown) infoTimer = setTimeout(readInfo, INFO_MS);
    } catch {
      if (shown) infoTimer = setTimeout(readInfo, RETRY_MS);
    }
  }

  // ---- The frame -------------------------------------------------------------

  function build() {
    frame = document.createElement('div');
    frame.className = 'logs';
    frame.dataset.logPage = '';
    frame.innerHTML = '<header class="heading logs-heading"><div><h1>Logs</h1><p class="logs-summary" id="logs-summary">Nothing is loaded yet.</p></div>' +
      '<div class="actions" data-area="tools"></div></header>' +
      '<section class="panel logs-unsupported" hidden><h2>This browser cannot show the log</h2>' +
      '<p class="subtle">It has no WebAssembly or no web workers. NightAgent can still make these files for you:</p><div class="actions" data-log-downloads></div></section>' +
      '<div class="logs-banner" data-area="banner"></div>' +
      '<section class="logs-range" data-area="range" aria-label="Range and sources"></section>' +
      '<div class="logs-body"><div class="logs-main">' +
      '<div class="logs-tabbar"><div class="tabs logs-tabs" role="tablist" aria-label="Views of the log">' +
      tabButton('list', 'List') + tabButton('sql', 'SQL') + tabButton('ask', 'Ask') + '</div>' +
      '<button type="button" class="logs-open-ask" data-log="open-ask" hidden>' + (typeof icon === 'function' ? icon('ask') : '') + '<span>Ask</span></button></div>' +
      '<section class="logs-area" id="logs-panel-list" data-area="list" role="tabpanel" aria-labelledby="logs-tab-list" tabindex="-1"></section>' +
      '<section class="logs-area" id="logs-panel-sql" data-area="sql" role="tabpanel" aria-labelledby="logs-tab-sql" tabindex="-1" hidden></section></div>' +
      '<aside class="logs-ask" id="logs-panel-ask" tabindex="-1"><div class="logs-ask-bar"><h2>Ask</h2>' +
      '<button type="button" class="logs-close" data-log="close-ask" aria-label="Close Ask">×</button></div>' +
      '<div class="logs-area" data-area="ask"></div></aside></div>';
    frame.addEventListener('click', clicked);
    frame.addEventListener('keydown', keyed);
    WIDE.addEventListener('change', layout);
    on('load', () => summary('Loading…'));
    on('progress', ({rows}) => summary(rows ? 'Loading ' + number(rows) + ' rows…' : 'Loading…'));
    on('rows', () => summary());
  }

  const tabButton = (name, label) => '<button type="button" role="tab" class="logs-tab-' + name + '" id="logs-tab-' + name + '" data-log-tab="' + name +
    '" aria-controls="logs-panel-' + name + '" aria-selected="false" tabindex="-1">' + label + '</button>';

  // The line under the title: rows, size and timezone, or what happens now.
  function summary(text) {
    const line = frame && $('#logs-summary');
    if (!line) return;
    const state = logsDB.state;
    if (text) line.textContent = text;
    else if (state.loading) line.textContent = state.rows ? 'Loading ' + number(state.rows) + ' rows…' : 'Loading…';
    else if (state.load) line.textContent = number(state.rows) + (state.rows === 1 ? ' row' : ' rows') + ' · loaded ' + megabytes(state.bytes) + ' · times in ' + (state.range?.zone || zone());
    else line.textContent = 'Times in ' + zone();
  }

  // Which tab is in front and where the chat is, by the width of the screen.
  function layout() {
    if (!frame) return;
    const wide = WIDE.matches;
    const inFront = wide && tab === 'ask' ? mainTab : tab;
    for (const button of frame.querySelectorAll('[data-log-tab]')) {
      const selected = button.dataset.logTab === inFront;
      button.setAttribute('aria-selected', String(selected));
      button.tabIndex = selected ? 0 : -1;
      button.hidden = wide && button.dataset.logTab === 'ask';
    }
    $('[data-area="list"]').hidden = inFront !== 'list';
    $('[data-area="sql"]').hidden = inFront !== 'sql';
    const ask = $('.logs-ask');
    ask.hidden = wide ? askClosed : inFront !== 'ask';
    if (wide) {
      ask.setAttribute('role', 'complementary');
      ask.setAttribute('aria-label', 'Ask');
      ask.removeAttribute('aria-labelledby');
    } else {
      ask.setAttribute('role', 'tabpanel');
      ask.setAttribute('aria-labelledby', 'logs-tab-ask');
      ask.removeAttribute('aria-label');
    }
    $('[data-log="close-ask"]').hidden = !wide;
    $('[data-log="open-ask"]').hidden = !wide || !askClosed;
    frame.classList.toggle('logs-asking', wide && !askClosed);
  }

  function clicked(event) {
    const chosen = event.target.closest('[data-log-tab]');
    if (chosen) {
      select(chosen.dataset.logTab);
      return;
    }
    const action = event.target.closest('[data-log]')?.dataset.log;
    if (action === 'close-ask') {
      closeAsk();
    } else if (action === 'open-ask') {
      askClosed = false;
      layout();
      $('.logs-ask').focus();
    }
  }

  function closeAsk() {
    askClosed = true;
    tab = mainTab;
    layout();
    $('[data-log="open-ask"]').focus();
  }

  // Escape closes the floating chat. Left, Right, Home and End move between the
  // tabs, as on the Settings page.
  function keyed(event) {
    if (event.key === 'Escape' && WIDE.matches && !askClosed && event.target.closest?.('.logs-ask') && !event.defaultPrevented) {
      event.preventDefault();
      closeAsk();
      return;
    }
    if (event.altKey || event.ctrlKey || event.metaKey || !event.target.matches('[data-log-tab]')) return;
    const tabs = [...frame.querySelectorAll('[data-log-tab]')].filter(button => !button.hidden);
    const index = tabs.indexOf(event.target);
    const lastTab = tabs.length - 1;
    const next = tabs[{ArrowRight: index === lastTab ? 0 : index + 1, ArrowLeft: index === 0 ? lastTab : index - 1, Home: 0, End: lastTab}[event.key]];
    if (!next) return;
    event.preventDefault();
    next.click();
    next.focus();
  }

  // Without WebAssembly or workers the page offers what the server makes itself.
  function unsupported() {
    $('.logs-unsupported').hidden = false;
    for (const element of frame.querySelectorAll('.logs-range, .logs-body, .logs-banner')) element.hidden = true;
    const day = new URLSearchParams({format: 'jsonl', from: new Date(Date.now() - DAY).toISOString(), app: '1'});
    const runs = typeof allRuns === 'function' ? allRuns() : [];
    $('[data-log-downloads]').innerHTML = '<a class="btn" download href="api/logs/download?' + day.toString().replace(/&/g, '&amp;') + '">The last 24 hours as JSON lines</a>' +
      (runs.length ? '<a class="btn" download href="api/logs/download?run=' + encodeURIComponent(runs[0].id) + '">The last run as ZIP</a>' : '');
  }

  // ---- Addresses -------------------------------------------------------------

  // The range of an address: a run from a minute before it started to a minute
  // after it ended, or now; a step the same, with its session and its filter.
  async function target(route) {
    const [kind, id, name] = route;
    if (kind !== 'run' && kind !== 'step') return {range: {from: Date.now() - DAY, to: Date.now(), app: true, steps: [], allSteps: false}, filter: null};
    let run = typeof findRun === 'function' ? findRun(id) : null;
    if (!run && typeof loadRun === 'function') {
      await loadRun(id).catch(() => {});
      run = findRun(id);
    }
    const step = kind === 'step' ? run?.steps.find(item => item.name === name) : null;
    if (!run || kind === 'step' && !step) return null;
    const subject = step || run;
    const started = when(subject.started) || when(run.started) || Date.now();
    const finished = when(subject.finished);
    return {
      range: {from: started - MINUTE, to: Number.isFinite(finished) ? finished + MINUTE : Date.now(), app: true, steps: step ? [run.id + '/' + step.name] : [], allSteps: false},
      filter: step ? {run: run.id, step: step.name} : {run: run.id}
    };
  }

  async function follow(route) {
    const address = route.join('/');
    if (!address && logsDB.state.load) return; // the rows of before stay
    if (address === loadedFor) return; // Back and Forward come to the same rows
    loadedFor = address;
    const wanted = await target(route);
    if (!wanted) {
      summary(route[0] === 'step' ? 'This step could not be found.' : 'This run could not be found.');
      return;
    }
    if (loadedFor !== address) return;
    parts.get('range')?.show?.(wanted.range);
    const result = await loadRange(wanted.range);
    if (wanted.filter && result.reason !== 'replaced' && loadedFor === address) await setFilter(wanted.filter);
  }

  // app.js calls enter when an address of the page opens, with the parts of the
  // address after #logs, and leave when another page opens.
  function enter(element, route) {
    if (!frame) build();
    if (frame.parentNode !== element) element.replaceChildren(frame);
    if (!shown) {
      shown = true;
      if (logsDB.supported) for (const name of AREAS) parts.get(name)?.open?.(area(name), frame);
      readInfo();
    }
    layout();
    summary();
    if (!logsDB.supported) {
      unsupported();
      return;
    }
    follow(route).catch(error => summary('The log could not be loaded: ' + error.message));
  }

  function leave() {
    if (!shown) return;
    shown = false;
    clearTimeout(infoTimer);
    for (const part of parts.values()) part.leave?.();
  }

  window.logsPage = Object.freeze({
    register, load, more, addStep, setFilter, on,
    showRow: id => front('list', {id}),
    openSql: (sql, {run} = {}) => front('sql', {sql, run}),
    ask: text => front('ask', {text}),
    part: name => parts.get(name) || null,
    get info() { return info; },
    enter, leave
  });
})();
