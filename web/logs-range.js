'use strict';

// The range and its sources on the Logs page (specification F3, F8, F9, F11):
// presets, start and end in NightAgent's timezone, the sources, the size the
// server expects, Load and Stop. Beside the title (the frame's tools) Follow and
// Download; in the frame's banner the yellow lines: a load that stopped at the
// limit (Load from), one that was stopped or broke off (Continue), the note and
// damaged lines of the server, and a log that NightAgent cannot write. Nothing
// from the server becomes HTML: every text goes into the page as text.
(() => {
  const MINUTE = 60 * 1000;
  const HOUR = 60 * MINUTE;
  const DAY = 24 * HOUR;
  const MB = 1048576;
  const AT_ONCE = {rows: 50000, bytes: 20 * MB}; // more than this asks first (F3)
  const FOLLOW_MS = 2000;
  const TYPING_MS = 700; // a changed start or end is used when typing rests
  const NOW_MS = 5000; // an end this close to the time it was chosen means "now"
  const PRESETS = [['hour', 'Last hour'], ['day', 'Last 24 hours'], ['week', 'Last 7 days'], ['run', 'Last run'], ['custom', 'Custom']];
  const SPANS = {hour: HOUR, day: DAY, week: 7 * DAY};
  const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];

  const ui = {};
  let range = null; // the range of the rows: {preset, from, to, app, allSteps, steps, run, chosen}
  let listFilter = {}; // the filter of the list, for "These rows"
  let shown = false;
  let following = false;
  let followTimer = null;
  let followBusy = false;
  let typingTimer = null;
  let asking = 0; // the answer of the size that still counts
  let loadLine = null; // the yellow line of the last load
  let healthLine = null; // the yellow line of a log that cannot be written

  // ---- Small tools ------------------------------------------------------------

  // An element with properties, attributes and children. Children are elements
  // or text; text never becomes HTML.
  function el(tag, props = {}, ...children) {
    const node = document.createElement(tag);
    for (const [key, value] of Object.entries(props)) {
      if (value === undefined || value === null || value === false) continue;
      if (key === 'class') node.className = value;
      else if (key === 'text') node.textContent = value;
      else if (key.startsWith('on')) node.addEventListener(key.slice(2), value);
      else node.setAttribute(key, value === true ? '' : String(value));
    }
    node.append(...children.flat().filter(child => child !== null && child !== undefined && child !== false));
    return node;
  }

  const button = (label, onclick, kind = '') => el('button', {type: 'button', class: 'btn ' + kind, onclick}, label);
  const number = n => Number(n || 0).toLocaleString('en-US');
  const zone = () => logsDB.state.range?.zone || logsPage.info?.timezone || document.getElementById('zone')?.textContent || Intl.DateTimeFormat().resolvedOptions().timeZone;
  const clocks = new Map();

  function partsOf(ms) {
    const name = zone();
    if (!clocks.has(name)) {
      clocks.set(name, new Intl.DateTimeFormat('en-US', {timeZone: name, hourCycle: 'h23', year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit'}));
    }
    return Object.fromEntries(clocks.get(name).formatToParts(new Date(ms)).map(({type, value}) => [type, value]));
  }

  // The value of a datetime-local field: the time in NightAgent's timezone.
  function wallOf(ms) {
    const p = partsOf(ms);
    return p.year + '-' + p.month + '-' + p.day + 'T' + p.hour + ':' + p.minute;
  }

  // The time of a field's value, read in NightAgent's timezone, not the browser's.
  function timeOfWall(text) {
    const m = /^(\d{4})-(\d\d)-(\d\d)T(\d\d):(\d\d)(?::(\d\d))?/.exec(text || '');
    if (!m) return NaN;
    const asUtc = Date.UTC(+m[1], m[2] - 1, +m[3], +m[4], +m[5], +(m[6] || 0));
    const offset = at => {
      const p = partsOf(at);
      return Date.UTC(+p.year, p.month - 1, +p.day, +p.hour, +p.minute, +p.second) - Math.floor(at / 1000) * 1000;
    };
    return asUtc - offset(asUtc - offset(asUtc));
  }

  // 02:14 today, 17 Dec 08:00 on another day.
  function short(ms) {
    const p = partsOf(ms);
    const today = partsOf(Date.now());
    const time = p.hour + ':' + p.minute;
    return p.year + p.month + p.day === today.year + today.month + today.day ? time : Number(p.day) + ' ' + MONTHS[p.month - 1] + ' ' + time;
  }

  // 180,400 → "180,000"; 310,000,000 bytes → "310 MB".
  const roughly = n => number(n >= 10000 ? Number(n.toPrecision(2)) : n);
  const megabytes = bytes => (bytes >= 10 * MB ? number(Math.round(bytes / MB)) : (bytes / MB).toFixed(1)) + ' MB';

  const runs = () => typeof allRuns === 'function' ? allRuns() : [];
  const valid = date => !!date && !String(date).startsWith('0001-');
  const timeOf = date => valid(date) ? Date.parse(date) : NaN;
  const sourcesOf = r => ({app: !!r?.app, allSteps: !!r?.allSteps, steps: [...(r?.steps || [])]});

  // ---- The range ------------------------------------------------------------------

  // The range of a preset, from now. Last run is the newest run, a minute
  // before it began to a minute after it ended, or now.
  function presetRange(preset, sources) {
    const now = Date.now();
    if (SPANS[preset]) return {preset, from: now - SPANS[preset], to: now, chosen: now, ...sources};
    if (preset !== 'run') return null;
    const run = runs()[0];
    if (!run) return {preset, problem: {field: 'preset', text: 'There is no run yet.'}};
    const finished = timeOf(run.finished);
    return {preset, run: run.id, from: timeOf(run.started) - MINUTE, to: Number.isFinite(finished) ? finished + MINUTE : now, chosen: now, ...sources};
  }

  function customRange(sources) {
    return {preset: 'custom', from: timeOfWall(ui.from.value), to: ui.to.value ? timeOfWall(ui.to.value) : null, chosen: Date.now(), ...sources};
  }

  function mistake(r) {
    if (r.problem) return r.problem;
    if (!Number.isFinite(r.from)) return {field: 'from', text: 'Choose a start.'};
    if (r.to !== null && !Number.isFinite(r.to)) return {field: 'to', text: 'Choose an end, or leave it empty for a range that goes on.'};
    if (r.to !== null && r.to <= r.from) return {field: 'from', text: 'The start must be before the end.'};
    if (r.from > Date.now()) return {field: 'from', text: 'This range is in the future.'};
    if (!r.app && !r.allSteps && !r.steps.length) return {field: 'sources', text: 'Choose at least one source.'};
    return null;
  }

  // Follow is offered for the presets up to now, Last run while it runs, and a
  // range without an end or whose end was now when it was chosen.
  function followable(r) {
    if (!r) return false;
    if (SPANS[r.preset]) return true;
    if (r.preset === 'run') return !Number.isFinite(timeOf(runs().find(item => item.id === r.run)?.finished));
    return r.to === null || r.to === undefined || Math.abs(r.to - (r.chosen || 0)) <= NOW_MS;
  }

  function query(r) {
    const values = new URLSearchParams({from: new Date(r.from).toISOString()});
    if (r.to !== null && r.to !== undefined) values.set('to', new Date(r.to).toISOString());
    if (r.app) values.set('app', '1');
    if (r.allSteps) values.set('steps', 'all');
    for (const step of r.steps || []) values.append('step', step);
    return values.toString();
  }

  async function sizeOf(r) {
    const response = await fetch('api/logs/size?' + query(r), {cache: 'no-store'});
    const answer = await response.json().catch(() => ({}));
    if (!response.ok) throw new Error(answer.error || 'The server answered ' + response.status + '.');
    return answer;
  }

  // Checks a range, asks the server how much it is, and loads it at once when it
  // is small. A large one waits for Load.
  async function apply(r) {
    clearTimeout(typingTimer);
    const problem = mistake(r);
    said(problem);
    if (problem) return;
    const version = ++asking;
    status('Asking the server how much that is…');
    let size;
    try {
      size = await sizeOf(r);
    } catch (error) {
      if (version === asking) status('The size could not be read: ' + error.message, [button('Load', () => start(r), 'primary')], true);
      return;
    }
    if (version !== asking) return;
    if (size.rows > AT_ONCE.rows || size.bytes > AT_ONCE.bytes) {
      status('About ' + roughly(size.rows) + ' rows, ' + megabytes(size.bytes) + ' to read on the server.', [button('Load', () => start(r), 'primary')]);
      return;
    }
    start(r);
  }

  function start(r) {
    asking++;
    status('');
    return logsPage.load(r);
  }

  // What the fields show for the rows of a range.
  function showRange(r) {
    if (!r || !ui.form) return;
    const preset = r.preset || guess(r);
    range = {...r, preset, from: Number(r.from), to: r.to === null || r.to === undefined ? null : Number(r.to), chosen: r.chosen || Date.now(), ...sourcesOf(r)};
    ui.preset.value = preset;
    ui.from.value = Number.isFinite(range.from) ? wallOf(range.from) : '';
    ui.to.value = range.to === null ? '' : wallOf(range.to);
    ui.zone.textContent = 'Times in ' + zone();
    showSources(range);
    said(null);
    followButton();
  }

  // A range that another part loaded: the last 24 hours, or a range of its own.
  function guess(r) {
    const span = r.to === null || r.to === undefined ? NaN : r.to - r.from;
    const recent = Math.abs((r.to ?? Date.now()) - Date.now()) <= NOW_MS;
    return recent && Object.entries(SPANS).find(([, value]) => value === span)?.[0] || 'custom';
  }

  // ---- The form --------------------------------------------------------------------

  function build(area) {
    ui.preset = el('select', {'aria-label': 'Range', 'data-log': 'preset', onchange: presetChanged}, PRESETS.map(([value, label]) => el('option', {value}, label)));
    ui.from = el('input', {type: 'datetime-local', 'data-log': 'from', 'aria-describedby': 'logs-range-said', onchange: typed});
    ui.to = el('input', {type: 'datetime-local', 'data-log': 'to', 'aria-describedby': 'logs-range-said', onchange: typed});
    ui.zone = el('span', {class: 'logs-zone'}, 'Times in ' + zone());
    ui.sourcesLabel = el('summary', {}, 'Sources: NightAgent');
    ui.app = el('input', {type: 'checkbox', 'data-source': 'app', checked: true});
    ui.all = el('input', {type: 'checkbox', 'data-source': 'all', onchange: () => { for (const box of ui.steps.querySelectorAll('input')) box.disabled = ui.all.checked; }});
    ui.steps = el('div', {class: 'logs-step-sources'});
    ui.sources = el('details', {class: 'logs-pop logs-sources', ontoggle: sourcesToggled}, ui.sourcesLabel,
      el('div', {class: 'logs-pop-body'}, el('fieldset', {}, el('legend', {}, 'Rows of'),
        el('label', {class: 'logs-check'}, ui.app, el('span', {}, 'NightAgent')),
        el('label', {class: 'logs-check'}, ui.all, el('span', {}, 'All sessions in the range')), ui.steps)));
    ui.sources.addEventListener('keydown', event => {
      if (event.key !== 'Escape' || !ui.sources.open) return;
      event.stopPropagation();
      ui.sources.open = false;
      ui.sourcesLabel.focus();
    });
    ui.form = el('div', {class: 'logs-range-form'},
      el('label', {class: 'logs-preset'}, 'Range', ui.preset),
      el('label', {}, 'from', ui.from), el('label', {}, 'to', ui.to),
      ui.sources, ui.zone);
    ui.from.setAttribute('aria-label', 'From');
    ui.to.setAttribute('aria-label', 'To');
    ui.said = el('div', {class: 'logs-range-line', id: 'logs-range-said', role: 'status'});
    area.replaceChildren(ui.form, ui.said);
    document.addEventListener('click', event => {
      if (ui.sources.open && !ui.sources.contains(event.target)) ui.sources.open = false;
    });
  }

  function presetChanged() {
    clearTimeout(typingTimer);
    const preset = ui.preset.value;
    if (preset === 'custom') {
      ui.from.focus();
      return;
    }
    apply(presetRange(preset, sourcesChosen()));
  }

  function typed() {
    ui.preset.value = 'custom';
    clearTimeout(typingTimer);
    typingTimer = setTimeout(() => apply(customRange(sourcesChosen())), TYPING_MS);
  }

  // The range of the fields with the chosen sources: a preset from now again.
  function chosenRange() {
    const sources = sourcesChosen();
    return ui.preset.value === 'custom' ? customRange(sources) : presetRange(ui.preset.value, sources);
  }

  // A mistake next to its field, or nothing.
  function said(problem) {
    for (const field of [ui.from, ui.to, ui.preset]) field.removeAttribute('aria-invalid');
    if (!problem) {
      if (ui.said.classList.contains('error')) status('');
      return;
    }
    const field = {from: ui.from, to: ui.to, preset: ui.preset}[problem.field];
    field?.setAttribute('aria-invalid', 'true');
    status(problem.text, [], true);
  }

  function status(text, buttons = [], error = false) {
    ui.said.classList.toggle('error', error);
    ui.said.replaceChildren(...(text ? [el('span', {}, text)] : []), ...buttons);
  }

  // ---- Sources -------------------------------------------------------------------

  function sourcesChosen() {
    return {app: ui.app.checked, allSteps: ui.all.checked, steps: [...ui.steps.querySelectorAll('input:checked')].map(box => box.value)};
  }

  function showSources(r) {
    ui.app.checked = r.app;
    ui.all.checked = r.allSteps;
    fillSteps(r);
    label(r);
  }

  function label(r) {
    const names = [];
    if (r.app) names.push('NightAgent');
    if (r.allSteps) names.push('all sessions');
    else if (r.steps.length) names.push(r.steps.length === 1 ? '1 step' : r.steps.length + ' steps');
    ui.sourcesLabel.textContent = 'Sources: ' + (names.join(', ') || 'none');
  }

  // The steps of the runs that overlap the range, and those that are chosen.
  function fillSteps(r) {
    const chosen = new Set(r.steps);
    const from = r.from;
    const to = r.to ?? Date.now();
    const steps = [];
    for (const run of runs()) {
      for (const step of run.steps || []) {
        const began = timeOf(step.started);
        const ended = timeOf(step.finished);
        const inside = Number.isFinite(began) && began < to && (!Number.isFinite(ended) || ended >= from);
        if (inside || chosen.has(run.id + '/' + step.name)) steps.push({run: run.id, name: step.name});
      }
    }
    for (const value of chosen) {
      if (!steps.some(step => step.run + '/' + step.name === value)) steps.push({run: value.split('/')[0], name: value.split('/').slice(1).join('/')});
    }
    ui.steps.replaceChildren(...steps.map(step => el('label', {class: 'logs-check'},
      el('input', {type: 'checkbox', value: step.run + '/' + step.name, checked: chosen.has(step.run + '/' + step.name), disabled: r.allSteps}),
      el('span', {}, step.name.replace(/\.md$/, ''), ' ', el('small', {class: 'subtle'}, step.run)))));
  }

  // A toggle that comes after an open and a close counts once, so the sources are
  // compared with those of the rows, not with those when the list opened.
  function sourcesToggled() {
    if (ui.sources.open) {
      fillSteps({...(range || {from: Date.now() - DAY, to: null}), ...sourcesChosen()});
      return;
    }
    const sources = sourcesChosen();
    label(sources);
    if (sameSources(sources, sourcesOf(range))) return;
    apply(chosenRange());
  }

  const sameSources = (a, b) => a.app === b.app && a.allSteps === b.allSteps && a.steps.length === b.steps.length && a.steps.every(step => b.steps.includes(step));

  // ---- Follow ---------------------------------------------------------------------

  function followButton() {
    if (!ui.follow) return;
    const offered = followable(range) && !!logsDB.state.load;
    ui.follow.disabled = !offered && !following;
    ui.follow.title = offered ? 'Add new rows every two seconds' : 'Follow works for a range that goes on until now';
    ui.follow.setAttribute('aria-pressed', String(following));
  }

  function setFollow(on) {
    following = on;
    if (on && range) {
      range.to = null; // Follow takes the end away and keeps the start
      ui.to.value = '';
    }
    clearTimeout(followTimer);
    followTimer = null;
    followButton();
    if (on) tick();
  }

  // Every two seconds the rows behind the last ones, with the end of the range
  // open. It waits while the tab is hidden or the page is not shown.
  async function tick() {
    followTimer = null;
    if (!following || followBusy || !shown || document.hidden) return;
    followBusy = true;
    let result;
    try {
      result = await logsPage.more('follow');
    } catch (error) {
      result = {reason: 'error', message: error.message};
    }
    followBusy = false;
    if (!following) return;
    if (result.reason === 'limit') {
      setFollow(false);
      return;
    }
    clearTimeout(followTimer);
    followTimer = setTimeout(tick, FOLLOW_MS);
  }

  document.addEventListener('visibilitychange', () => {
    if (!document.hidden && following && !followTimer && !followBusy) tick();
  });

  // ---- Download -------------------------------------------------------------------

  function buildTools(tools) {
    ui.follow = el('button', {type: 'button', class: 'btn logs-follow', 'data-log': 'follow', 'aria-pressed': 'false', disabled: true, onclick: () => setFollow(!following)},
      el('i', {'aria-hidden': 'true'}), 'Follow');
    ui.menu = el('div', {class: 'logs-menu-list', role: 'menu', id: 'logs-download-menu', 'aria-label': 'Download', hidden: true, onkeydown: menuKey,
      onclick: event => { if (event.target.closest('a[role=menuitem]')) menu(false); }});
    ui.download = el('button', {type: 'button', class: 'btn', 'data-log': 'download', 'aria-haspopup': 'menu', 'aria-expanded': 'false', 'aria-controls': 'logs-download-menu',
      onclick: () => menu(ui.menu.hidden)}, 'Download ▾');
    tools.append(ui.follow, el('div', {class: 'logs-menu'}, ui.download, ui.menu));
    document.addEventListener('click', event => {
      if (!ui.menu.hidden && !event.target.closest?.('.logs-menu')) menu(false);
    });
  }

  async function menu(open) {
    ui.download.setAttribute('aria-expanded', String(open));
    if (!open) {
      ui.menu.hidden = true;
      return;
    }
    const r = logsDB.state.range;
    const loaded = !!logsDB.state.load && !logsDB.state.loading && logsDB.state.rows > 0;
    const item = (labelText, action) => el('button', {type: 'button', role: 'menuitem', tabindex: '-1', 'aria-disabled': loaded ? null : 'true',
      onclick: () => loaded && action()}, labelText);
    const link = (labelText, href) => el('a', {role: 'menuitem', tabindex: '-1', href, download: ''}, labelText);
    const items = [item('These rows as CSV', () => these('csv')), item('These rows as JSON lines', () => these('jsonl'))];
    if (r) {
      const whole = query({...r, from: Number(r.from), to: r.to === null || r.to === undefined ? null : Number(r.to), steps: r.steps || []});
      items.push(el('div', {role: 'separator'}), link('The whole range as JSON lines', 'api/logs/download?format=jsonl&' + whole),
        link('The whole range as plain text', 'api/logs/download?format=text&' + whole));
    }
    const ids = await runsOfRange();
    if (ids.length) items.push(el('div', {role: 'separator'}), ...ids.map(id => link('Run ' + id + ' as ZIP', 'api/logs/download?run=' + encodeURIComponent(id))));
    ui.menu.replaceChildren(...items);
    ui.menu.hidden = false;
    ui.menu.querySelector('[role=menuitem]')?.focus();
  }

  async function runsOfRange() {
    const ids = listFilter.run ? [listFilter.run] : [];
    if (!logsDB.state.load) return ids;
    const answer = await logsDB.query('select run from runs order by started desc', {owner: 'list', limit: 20}).catch(() => ({rows: []}));
    return [...new Set([...ids, ...answer.rows.map(row => row[0])])];
  }

  function menuKey(event) {
    const items = [...ui.menu.querySelectorAll('[role=menuitem]')];
    const index = items.indexOf(document.activeElement);
    const next = {ArrowDown: (index + 1) % items.length, ArrowUp: (index - 1 + items.length) % items.length, Home: 0, End: items.length - 1}[event.key];
    if (next !== undefined) {
      event.preventDefault();
      items[next].focus();
    } else if (event.key === 'Escape') {
      event.preventDefault();
      event.stopPropagation();
      menu(false);
      ui.download.focus();
    } else if (event.key === 'Tab') {
      menu(false);
    } else if (event.key === ' ' && document.activeElement?.tagName === 'A') {
      event.preventDefault();
      document.activeElement.click();
    }
  }

  // These rows: the list's filter as a file made in the browser.
  async function these(kind) {
    menu(false);
    ui.download.focus();
    status('Making the file…');
    try {
      const file = await logsDB.export(logsDB.sqlOf(listFilter), kind);
      const stamp = wallOf(Date.now()).replace(/[-:]/g, '').replace('T', '-');
      save(file.blob, 'nightagent-rows-' + stamp + (kind === 'csv' ? '.csv' : '.jsonl'));
      status(file.complete ? number(file.rows) + (file.rows === 1 ? ' row' : ' rows') + ' saved.' : 'The file stops at 200 MB, after ' + number(file.rows) + ' rows.');
    } catch (error) {
      status('The file could not be made: ' + error.message, [], true);
    }
  }

  function save(blob, name) {
    const address = URL.createObjectURL(blob);
    const link = el('a', {href: address, download: name, hidden: true});
    document.body.append(link);
    link.click();
    link.remove();
    setTimeout(() => URL.revokeObjectURL(address), MINUTE);
  }

  // ---- The yellow lines -------------------------------------------------------------

  function yellow(text, buttons = []) {
    return el('div', {class: 'logs-yellow'}, el('span', {}, text), ...buttons);
  }

  function shorter() {
    ui.preset.value = 'custom';
    ui.from.focus();
  }

  // The line that the result of a load, Continue, Follow or an added session asks for.
  function lineOf(result) {
    const r = logsDB.state.range;
    const from = Number(r?.from);
    const moreFrom = Date.parse(result.moreFrom);
    switch (result.reason) {
      case 'limit': {
        const at = Number.isFinite(moreFrom) ? short(moreFrom) : '';
        return yellow('Loaded ' + short(from) + ' to ' + at + '. The rest of the range is not loaded.',
          [button('Load from ' + at, () => logsPage.more('from')), button('Choose a shorter range', shorter)]);
      }
      case 'cut':
      case 'stopped':
        return yellow((result.reason === 'stopped' ? 'Stopped. ' : '') + 'Loaded up to ' + short(Number.isFinite(moreFrom) ? moreFrom : from) + '.',
          [button('Continue', () => logsPage.more('continue'))]);
      case 'memory':
        return yellow(result.message || 'Too many rows for this browser. Choose a shorter range.', [button('Choose a shorter range', shorter)]);
      case 'error':
        return yellow('The range could not be loaded: ' + (result.message || 'the server did not answer.'),
          [logsDB.state.rows ? button('Continue', () => logsPage.more('continue')) : button('Try again', () => logsPage.load({...r}))]);
      default:
        return null;
    }
  }

  function banner() {
    if (!ui.lines) return;
    const lines = [healthLine, loadLine];
    const state = logsDB.state;
    if (!state.loading && state.note) lines.push(yellow(state.note));
    if (!state.loading && state.damaged) lines.push(yellow(state.damaged === 1 ? '1 damaged line was skipped.' : number(state.damaged) + ' damaged lines were skipped.'));
    ui.lines.replaceChildren(...lines.filter(Boolean));
  }

  function health(info) {
    const log = info?.log;
    if (!log || log.writable !== false) healthLine = null;
    else {
      const since = Date.parse(log.since);
      healthLine = yellow('NightAgent cannot write its log' + (Number.isFinite(since) ? ' since ' + short(since) : '') + ': ' + (log.error || 'unknown error'));
    }
    banner();
  }

  // ---- The part ---------------------------------------------------------------------

  logsPage.on('load', r => {
    if (!ui.form) return;
    showRange(r);
    if (following && !followable(range)) setFollow(false);
    loadLine = null;
    banner();
    status('', [button('Stop', () => logsDB.stopLoad())]);
  });

  logsPage.on('rows', result => {
    if (!ui.form) return;
    if (!ui.said.classList.contains('error')) status('');
    loadLine = lineOf(result);
    if (result.reason === 'limit' && following) setFollow(false);
    banner();
    followButton();
    if (following && !followTimer && !followBusy) followTimer = setTimeout(tick, FOLLOW_MS);
  });

  logsPage.on('filter', ({filter}) => { listFilter = filter || {}; });
  logsPage.on('info', health);

  logsPage.register('range', {
    open(area, frame) {
      shown = true;
      if (!ui.form) {
        build(area);
        buildTools(frame.querySelector('[data-area="tools"]'));
        ui.lines = el('div', {class: 'logs-yellow-lines', 'aria-live': 'polite'});
        frame.querySelector('[data-area="banner"]').append(ui.lines);
        if (logsDB.state.range) showRange(logsDB.state.range);
        else showRange({...presetRange('day', {app: true, allSteps: false, steps: []})});
      }
      health(logsPage.info);
      followButton();
      if (following && !followTimer && !followBusy) tick();
    },
    leave() {
      shown = false;
      menu(false);
    },
    show(r) {
      showRange(r);
    },
    stop() {
      asking++;
      clearTimeout(typingTimer);
      return Promise.resolve();
    }
  });
})();
