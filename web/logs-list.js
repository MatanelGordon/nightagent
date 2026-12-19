'use strict';

// The list of the Logs page (specification F1, F2, F4, sections 5 and 12): the
// filters with their counts, the rows newest first, and the details of a row
// with their buttons. The list is drawn from logsDB.page and holds only the rows
// that are seen, so 200,000 rows scroll like 20. A browser element cannot be
// higher than a few million pixels, so above CAP_PX a pixel of the scroll bar
// stands for more than a pixel of rows. Everything from a log goes into the page
// as text, never as HTML.
(() => {
  const CAP_PX = 4000000;
  const EXTRA = 60; // rows fetched beyond what is seen
  const SEARCH_MS = 250;
  const MINUTE = 60 * 1000;
  const HOUR = 60 * MINUTE;
  const AROUND_MS = 2 * MINUTE;
  const LAST_ROWS = 20; // of a session in which no command failed
  const RAW_LENGTH = 6000;
  const FIELDS_SHOWN = 4;
  const FIELD_CHARACTERS = 80;
  const LEVELS = ['error', 'warn', 'info', 'debug'];
  const PROBLEMS = ['error', 'warn'];
  const FAILED_OFFERED = ['step.failed', 'step.retrying', 'step.waiting'];
  const USEFUL = ['exit_code', 'attempts', 'cause', 'status', 'tool', 'duration_s', 'duration_ms', 'retry_at', 'file', 'path', 'model', 'calls', 'trigger'];
  const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];
  const PHONE = matchMedia('(max-width: 620px)');

  const ui = {};
  let filter = {};
  let count = 0; // rows of the view
  let generation = 0; // grows with each view; rows fetched for an older one are not drawn
  let block = {generation: -1, first: 0, rows: []}; // fetched rows by their place on the screen, newest first
  let fetching = null;
  let drawQueued = false;
  let rowHeight = 30;
  let active = 0; // the place of the row that the keyboard is on
  let focusWanted = false;
  let detailsFollow = false; // Up and Down while details are open move them along
  let selected = null; // the row whose details are open
  let note = null; // a sentence about the last action: {key, parts}
  let seenLoad = 0;
  let unseen = 0;
  let facets = {levels: {}, events: {}, runs: {}, steps: {}};
  let countsVersion = 0;
  let searchTimer = null;

  // ---- Small tools ------------------------------------------------------------

  function el(tag, props = {}, ...children) {
    const node = document.createElement(tag);
    for (const [key, value] of Object.entries(props)) {
      if (value === undefined || value === null || value === false) continue;
      if (key === 'class') node.className = value;
      else if (key.startsWith('on')) node.addEventListener(key.slice(2), value);
      else node.setAttribute(key, value === true ? '' : String(value));
    }
    node.append(...children.flat().filter(child => child !== null && child !== undefined && child !== false));
    return node;
  }

  const button = (label, onclick, kind = '') => el('button', {type: 'button', class: 'btn ' + kind, onclick}, label);
  const number = n => Number(n || 0).toLocaleString('en-US');
  const literal = text => "'" + String(text).replace(/'/g, "''") + "'";
  const stepName = step => String(step || '').replace(/\.md$/, '');
  const sameSet = (a = [], b = []) => a.length === b.length && a.every(item => b.includes(item));
  const isProblems = f => sameSet(f.levels, PROBLEMS) && Object.keys(tidy({...f, levels: []})).length === 0;
  const zone = () => logsDB.state.range?.zone || logsPage.info?.timezone || Intl.DateTimeFormat().resolvedOptions().timeZone;
  const clocks = new Map();

  function partsOf(ms) {
    const name = zone();
    if (!clocks.has(name)) {
      clocks.set(name, new Intl.DateTimeFormat('en-US', {timeZone: name, hourCycle: 'h23', year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit'}));
    }
    return Object.fromEntries(clocks.get(name).formatToParts(new Date(ms)).map(({type, value}) => [type, value]));
  }

  // 17 Dec 08:00, in NightAgent's timezone; with seconds: 17 Dec 08:00:05.
  function when(ms, seconds = false) {
    const p = partsOf(ms);
    return Number(p.day) + ' ' + MONTHS[p.month - 1] + ' ' + p.hour + ':' + p.minute + (seconds ? ':' + p.second : '');
  }

  // The time of a row in the list: 21:04:05, with the day when it is not the
  // day on which the range ends.
  function rowTime(time, lastDay) {
    const day = time.slice(0, 10);
    const clock = time.slice(11, 19);
    return day === lastDay ? clock : Number(day.slice(8, 10)) + ' ' + MONTHS[Number(day.slice(5, 7)) - 1] + ' ' + clock;
  }

  function lastDayOf() {
    const to = logsDB.state.range?.to;
    const p = partsOf(to === null || to === undefined ? Date.now() : Number(to) - 1);
    return p.year + '-' + p.month + '-' + p.day;
  }

  // A filter without its empty parts.
  function tidy(f) {
    const out = {};
    for (const [key, value] of Object.entries(f || {})) {
      if (Array.isArray(value) ? value.length : value !== '' && value !== null && value !== undefined) out[key] = value;
    }
    return out;
  }

  function setFilter(next) {
    return logsPage.setFilter(tidy(next)).catch(error => {
      said('The filter could not be used: ' + error.message);
      return {count};
    });
  }

  function said(text, buttons = [], key = JSON.stringify(tidy(filter))) {
    note = text ? {key, parts: [el('span', {}, text), ...buttons]} : null;
    showNote();
  }

  // ---- The filters --------------------------------------------------------------

  function build(area) {
    ui.search = el('input', {type: 'search', 'aria-label': 'Search the rows', placeholder: 'Search…', 'data-log': 'search', oninput: searched});
    ui.problems = el('button', {type: 'button', class: 'logs-chip', 'aria-pressed': 'false', onclick: () => setFilter({...filter, levels: sameSet(filter.levels, PROBLEMS) ? [] : PROBLEMS})}, 'Problems');
    ui.levels = LEVELS.map(level => el('button', {type: 'button', class: 'logs-chip', 'aria-pressed': 'false', 'data-level': level, onclick: () => toggleLevel(level)}));
    ui.eventsLabel = el('summary', {}, 'Events');
    ui.eventsBox = el('fieldset', {onchange: eventsChosen});
    ui.events = el('details', {class: 'logs-pop logs-events', ontoggle: () => ui.events.open && fillEvents()}, ui.eventsLabel, el('div', {class: 'logs-pop-body'}, ui.eventsBox));
    ui.events.addEventListener('keydown', event => {
      if (event.key !== 'Escape' || !ui.events.open) return;
      event.stopPropagation();
      ui.events.open = false;
      ui.eventsLabel.focus();
    });
    ui.run = el('select', {'aria-label': 'Run', 'data-log': 'run', onchange: () => setFilter({...filter, run: ui.run.value, step: ''})});
    ui.step = el('select', {'aria-label': 'Step', 'data-log': 'step', onchange: stepChosen});
    ui.clear = button('Clear filters', () => setFilter({}));
    const filters = el('div', {class: 'logs-filters'}, ui.search, el('div', {class: 'logs-chips'}, ui.problems, ...ui.levels), ui.events, ui.run, ui.step,
      button('Show as SQL', () => logsPage.openSql(logsDB.sqlOf(filter), {run: filter.run})), ui.clear);
    ui.note = el('div', {class: 'logs-note', role: 'status'});
    ui.viewport = el('div', {class: 'logs-viewport', role: 'rowgroup', onscroll: scrolled, onkeydown: keyed, onclick: clicked, onfocusin: focused});
    ui.rows = el('div', {class: 'logs-rows'});
    ui.space = el('div', {class: 'logs-space'}, ui.rows);
    ui.viewport.append(ui.space);
    ui.newest = el('button', {type: 'button', class: 'logs-newest', hidden: true, onclick: () => goTo(0, true)});
    ui.grid = el('div', {class: 'logs-grid', role: 'grid', 'aria-label': 'Rows of the log', 'aria-rowcount': '1', 'aria-readonly': 'true'},
      el('div', {class: 'logs-head', role: 'row', 'aria-rowindex': '1'}, ['Time', 'Level', 'Event', 'Step', 'Message'].map(name => el('span', {role: 'columnheader'}, name))),
      ui.viewport, ui.newest);
    ui.empty = el('div', {class: 'logs-empty', role: 'status', hidden: true});
    ui.details = el('section', {class: 'logs-details', 'aria-label': 'Details of the row', tabindex: '-1', hidden: true, onkeydown: detailsKeyed});
    area.replaceChildren(filters, ui.note, ui.grid, ui.empty, ui.details);
    document.addEventListener('click', event => {
      if (ui.events.open && !ui.events.contains(event.target)) ui.events.open = false;
    });
    new ResizeObserver(() => { measure(); layout(); }).observe(ui.viewport);
    PHONE.addEventListener('change', () => { measure(); layout(); });
  }

  function searched() {
    clearTimeout(searchTimer);
    searchTimer = setTimeout(() => setFilter({...filter, text: ui.search.value}), SEARCH_MS);
  }

  function toggleLevel(level) {
    const levels = new Set(filter.levels || []);
    if (levels.has(level)) levels.delete(level);
    else levels.add(level);
    setFilter({...filter, levels: LEVELS.filter(item => levels.has(item))});
  }

  function stepChosen() {
    const [run, ...rest] = ui.step.value.split('/');
    setFilter({...filter, run: ui.step.value ? run : filter.run, step: rest.join('/')});
  }

  function eventsChosen() {
    setFilter({...filter, events: [...ui.eventsBox.querySelectorAll('input:checked')].map(box => box.value)});
  }

  const meaningOf = name => registry().get(name)?.meaning || '';

  function registry() {
    const events = logsPage.info?.events || [];
    if (registry.list !== events) registry.map = new Map(events.map(item => [item.name, item]));
    registry.list = events;
    return registry.map;
  }

  async function fillEvents() {
    const version = countsVersion;
    const answer = await logsDB.counts({...filter, events: []}).catch(() => null);
    if (!answer || version !== countsVersion || !ui.events.open) return;
    const chosen = new Set(filter.events || []);
    const names = [...new Set([...Object.keys(answer.events), ...chosen])].sort((a, b) => (answer.events[b] || 0) - (answer.events[a] || 0) || a.localeCompare(b));
    ui.eventsBox.replaceChildren(el('legend', {}, 'Only these events'), ...names.map(name => el('label', {class: 'logs-check'},
      el('input', {type: 'checkbox', value: name, checked: chosen.has(name)}),
      el('span', {}, name, ' ', el('small', {class: 'subtle'}, meaningOf(name))), el('span', {class: 'logs-count'}, number(answer.events[name])))));
  }

  // The counts of the chips and menus. Each counts the rows of the filter
  // without its own part, so it says what choosing it would give.
  async function refreshCounts() {
    const version = ++countsVersion;
    if (!logsDB.state.load || logsDB.state.loading) return;
    const [levels, places] = await Promise.all([logsDB.counts({...filter, levels: []}), logsDB.counts({...filter, run: '', step: ''})]).catch(() => [null, null]);
    if (version !== countsVersion || !levels || !places) return;
    facets = {levels: levels.levels, runs: places.runs, steps: places.steps};
    controls();
    if (ui.events.open) fillEvents();
  }

  // The controls show the filter, also one that another part set.
  function controls() {
    if (document.activeElement !== ui.search) ui.search.value = filter.text || '';
    ui.problems.setAttribute('aria-pressed', String(sameSet(filter.levels, PROBLEMS)));
    for (const chip of ui.levels) {
      const level = chip.dataset.level;
      chip.setAttribute('aria-pressed', String((filter.levels || []).includes(level)));
      chip.replaceChildren(level + ' ', el('b', {}, number(facets.levels[level])));
    }
    ui.eventsLabel.textContent = filter.events?.length ? 'Events: ' + filter.events.length : 'Events';
    const runs = Object.keys(facets.runs).sort().reverse();
    if (filter.run && !runs.includes(filter.run)) runs.unshift(filter.run);
    ui.run.replaceChildren(el('option', {value: ''}, 'All runs'), ...runs.map(run => el('option', {value: run}, run + ' (' + number(facets.runs[run]) + ')')));
    ui.run.value = filter.run || '';
    const steps = Object.keys(facets.steps).filter(key => !filter.run || key.startsWith(filter.run + '/')).sort();
    const current = filter.run && filter.step ? filter.run + '/' + filter.step : '';
    if (current && !steps.includes(current)) steps.unshift(current);
    ui.step.replaceChildren(el('option', {value: ''}, 'All steps'), ...steps.map(key => {
      const [run, ...rest] = key.split('/');
      return el('option', {value: key}, stepName(rest.join('/')) + (filter.run ? '' : ' · ' + run) + ' (' + number(facets.steps[key]) + ')');
    }));
    ui.step.value = current;
    ui.clear.hidden = !Object.keys(tidy(filter)).length;
    showNote();
  }

  // The sentence of the last action, and the parts of the filter that have no control.
  function showNote() {
    const parts = note && note.key === JSON.stringify(tidy(filter)) ? [...note.parts] : [];
    if (filter.from || filter.to) {
      parts.push(el('span', {}, 'Rows from ' + when(filter.from, true) + ' to ' + when(filter.to, true) + '.'),
        button('All times', () => setFilter({...filter, from: '', to: ''})));
    }
    if (filter.sql && !(note && note.key === JSON.stringify(tidy(filter)))) {
      parts.push(el('span', {}, 'Only the rows of a query.'), button('All rows', () => setFilter({...filter, sql: ''})));
    }
    ui.note.replaceChildren(...parts);
  }

  // ---- The rows ---------------------------------------------------------------------

  function measure() {
    rowHeight = parseFloat(getComputedStyle(ui.grid).getPropertyValue('--logs-row')) || rowHeight;
  }

  function heights() {
    const virtual = count * rowHeight;
    return {virtual, height: Math.min(virtual, CAP_PX), view: ui.viewport.clientHeight};
  }

  // The place of the row at a scroll position, with its fraction, and back.
  function placeAt(top) {
    const {virtual, height, view} = heights();
    const scroll = height - view;
    return scroll > 0 ? top * (virtual - view) / scroll / rowHeight : 0;
  }

  function topOf(place) {
    const {virtual, height, view} = heights();
    const total = virtual - view;
    return total > 0 ? Math.max(0, Math.min(height - view, place * rowHeight * (height - view) / total)) : 0;
  }

  function layout() {
    if (!ui.grid) return;
    const state = logsDB.state;
    let empty = null;
    if (state.loading && !count) empty = [el('h3', {}, 'Loading…')];
    else if (!state.load) empty = [el('h3', {}, 'Nothing is loaded yet.')];
    else if (!state.rows) empty = noRecords();
    else if (!count && isProblems(filter)) empty = [el('h3', {}, 'No problems in this range'), button('Show everything', () => setFilter({}))];
    else if (!count) empty = [el('h3', {}, 'No rows match'), button('Clear filters', () => setFilter({}))];
    ui.grid.hidden = !!empty;
    if (empty) ui.rows.replaceChildren();
    ui.empty.hidden = !empty;
    ui.empty.replaceChildren(...(empty || []));
    ui.grid.setAttribute('aria-rowcount', String(count + 1));
    ui.space.style.height = heights().height + 'px';
    delete ui.viewport.dataset.drawn; // until the next draw
    queueDraw();
  }

  // F1: nothing in the range, the time of the newest record and a way to it.
  function noRecords() {
    const range = logsDB.state.range || {};
    const from = Number(range.from);
    const to = range.to === null || range.to === undefined ? Date.now() : Number(range.to);
    const parts = [el('h3', {}, Number.isFinite(from) && Number.isFinite(to) ? 'No records between ' + when(from) + ' and ' + when(to) + '.' : 'No records in this range.')];
    const newest = Date.parse(logsPage.info?.log?.newest);
    if (Number.isFinite(newest)) {
      parts.push(el('p', {}, 'The newest record is from ' + when(newest, true) + '.'),
        button('Load around it', () => logsPage.load({from: newest - HOUR, to: newest + HOUR, app: !!range.app, steps: range.steps || [], allSteps: !!range.allSteps, preset: 'custom'})));
    }
    return parts;
  }

  function queueDraw() {
    if (drawQueued) return;
    drawQueued = true;
    requestAnimationFrame(draw);
  }

  function draw() {
    drawQueued = false;
    if (!ui.viewport || ui.grid.hidden) {
      if (ui.viewport) ui.viewport.dataset.drawn = String(Math.round(ui.viewport.scrollTop));
      return;
    }
    const top = ui.viewport.scrollTop;
    const place = placeAt(top);
    const first = Math.min(Math.floor(place), Math.max(0, count - 1));
    const offset = (place - first) * rowHeight;
    const last = Math.min(count, first + Math.ceil((ui.viewport.clientHeight + offset) / rowHeight) + 1);
    if (block.generation !== generation || first < block.first || last > block.first + block.rows.length) {
      delete ui.viewport.dataset.drawn; // the rows on the screen are not those of this place yet
      fetchRows(first, last);
      return;
    }
    render(first, last, top - offset);
    ui.viewport.dataset.drawn = String(Math.round(top));
  }

  // One page of the view at a time. Places on the screen count from the newest
  // row; the view counts from the oldest.
  async function fetchRows(first, last) {
    if (fetching) return;
    const from = Math.max(0, first - EXTRA);
    const to = Math.min(count, last + EXTRA);
    const version = generation;
    fetching = logsDB.page(count - to, to - from).catch(() => null);
    const rows = await fetching;
    fetching = null;
    if (version === generation && rows) block = {generation: version, first: from, rows: rows.reverse()};
    if (version === generation) queueDraw();
  }

  // Draws the rows first to last at top. A row that stays keeps its element, so
  // a row with the focus keeps it.
  function render(first, last, top) {
    const lastDay = lastDayOf();
    const wanted = [];
    const kept = new Map([...ui.rows.children].map(node => [node.dataset.id, node]));
    for (let place = first; place < last; place++) {
      const row = block.rows[place - block.first];
      const node = kept.get(String(row.id)) || rowNode(row, lastDay);
      node.setAttribute('aria-rowindex', String(place + 2));
      node.setAttribute('aria-selected', String(selected?.id === row.id));
      node.tabIndex = place === active ? 0 : -1;
      wanted.push(node);
    }
    if (!wanted.some(node => node.tabIndex === 0) && wanted.length) wanted[0].tabIndex = 0;
    const keep = new Set(wanted);
    for (const node of [...ui.rows.children]) if (!keep.has(node)) node.remove();
    wanted.forEach((node, i) => { if (ui.rows.children[i] !== node) ui.rows.insertBefore(node, ui.rows.children[i] || null); });
    ui.rows.style.transform = 'translateY(' + top + 'px)';
    if (focusWanted) {
      const target = wanted[active - first];
      if (target) {
        focusWanted = false;
        target.focus({preventScroll: true});
        if (detailsFollow) {
          detailsFollow = false;
          open(block.rows[active - block.first]);
        }
      }
    }
  }

  // The most useful fields of a row as name=value.
  function fieldsOf(row) {
    const data = row.data && typeof row.data === 'object' ? row.data : {};
    const names = [...USEFUL.filter(name => name in data), ...Object.keys(data).filter(name => !USEFUL.includes(name))]
      .filter(name => !['last_lines', 'err', 'message'].includes(name) && data[name] !== null && typeof data[name] !== 'object');
    return names.slice(0, FIELDS_SHOWN).map(name => {
      const value = String(data[name]);
      return name + '=' + (value.length > FIELD_CHARACTERS ? value.slice(0, FIELD_CHARACTERS) + '…' : value);
    }).join(' ');
  }

  function rowNode(row, lastDay) {
    const fields = fieldsOf(row);
    return el('div', {role: 'row', class: 'logs-row level-' + row.level, 'data-id': row.id, tabindex: '-1'},
      el('span', {role: 'gridcell', class: 'logs-time', title: row.exact === 0 ? 'The time is estimated' : null}, (row.exact === 0 ? '≈ ' : '') + rowTime(row.time, lastDay)),
      el('span', {role: 'gridcell', class: 'logs-level'}, String(row.level).toUpperCase()),
      el('span', {role: 'gridcell', class: 'logs-event'}, row.event),
      el('span', {role: 'gridcell', class: 'logs-step'}, stepName(row.step) || row.schedule || ''),
      el('span', {role: 'gridcell', class: 'logs-message'}, row.message, fields ? el('span', {class: 'logs-fields'}, fields) : null));
  }

  const rowAt = place => block.generation === generation ? block.rows[place - block.first] : undefined;
  const placeOf = node => Number(node.getAttribute('aria-rowindex')) - 2;

  // Moves the keyboard to a place and scrolls it into the view.
  function goTo(place, focus) {
    if (!count) return;
    active = Math.max(0, Math.min(count - 1, place));
    const now = placeAt(ui.viewport.scrollTop);
    const seen = ui.viewport.clientHeight / rowHeight;
    let top = ui.viewport.scrollTop;
    if (active < now || active === 0) top = topOf(active);
    else if (active + 1 > now + seen) top = topOf(active + 1 - seen);
    focusWanted = focus;
    if (Math.round(top) !== Math.round(ui.viewport.scrollTop)) ui.viewport.scrollTop = top;
    queueDraw();
  }

  function scrolled() {
    if (ui.viewport.scrollTop < rowHeight / 2 && unseen) {
      unseen = 0;
      ui.newest.hidden = true;
    }
    queueDraw();
  }

  function keyed(event) {
    const node = event.target.closest?.('[role=row][data-id]');
    if (!node || event.altKey || event.ctrlKey || event.metaKey) return;
    const place = placeOf(node);
    const page = Math.max(1, Math.floor(ui.viewport.clientHeight / rowHeight) - 1);
    const target = {ArrowDown: place + 1, ArrowUp: place - 1, Home: 0, End: count - 1, PageDown: place + page, PageUp: place - page}[event.key];
    if (target !== undefined) {
      event.preventDefault();
      detailsFollow = !!selected;
      goTo(target, true);
    } else if (event.key === 'Enter' || event.key === ' ') {
      event.preventDefault();
      const row = rowAt(place);
      if (row) open(row);
    } else if (event.key === 'Escape' && selected) {
      event.preventDefault();
      close();
    }
  }

  function clicked(event) {
    const node = event.target.closest('[role=row][data-id]');
    if (!node) return;
    active = placeOf(node);
    const row = rowAt(active);
    if (row) open(row);
  }

  function focused(event) {
    const node = event.target.closest?.('[role=row][data-id]');
    if (node) active = placeOf(node);
  }

  // ---- What the frame says ------------------------------------------------------

  // A new view: the rows are fetched again, and the open row is looked for.
  async function viewChanged(keepPlace) {
    generation++;
    block = {generation: -1, first: 0, rows: []};
    let place = 0;
    const anchor = keepPlace ? keepPlace.id : selected?.id;
    if (anchor !== undefined && count) {
      const found = await logsDB.place(anchor).catch(() => -1);
      if (found >= 0) place = count - 1 - found;
    }
    if (keepPlace && count) {
      layout();
      if (keepPlace.top) place = 0;
      else unseenGrew(place - keepPlace.place);
      ui.viewport.scrollTop = keepPlace.top ? 0 : topOf(place + keepPlace.fraction);
      return;
    }
    layout();
    goTo(place, false);
  }

  function unseenGrew(more) {
    if (more <= 0) return;
    unseen += more;
    ui.newest.textContent = number(unseen) + (unseen === 1 ? ' newer row' : ' newer rows') + ' ↑';
    ui.newest.hidden = false;
  }

  logsPage.on('load', () => {
    count = 0;
    generation++;
    close(false);
    note = null;
    unseen = 0;
    if (ui.newest) ui.newest.hidden = true;
    layout();
  });

  logsPage.on('rows', () => {
    if (!ui.grid) return;
    const state = logsDB.state;
    const fresh = state.load !== seenLoad;
    seenLoad = state.load;
    const top = ui.viewport.scrollTop < rowHeight / 2;
    const at = placeAt(ui.viewport.scrollTop);
    const anchor = !fresh && count ? rowAt(Math.floor(at)) : null;
    count = state.shown;
    if (fresh) {
      active = 0;
      ui.viewport.scrollTop = 0;
      const stale = tidy({...filter, from: '', to: '', sql: ''});
      if (Object.keys(tidy(filter)).length !== Object.keys(stale).length) setFilter(stale);
      viewChanged(null);
    } else {
      viewChanged(anchor ? {id: anchor.id, place: Math.floor(at), fraction: at - Math.floor(at), top} : null);
    }
    refreshCounts();
  });

  logsPage.on('filter', ({filter: next, count: shown}) => {
    filter = tidy(next);
    count = shown;
    if (!ui.grid) return;
    unseen = 0;
    ui.newest.hidden = true;
    controls();
    viewChanged(null);
    refreshCounts();
    if (selected) hidden(selected);
  });

  logsPage.on('info', () => {
    if (ui.grid && logsDB.state.load && !logsDB.state.rows) layout();
  });

  // ---- The details ----------------------------------------------------------------

  async function open(row) {
    if (!row) return;
    selected = row;
    for (const node of ui.rows.children) node.setAttribute('aria-selected', String(node.dataset.id === String(row.id)));
    ui.details.replaceChildren(...details(row));
    ui.details.hidden = false;
    if (PHONE.matches) ui.details.querySelector('.logs-back').focus();
    else ui.details.scrollIntoView?.({block: 'nearest'});
    hidden(row);
    const info = await stepOf(row);
    if (selected !== row || !info) return;
    ui.details.querySelector('.logs-step-said')?.replaceChildren(...stepSaid(row, info));
  }

  function close(focus = true) {
    if (!selected) return;
    selected = null;
    if (!ui.details) return;
    ui.details.hidden = true;
    ui.details.replaceChildren();
    for (const node of ui.rows.children) node.setAttribute('aria-selected', 'false');
    if (focus) goTo(active, true);
  }

  function detailsKeyed(event) {
    if (event.key !== 'Escape') return;
    event.preventDefault();
    event.stopPropagation();
    close();
  }

  // The open row may be hidden by the filter; the details then say so.
  async function hidden(row) {
    const place = await logsDB.place(row.id).catch(() => -1);
    const line = ui.details.querySelector('.logs-hidden');
    if (!line || selected !== row) return;
    line.replaceChildren(...(place < 0 ? [el('span', {}, 'The current filter hides this row.'), button('Clear filters', () => setFilter({}))] : []));
    line.hidden = place >= 0;
  }

  function details(row) {
    const event = registry().get(row.event);
    const data = row.data && typeof row.data === 'object' ? row.data : {};
    const session = String(row.ref || '').startsWith('s:');
    const meanings = new Map((event?.fields || []).map(field => [field.name, field.meaning]));
    const facts = [['Time', row.time + (row.exact === 0 ? ' (estimated)' : '')], ['Level', row.level], ['Event', row.event], ['Run', row.run], ['Step', row.step],
      ['Schedule', row.schedule], ['Written by', row.src], ['Repeats', row.repeats ? number(1 + row.repeats) + ' times' : ''], ['Row', '#' + row.id]];
    const list = el('dl', {class: 'meta'});
    for (const [name, value] of facts) if (value) list.append(el('dt', {}, name), el('dd', {}, String(value)));
    for (const [name, value] of Object.entries(data)) {
      const shown = Array.isArray(value) ? el('pre', {}, value.map(String).join('\n')) : value !== null && typeof value === 'object' ? el('pre', {}, JSON.stringify(value, null, 2)) : String(value);
      list.append(el('dt', {title: meanings.get(name) || null}, name), el('dd', {}, shown));
    }
    const hint = hintOf(event, data);
    const steps = row.run && row.step;
    const parts = [
      el('div', {class: 'logs-details-bar'}, el('button', {type: 'button', class: 'btn logs-back', onclick: () => close()}, '← Back'),
        el('h2', {}, row.event + ' · ' + (row.exact === 0 ? '≈ ' : '') + row.time.slice(11)),
        el('button', {type: 'button', class: 'logs-close', 'aria-label': 'Close details', onclick: () => close()}, '×')),
      el('p', {class: 'logs-hidden logs-said', hidden: true}),
      event?.meaning ? el('p', {}, event.meaning) : null,
      row.event === 'session.tool_failed' && data.input ? el('p', {}, 'The command: ', el('code', {}, String(data.input))) : null,
      el('p', {}, row.message),
      row.exact === 0 ? el('p', {class: 'logs-said'}, '≈ The time of this row is estimated. Its session line has no time of its own, because it was written before NightAgent kept times, or the .times file of the step is missing or damaged. It is placed between the start of its attempt and the next line with a time.') : null,
      hint ? el('p', {class: 'logs-hint'}, 'What to do: ' + hint) : null,
      steps ? el('div', {class: 'logs-step-said'}) : null,
      list,
      el('div', {class: 'actions'},
        button('Only this event', () => narrow({...filter, events: [row.event]})),
        row.run ? button('Only this run', () => narrow({...filter, run: row.run, step: ''})) : null,
        steps ? button('Only this step', () => narrow({...filter, run: row.run, step: row.step})) : null,
        button('Around this moment', () => narrow({from: row.ts - AROUND_MS, to: row.ts + AROUND_MS + 1})),
        session ? button('Full text', () => raw(row, 'text', 0)) : null,
        session ? button('Raw line', () => raw(row, 'line', 0)) : null,
        button('Copy as JSON', () => copy(row)),
        button('Ask about this', () => {
          if (PHONE.matches) close(false);
          logsPage.ask('What happened in row #' + row.id + ' (' + row.event + (row.step ? ' of ' + stepName(row.step) : '') + ' at ' + row.time.slice(0, 19) + ')?');
        }),
        steps ? el('a', {class: 'btn', href: '#step/' + encodeURIComponent(row.run) + '/' + encodeURIComponent(row.step)}, 'Open step') : null,
        steps && FAILED_OFFERED.includes(row.event) ? button('Failed commands of this step', () => failedCommands(row)) : null),
      el('div', {class: 'logs-copied', role: 'status'}),
      el('div', {class: 'logs-raw'})
    ];
    return parts;
  }

  // A filter from the details. On a phone the details cover the list, so they close.
  async function narrow(next) {
    await setFilter(next);
    if (PHONE.matches) close();
  }

  // The hint of the registry, or the one for a field of this row, such as cause=cutoff.
  function hintOf(event, data) {
    if (!event) return '';
    if (event.hint) return event.hint;
    for (const [key, text] of Object.entries(event.hints || {})) {
      const [name, value] = key.split('=');
      if (String(data[name]) === value) return text;
    }
    return '';
  }

  async function stepOf(row) {
    if (!row.run || !row.step) return null;
    const answer = await logsDB.query('select status, session, started, finished from steps where run = ' + literal(row.run) + ' and step = ' + literal(row.step), {owner: 'list', limit: 1}).catch(() => null);
    const [status, session, started, finished] = answer?.rows[0] || [];
    return answer?.rows.length ? {status, session, started, finished} : null;
  }

  // What happened to the session, from the step's state in run.json when the app has it.
  function sessionText(row, session) {
    const output = typeof findRun === 'function' ? findRun(row.run)?.steps?.find(step => step.name === row.step)?.output : null;
    const at = Date.parse(output?.at);
    const date = Number.isFinite(at) ? ' (' + when(at) + ')' : '';
    if (session === 'removed' || output?.state === 'removed') {
      return 'The session of this step is gone: ' + (output?.keep_days ? 'Removed after ' + output.keep_days + (output.keep_days === 1 ? ' day' : ' days') + date + '.' : 'it was removed' + date + '.');
    }
    if (session === 'cut' || output?.state === 'cut') {
      return 'The session of this step was cut: ' + (output?.limit_mb ? 'Stored up to ' + number(output.limit_mb) + ' MB' + date + '.' : 'it reached its limit' + date + '.');
    }
    if (session === 'none') return 'This step has no session.';
    return '';
  }

  function stepSaid(row, info) {
    const parts = [];
    const text = sessionText(row, info.session);
    if (text) parts.push(el('p', {class: 'logs-said'}, text));
    const from = Number(logsDB.state.range?.from);
    if (Number.isFinite(info.started) && info.started < from) {
      parts.push(el('p', {class: 'logs-said'}, 'This step began before the range, at ' + when(info.started) + '. ',
        button('Load the whole step', () => wholeStep(row, info))));
    }
    return parts;
  }

  // The range of F2: a minute before the step began to a minute after it ended.
  async function wholeStep(row, info) {
    const to = Number.isFinite(info.finished) && info.finished ? info.finished + MINUTE : Date.now();
    const result = await logsPage.load({from: info.started - MINUTE, to, app: true, steps: [row.run + '/' + row.step], allSteps: false, preset: 'custom'});
    if (result.reason !== 'replaced') await setFilter({run: row.run, step: row.step});
  }

  // F1: the session of the step, added when it is not loaded, and only its
  // failed commands; or, when none failed, its last rows.
  async function failedCommands(row) {
    const source = row.run + '/' + row.step;
    const state = logsDB.state;
    close(false);
    let session = (await stepOf(row))?.session;
    if (session !== 'removed' && session !== 'none' && !state.range?.allSteps && !(state.sources || []).includes(source)) {
      said('Adding the session of ' + stepName(row.step) + '…');
      const added = await logsPage.addStep(row.run, row.step);
      if (added.reason === 'replaced') return;
      session = added.session ?? session;
    }
    const gone = sessionText(row, session);
    if (session === 'removed' || session === 'none' || /^The session of this step is gone/.test(gone)) {
      said(gone || 'This step has no session.');
      goTo(active, true);
      return;
    }
    const failed = {run: row.run, step: row.step, events: ['session.tool_failed']};
    const answer = await setFilter(failed);
    const after = session === 'cut' ? ' ' + gone : '';
    if (answer.count) {
      said((answer.count === 1 ? 'The command that failed' : 'The ' + number(answer.count) + ' commands that failed') + ' in the session of ' + stepName(row.step) + '.' + after, [], JSON.stringify(tidy(failed)));
    } else {
      const last = {run: row.run, step: row.step, sql: 'select id from logs where run = ' + literal(row.run) + ' and step = ' + literal(row.step) + " and area = 'session' order by ts desc, id desc limit " + LAST_ROWS};
      await setFilter(last);
      said('No command failed in this session. Its last ' + LAST_ROWS + ' rows are shown instead.' + after, [], JSON.stringify(tidy(last)));
    }
    goTo(0, true);
  }

  async function copy(row) {
    const text = JSON.stringify({id: row.id, ts: row.ts, time: row.time, level: row.level, event: row.event, run: row.run, step: row.step, schedule: row.schedule,
      message: row.message, src: row.src, repeats: row.repeats, data: row.data, exact: row.exact, bytes: row.bytes, ref: row.ref}, null, 2);
    const line = ui.details.querySelector('.logs-copied');
    try {
      await navigator.clipboard.writeText(text);
      line.replaceChildren('Copied.');
    } catch {
      line.replaceChildren(el('p', {}, 'The browser did not allow copying. Select it here:'), el('pre', {class: 'logs-text'}, text));
    }
  }

  // The full text or the original line of a session row, in parts.
  async function raw(row, view, offset) {
    const box = ui.details.querySelector('.logs-raw');
    const address = 'api/logs/raw?' + new URLSearchParams({ref: row.ref, view, offset: String(offset), length: String(RAW_LENGTH)});
    let answer;
    try {
      const response = await fetch(address, {cache: 'no-store'});
      answer = await response.json().catch(() => ({}));
      if (!response.ok) throw new Error(response.status === 404 ? 'The file of this row has been removed.' : answer.error || 'The server answered ' + response.status + '.');
    } catch (error) {
      if (selected === row) box.replaceChildren(el('p', {class: 'logs-said'}, error.message));
      return;
    }
    if (selected !== row) return;
    const text = offset && box.dataset.view === view ? box.querySelector('pre') : el('pre', {class: 'logs-text', tabindex: '0', 'aria-label': view === 'line' ? 'Raw line' : 'Full text'});
    text.append(answer.text);
    box.dataset.view = view;
    const more = answer.next ? button('More', () => raw(row, view, answer.next)) : null;
    box.replaceChildren(text, el('div', {class: 'actions'}, more,
      el('a', {class: 'btn', href: 'api/logs/raw?' + new URLSearchParams({ref: row.ref, view, download: '1'}), download: ''}, 'Download all'),
      el('small', {class: 'subtle'}, number(Math.min(text.textContent.length, answer.total)) + ' of ' + number(answer.total) + ' characters')));
  }

  // A row asked for by another part, such as a link of the chat or a row of a query.
  async function showRow(id) {
    const row = await logsDB.row(id).catch(() => null);
    if (!row) return;
    const found = await logsDB.place(id).catch(() => -1);
    if (found >= 0) goTo(count - 1 - found, !PHONE.matches);
    open(row);
  }

  logsPage.register('list', {
    open(area) {
      if (!ui.grid) {
        build(area);
        filter = {};
        seenLoad = logsDB.state.load;
        count = logsDB.state.shown || 0;
        controls();
        refreshCounts();
      }
      measure();
      layout();
    },
    leave() {
      if (ui.events) ui.events.open = false;
    },
    show(input) {
      if (input?.id !== undefined) showRow(input.id);
    },
    stop: () => Promise.resolve()
  });
})();
