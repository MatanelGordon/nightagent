'use strict';

// The list of the Logs page (specification F1, F4, sections 5 and 12): the rows
// newest first, Up, Down, Home, End, Enter and Escape, and what the frame says
// about new rows and filters. The filters are in logs-list-filters.js and the
// details of a row in logs-list-details.js. The list is drawn from logsDB.page and
// holds only the rows that are seen, so 200,000 rows scroll like 20. A browser
// element cannot be higher than a few million pixels, so above CAP_PX a pixel of
// the scroll bar stands for more than a pixel of rows. Part of logsListParts; see
// logs-list-common.js. Everything from a log goes into the page as text.
(() => {
  const {MONTHS, PHONE, el, button, number, stepName, tidy, partsOf, when} = logsListParts.common;
  const CAP_PX = 4000000;
  const EXTRA = 60; // rows fetched beyond what is seen
  const MINUTE = 60 * 1000;
  const HOUR = 60 * MINUTE;
  const FIELDS_SHOWN = 4;
  const FIELD_CHARACTERS = 80;
  const USEFUL = ['exit_code', 'attempts', 'cause', 'status', 'tool', 'duration_s', 'duration_ms', 'retry_at', 'file', 'path', 'model', 'calls', 'trigger'];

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
  let seenLoad = 0;
  let unseen = 0;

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

  // Asks for a filter. applying holds the last one asked for until it is in the list.
  let applying = Promise.resolve();
  function setFilter(next) {
    applying = logsPage.setFilter(tidy(next)).catch(error => {
      filters.said('The filter could not be used: ' + error.message);
      return {count};
    });
    return applying;
  }

  // ---- The grid -------------------------------------------------------------------

  // The list is lower while details are open. The row the keyboard is on stays in
  // view and keeps the focus.
  function resized() {
    const focusedRow = !!document.activeElement?.closest?.('[role=row][data-id]') && ui.rows.contains(document.activeElement);
    measure();
    layout();
    if (focusedRow || details.selected()) goTo(active, focusedRow);
  }

  function build(area) {
    ui.viewport = el('div', {class: 'logs-viewport', role: 'rowgroup', onscroll: scrolled, onkeydown: keyed, onclick: clicked, onfocusin: focused});
    ui.rows = el('div', {class: 'logs-rows'});
    ui.space = el('div', {class: 'logs-space'}, ui.rows);
    ui.viewport.append(ui.space);
    ui.newest = el('button', {type: 'button', class: 'logs-newest', hidden: true, onclick: () => goTo(0, true)});
    ui.grid = el('div', {class: 'logs-grid', role: 'grid', 'aria-label': 'Rows of the log', 'aria-rowcount': '1', 'aria-readonly': 'true'},
      el('div', {class: 'logs-head', role: 'row', 'aria-rowindex': '1'}, ['Time', 'Level', 'Event', 'Step', 'Message'].map(name => el('span', {role: 'columnheader'}, name))),
      ui.viewport, ui.newest);
    ui.empty = el('div', {class: 'logs-empty', role: 'status', hidden: true});
    area.replaceChildren(...filters.build(), ui.grid, ui.empty, details.element);
    new ResizeObserver(resized).observe(ui.viewport);
    PHONE.addEventListener('change', () => { measure(); layout(); });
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
    else if (!count && logsListParts.filters.isProblems(filter)) empty = [el('h3', {}, 'No problems in this range'), button('Show everything', () => setFilter({}))];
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
      node.setAttribute('aria-selected', String(details.selected()?.id === row.id));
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
          details.open(block.rows[active - block.first]);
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
      detailsFollow = !!details.selected();
      goTo(target, true);
    } else if (event.key === 'Enter' || event.key === ' ') {
      event.preventDefault();
      const row = rowAt(place);
      if (row) details.open(row);
    } else if (event.key === 'Escape' && details.selected()) {
      event.preventDefault();
      details.close();
    }
  }

  function clicked(event) {
    const node = event.target.closest('[role=row][data-id]');
    if (!node) return;
    active = placeOf(node);
    const row = rowAt(active);
    if (row) details.open(row);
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
    const anchor = keepPlace ? keepPlace.id : details.selected()?.id;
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
    details.close(false);
    filters.said('');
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
      if (Object.keys(tidy(filter)).length !== Object.keys(stale).length) {
        filter = stale; // logsDB dropped them for the new rows; the counts below must not run the old query
        filters.show(filter);
        setFilter(stale);
      }
      viewChanged(null);
    } else {
      viewChanged(anchor ? {id: anchor.id, place: Math.floor(at), fraction: at - Math.floor(at), top} : null);
    }
    filters.refreshCounts();
  });

  logsPage.on('filter', ({filter: next, count: shown}) => {
    filter = tidy(next);
    count = shown;
    if (!ui.grid) return;
    unseen = 0;
    ui.newest.hidden = true;
    filters.show(filter);
    viewChanged(null);
    filters.refreshCounts();
    if (details.selected()) details.hidden(details.selected());
  });

  logsPage.on('info', () => {
    if (ui.grid && logsDB.state.load && !logsDB.state.rows) layout();
  });

  const filters = logsListParts.filters.create({setFilter, applied: () => applying});
  const details = logsListParts.details.create({
    filter: () => filter, setFilter, said: (...input) => filters.said(...input), goTo,
    active: () => active, count: () => count,
    markSelected(id) {
      for (const node of ui.rows?.children || []) node.setAttribute('aria-selected', String(id !== null && node.dataset.id === String(id)));
    }
  });

  logsPage.register('list', {
    open(area) {
      if (!ui.grid) {
        build(area);
        filter = {};
        seenLoad = logsDB.state.load;
        count = logsDB.state.shown || 0;
        filters.show(filter);
        filters.refreshCounts();
      }
      measure();
      layout();
    },
    leave() {
      filters.close();
    },
    show(input) {
      if (input?.id !== undefined) details.showRow(input.id);
    },
    stop: () => Promise.resolve()
  });
})();
