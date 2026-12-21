'use strict';

// The range and its sources on the Logs page (specification F3, F11): presets,
// start and end in NightAgent's timezone, the sources, the size the server
// expects, Load and Stop; and in the frame's banner the yellow lines: a load that
// stopped at the limit (Load from), one that was stopped or broke off (Continue),
// the note and damaged lines of the server, and a log that NightAgent cannot
// write. Follow and Download beside the title are in logs-range-tools.js. Part of
// logsListParts; see logs-list-common.js. Text from the server goes into the page
// as text.
(() => {
  const {el, button, glyph, number, zone, short, wallOf, timeOfWall} = logsListParts.common;
  const MINUTE = 60 * 1000;
  const HOUR = 60 * MINUTE;
  const DAY = 24 * HOUR;
  const MB = 1048576;
  const AT_ONCE = {rows: 50000, bytes: 20 * MB}; // more than this asks first (F3)
  const TYPING_MS = 700; // a changed start or end is used when typing rests
  const NOW_MS = 5000; // an end this close to the time it was chosen means "now"
  const PRESETS = [['hour', 'Last hour'], ['day', 'Last 24 hours'], ['week', 'Last 7 days'], ['run', 'Last run'], ['custom', 'Custom']];
  const SPANS = {hour: HOUR, day: DAY, week: 7 * DAY};

  const ui = {};
  let range = null; // the range of the rows: {preset, from, to, app, allSteps, steps, run, chosen}
  let typingTimer = null;
  let asking = 0; // the answer of the size that still counts
  let loadLine = null; // the yellow line of what is loaded
  let reading = false; // Continue or an added session reads, and Stop is offered
  let healthLine = null; // the yellow line of a log that cannot be written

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

  // The range of the fields. A field shows only minutes, so one that still shows
  // the range of the rows keeps its exact time, and an end that was now stays now
  // for Follow.
  function customRange(sources) {
    const keptFrom = range && Number.isFinite(range.from) && ui.from.value === wallOf(range.from);
    const keptTo = range && (range.to === null ? ui.to.value === '' : ui.to.value === wallOf(range.to));
    return {preset: 'custom', from: keptFrom ? range.from : timeOfWall(ui.from.value), to: keptTo ? range.to : ui.to.value ? timeOfWall(ui.to.value) : null,
      chosen: keptTo ? range.chosen : Date.now(), ...sources};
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
    ui.zoneName.textContent = zone();
    ui.zone.title = 'Times in ' + zone();
    showSources(range);
    said(null);
  }

  // A range that another part loaded: the last 24 hours, or a range of its own.
  // Its start and end come from two readings of the clock, so they may be some
  // milliseconds more or less than a preset apart.
  function guess(r) {
    const span = r.to === null || r.to === undefined ? NaN : r.to - r.from;
    const recent = Math.abs((r.to ?? Date.now()) - Date.now()) <= NOW_MS;
    return recent && Object.entries(SPANS).find(([, value]) => Math.abs(value - span) <= NOW_MS)?.[0] || 'custom';
  }

  // ---- The form --------------------------------------------------------------------

  function build(area) {
    ui.preset = el('select', {'aria-label': 'Range', 'data-log': 'preset', onchange: presetChanged}, PRESETS.map(([value, label]) => el('option', {value}, label)));
    ui.from = el('input', {type: 'datetime-local', 'data-log': 'from', 'aria-describedby': 'logs-range-said', onchange: typed});
    ui.to = el('input', {type: 'datetime-local', 'data-log': 'to', 'aria-describedby': 'logs-range-said', onchange: typed});
    ui.zoneName = el('span', {}, zone());
    ui.zone = el('span', {class: 'logs-zone', title: 'Times in ' + zone()}, glyph('clock'), el('span', {class: 'visually-hidden'}, 'Times in '), ui.zoneName);
    ui.sourcesText = el('span', {}, 'Sources: NightAgent');
    ui.sourcesLabel = el('summary', {}, glyph('sources'), ui.sourcesText);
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
    // One bar, as a time picker: the quick ranges, then start → end. Sources and the zone follow.
    ui.form = el('div', {class: 'logs-range-form'},
      el('div', {class: 'logs-timebar', role: 'group', 'aria-label': 'Time range'},
        el('label', {class: 'logs-preset'}, glyph('calendar'), ui.preset),
        el('div', {class: 'logs-span'}, ui.from, glyph('arrow'), ui.to)),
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
    ui.sourcesText.textContent = 'Sources: ' + (names.join(', ') || 'none');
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

  // ---- The yellow lines -------------------------------------------------------------

  function yellow(text, buttons = []) {
    return el('div', {class: 'logs-yellow'}, el('span', {}, text), ...buttons);
  }

  function shorter() {
    ui.preset.value = 'custom';
    ui.from.focus();
  }

  // The line for what is loaded (logsDB.state), not for the last read alone: a
  // session added to a load that is not complete leaves its line.
  function lineOf(loaded) {
    const r = loaded.range;
    const from = Number(r?.from);
    const moreFrom = Date.parse(loaded.moreFrom);
    switch (loaded.reason) {
      case 'limit': {
        const at = Number.isFinite(moreFrom) ? short(moreFrom) : '';
        return yellow('Loaded ' + short(from) + ' to ' + at + '. The rest of the range is not loaded.',
          [at ? button('Load from ' + at, () => logsPage.more('from')) : null, button('Choose a shorter range', shorter)].filter(Boolean));
      }
      case 'cut':
      case 'stopped':
        return yellow((loaded.reason === 'stopped' ? 'Stopped. ' : '') + 'Loaded up to ' + short(Number.isFinite(moreFrom) ? moreFrom : from) + '.',
          [button('Continue', () => logsPage.more('continue'))]);
      case 'memory':
        return yellow(loaded.message || 'Too many rows for this browser. Choose a shorter range.', [button('Choose a shorter range', shorter)]);
      case 'error':
        return yellow('The range could not be loaded: ' + (loaded.message || 'the server did not answer.'),
          [loaded.rows ? button('Continue', () => logsPage.more('continue')) : button('Try again', () => logsPage.load({...r}))]);
      default:
        return null;
    }
  }

  function banner() {
    if (!ui.lines) return;
    const lines = [healthLine, reading ? null : loadLine]; // its Continue waits while a read goes on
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
    loadLine = null;
    reading = false;
    banner();
    status('', [button('Stop', () => logsDB.stopLoad())]);
  });

  // Continue or an added session began to read: Stop keeps what has arrived.
  logsPage.on('reading', () => {
    if (!ui.form) return;
    reading = true;
    banner();
    status('', [button('Stop', () => logsDB.stopLoad())]);
  });

  // A session that another part added (the chat, Failed commands) is a source of
  // the rows from now on, so the Sources control names it and keeps it chosen.
  logsPage.on('rows', () => {
    if (!ui.form) return;
    const loaded = logsDB.state.range;
    if (range && loaded && !sameSources(sourcesOf(loaded), sourcesOf(range))) {
      range = {...range, ...sourcesOf(loaded)};
      showSources(range);
    }
    if (!ui.said.classList.contains('error')) status('');
    loadLine = lineOf(logsDB.state);
    reading = false;
    banner();
  });

  logsPage.on('info', health);

  // What logs-range-tools.js needs: whether Follow fits the range, taking its end
  // away, the address of the range, and the line under the fields.
  window.logsListParts = Object.freeze({...window.logsListParts, range: Object.freeze({
    followable: () => followable(range),
    followStarted() {
      if (!range) return;
      range.to = null; // Follow takes the end away and keeps the start
      ui.to.value = '';
    },
    query,
    status
  })});

  logsPage.register('range', {
    open(area, frame) {
      if (!ui.form) {
        build(area);
        ui.lines = el('div', {class: 'logs-yellow-lines', 'aria-live': 'polite'});
        frame.querySelector('[data-area="banner"]').append(ui.lines);
        if (logsDB.state.range) showRange(logsDB.state.range);
        else showRange({...presetRange('day', {app: true, allSteps: false, steps: []})});
      }
      logsListParts.tools.open(frame);
      health(logsPage.info);
    },
    leave() {
      logsListParts.tools.leave();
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
