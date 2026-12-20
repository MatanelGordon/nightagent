'use strict';

// The filters above the Logs list (specification F1, F4): the search, the level
// chips with their counts, the event menu with counts and meanings, the run and
// step menus, Show as SQL and Clear filters, and the line under them that says
// what the last action did. The list (logs-list.js) owns the filter; this file
// shows it and asks for a new one. Part of logsListParts; see logs-list-common.js.
(() => {
  const {el, button, number, stepName, sameSet, tidy, when, registry} = logsListParts.common;
  const SEARCH_MS = 250;
  const LEVELS = ['error', 'warn', 'info', 'debug'];
  const PROBLEMS = ['error', 'warn'];

  // Problems alone, and nothing else.
  const isProblems = filter => sameSet(filter.levels, PROBLEMS) && Object.keys(tidy({...filter, levels: []})).length === 0;

  // list: {setFilter(next), applied()}. The list shows each new filter here with show().
  function create(list) {
    const ui = {};
    let filter = {};
    let note = null; // a sentence about the last action: {key, parts}
    let facets = {levels: {}, runs: {}, steps: {}};
    let countsVersion = 0;
    let searchTimer = null;

    function build() {
      ui.search = el('input', {type: 'search', 'aria-label': 'Search the rows', placeholder: 'Search…', 'data-log': 'search', oninput: searched,
        onkeydown: event => { if (event.key === 'Enter') search(); }});
      ui.problems = el('button', {type: 'button', class: 'logs-chip', 'aria-pressed': 'false', onclick: () => list.setFilter({...filter, levels: sameSet(filter.levels, PROBLEMS) ? [] : PROBLEMS})}, 'Problems');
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
      ui.run = el('select', {'aria-label': 'Run', 'data-log': 'run', onchange: () => list.setFilter({...filter, run: ui.run.value, step: ''})});
      ui.step = el('select', {'aria-label': 'Step', 'data-log': 'step', onchange: stepChosen});
      ui.clear = button('Clear filters', () => list.setFilter({}));
      const filters = el('div', {class: 'logs-filters'}, ui.search, el('div', {class: 'logs-chips'}, ui.problems, ...ui.levels), ui.events, ui.run, ui.step,
        button('Show as SQL', showSql), ui.clear);
      ui.note = el('div', {class: 'logs-note', role: 'status'});
      document.addEventListener('click', event => {
        if (ui.events.open && !ui.events.contains(event.target)) ui.events.open = false;
      });
      showNote();
      return [filters, ui.note];
    }

    function searched() {
      clearTimeout(searchTimer);
      searchTimer = setTimeout(search, SEARCH_MS);
    }

    // The search as typed, now: when typing rests, on Enter, and before Show as SQL.
    async function search() {
      clearTimeout(searchTimer);
      if (ui.search.value !== (filter.text || '')) await list.setFilter({...filter, text: ui.search.value});
    }

    // Show as SQL shows the filter that was asked for last, also when the list does not have it yet.
    async function showSql() {
      await search();
      await list.applied();
      logsPage.openSql(logsDB.sqlOf(filter)); // into the editor; the operator runs it
    }

    function toggleLevel(level) {
      const levels = new Set(filter.levels || []);
      if (levels.has(level)) levels.delete(level);
      else levels.add(level);
      list.setFilter({...filter, levels: LEVELS.filter(item => levels.has(item))});
    }

    function stepChosen() {
      const [run, ...rest] = ui.step.value.split('/');
      list.setFilter({...filter, run: ui.step.value ? run : filter.run, step: rest.join('/')});
    }

    function eventsChosen() {
      list.setFilter({...filter, events: [...ui.eventsBox.querySelectorAll('input:checked')].map(box => box.value)});
    }

    const meaningOf = name => registry().get(name)?.meaning || '';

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
      if (!ui.search) return;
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
          button('All times', () => list.setFilter({...filter, from: '', to: ''})));
      }
      if (filter.sql && !(note && note.key === JSON.stringify(tidy(filter)))) {
        parts.push(el('span', {}, 'Only the rows of a query.'), button('All rows', () => list.setFilter({...filter, sql: ''})));
      }
      ui.note?.replaceChildren(...parts);
    }

    // A sentence about the last action, for as long as the filter is the one it belongs to.
    function said(text, buttons = [], key = JSON.stringify(tidy(filter))) {
      note = text ? {key, parts: [el('span', {}, text), ...buttons]} : null;
      showNote();
    }

    return {
      build,
      show(next) {
        filter = next;
        controls();
      },
      refreshCounts,
      said,
      close() {
        if (ui.events) ui.events.open = false;
      }
    };
  }

  window.logsListParts = Object.freeze({...window.logsListParts, filters: Object.freeze({create, isProblems})});
})();
