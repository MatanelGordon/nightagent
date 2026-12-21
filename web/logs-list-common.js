'use strict';

// What the range and the list of the Logs page share: elements made from text,
// times in NightAgent's timezone, filters and the registry of events. The five
// files of the range and the list (this one, logs-range.js, logs-range-tools.js,
// logs-list-filters.js, logs-list-details.js and logs-list.js) share one global,
// logsListParts, and nothing else: each adds its own frozen part to it, in the
// order of the script tags. Nothing from a log ever becomes HTML here.
(() => {
  const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];
  const PHONE = matchMedia('(max-width: 620px)'); // the details cover the screen from here down

  // An element with properties, attributes and children. Children are elements
  // or text; text never becomes HTML.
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
  // An icon of the app's set (app.js), which has run by the time anything is drawn.
  // The markup is the app's own constant, never log text.
  function glyph(name) {
    const holder = el('span', {class: 'logs-glyph', 'aria-hidden': 'true'});
    holder.innerHTML = typeof icon === 'function' ? icon(name) : '';
    return holder;
  }
  const number = n => Number(n || 0).toLocaleString('en-US');
  const literal = text => "'" + String(text).replace(/'/g, "''") + "'";
  const stepName = step => String(step || '').replace(/\.md$/, '');
  const sameSet = (a = [], b = []) => a.length === b.length && a.every(item => b.includes(item));

  // A filter without its empty parts.
  function tidy(filter) {
    const out = {};
    for (const [key, value] of Object.entries(filter || {})) {
      if (Array.isArray(value) ? value.length : value !== '' && value !== null && value !== undefined) out[key] = value;
    }
    return out;
  }

  // ---- Times in NightAgent's timezone ------------------------------------------------

  const zone = () => logsDB.state.range?.zone || logsPage.info?.timezone || document.getElementById('zone')?.textContent || Intl.DateTimeFormat().resolvedOptions().timeZone;
  const clocks = new Map();

  function partsOf(ms) {
    const name = zone();
    if (!clocks.has(name)) {
      clocks.set(name, new Intl.DateTimeFormat('en-US', {timeZone: name, hourCycle: 'h23', year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit'}));
    }
    return Object.fromEntries(clocks.get(name).formatToParts(new Date(ms)).map(({type, value}) => [type, value]));
  }

  // 17 Dec 08:00; with seconds: 17 Dec 08:00:05.
  function when(ms, seconds = false) {
    const p = partsOf(ms);
    return Number(p.day) + ' ' + MONTHS[p.month - 1] + ' ' + p.hour + ':' + p.minute + (seconds ? ':' + p.second : '');
  }

  // 02:14 today, 17 Dec 08:00 on another day.
  function short(ms) {
    const p = partsOf(ms);
    const today = partsOf(Date.now());
    const time = p.hour + ':' + p.minute;
    return p.year + p.month + p.day === today.year + today.month + today.day ? time : Number(p.day) + ' ' + MONTHS[p.month - 1] + ' ' + time;
  }

  // The value of a datetime-local field for a time.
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

  // ---- The registry of events, from GET api/logs/events -------------------------------

  let registryList = null;
  let registryMap = new Map();

  function registry() {
    const events = logsPage.info?.events || [];
    if (registryList !== events) registryMap = new Map(events.map(item => [item.name, item]));
    registryList = events;
    return registryMap;
  }

  window.logsListParts = Object.freeze({...window.logsListParts, common: Object.freeze({
    MONTHS, PHONE, el, button, glyph, number, literal, stepName, sameSet, tidy, zone, partsOf, when, short, wallOf, timeOfWall, registry
  })});
})();
