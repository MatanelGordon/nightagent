'use strict';

// Follow and Download beside the title of the Logs page (specification F8, F9).
// Follow adds the rows behind the last ones every two seconds with the end of the
// range open; it waits while the tab is hidden or the page is not shown, and stops
// at the limit and when a range with an end is chosen. Download offers the rows of
// the list's filter, made in the browser, and the whole range or a run as ZIP,
// made by the server. Part of logsListParts; see logs-list-common.js.
(() => {
  const {el, number, wallOf} = logsListParts.common;
  const range = logsListParts.range;
  const MINUTE = 60 * 1000;
  const FOLLOW_MS = 2000;

  const ui = {};
  let listFilter = {}; // the filter of the list, for "These rows"
  let shown = false;
  let following = false;
  let followTimer = null;
  let followBusy = false;
  let opened = 0; // the opening of the Download menu that the runs as ZIP belong to

  // ---- Follow ---------------------------------------------------------------------

  function followButton() {
    if (!ui.follow) return;
    const offered = range.followable() && !!logsDB.state.load;
    ui.follow.disabled = !offered && !following;
    ui.follow.title = offered ? 'Add new rows every two seconds' : 'Follow works for a range that goes on until now';
    ui.follow.setAttribute('aria-pressed', String(following));
  }

  function setFollow(on) {
    following = on;
    if (on) range.followStarted();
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

  function build(tools) {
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

  // The menu opens at once with what needs no database. The runs as ZIP come when
  // the query of the runs has had its turn, which can wait behind a long query.
  async function menu(open) {
    ui.download.setAttribute('aria-expanded', String(open));
    const version = ++opened;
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
      const whole = range.query({...r, from: Number(r.from), to: r.to === null || r.to === undefined ? null : Number(r.to), steps: r.steps || []});
      items.push(el('div', {role: 'separator'}), link('The whole range as JSON lines', 'api/logs/download?format=jsonl&' + whole),
        link('The whole range as plain text', 'api/logs/download?format=text&' + whole));
    }
    ui.menu.replaceChildren(...items);
    ui.menu.hidden = false;
    ui.menu.querySelector('[role=menuitem]')?.focus();
    const ids = await runsOfRange();
    if (version !== opened || !ids.length) return;
    ui.menu.append(el('div', {role: 'separator'}), ...ids.map(id => link('Run ' + id + ' as ZIP', 'api/logs/download?run=' + encodeURIComponent(id))));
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
    range.status('Making the file…');
    try {
      const file = await logsDB.export(logsDB.sqlOf(listFilter), kind);
      const stamp = wallOf(Date.now()).replace(/[-:]/g, '').replace('T', '-');
      save(file.blob, 'nightagent-rows-' + stamp + (kind === 'csv' ? '.csv' : '.jsonl'));
      range.status(file.complete ? number(file.rows) + (file.rows === 1 ? ' row' : ' rows') + ' saved.' : 'The file stops at 200 MB, after ' + number(file.rows) + ' rows.');
    } catch (error) {
      range.status('The file could not be made: ' + error.message, [], true);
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

  logsPage.on('load', () => {
    if (following && !range.followable()) setFollow(false);
    followButton();
  });

  logsPage.on('rows', result => {
    if (result.reason === 'limit' && following) setFollow(false);
    followButton();
    if (following && !followTimer && !followBusy) followTimer = setTimeout(tick, FOLLOW_MS);
  });

  logsPage.on('filter', ({filter}) => { listFilter = filter || {}; });

  // The range part opens and leaves these with the page.
  window.logsListParts = Object.freeze({...window.logsListParts, tools: Object.freeze({
    open(frame) {
      shown = true;
      if (!ui.follow) build(frame.querySelector('[data-area="tools"]'));
      followButton();
      if (following && !followTimer && !followBusy) tick();
    },
    leave() {
      shown = false;
      menu(false);
    }
  })});
})();
