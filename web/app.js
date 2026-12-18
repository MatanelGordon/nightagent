'use strict';

const $ = (selector, root = document) => root.querySelector(selector);
const page = $('#page');
const icons = {
  tonight: '<path d="M20 15.5A8 8 0 0 1 8.5 4 8.2 8.2 0 1 0 20 15.5Z"/>',
  runs: '<path d="M4 7h16M6 7v13h12V7M4 4h16v3H4zM10 11h4"/>',
  prompts: '<path d="M5 4h10l4 4v12H5zM14 4v5h5M8 13h8M8 16h6"/>',
  responses: '<rect x="4" y="5" width="16" height="14" rx="2"/><path d="M8 10h8M8 14h5"/>',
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
let routeVersion = 0;
let editor = null;
let settingsData = null;
let scrollLog = true;
let settingsSaved = '';
let settingsChanged = false;
const base = new URL('.', location.href);
const recentRuns = 20;
const olderRuns = new Map(); // Runs loaded on request, beyond the recent ones in state.
let olderCursor = '';

const esc = value => String(value ?? '').replace(/[&<>"']/g, ch => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[ch]));
const encode = encodeURIComponent;
const routeURL = path => new URL(path, base).href;
const fileStem = name => name.replace(/\.[^.]*$/, '');
const path = (...parts) => parts.map(encode).join('/');
const human = status => String(status || '').replaceAll('_', ' ').replace(/^./, ch => ch.toUpperCase());
const valid = date => date && !date.startsWith('0001-');
const terminal = status => ['done','failed','skipped','not_started','canceled'].includes(status);
const stepHref = (run, step) => '#step/' + path(run.id, step.name);
const reportHref = (run, step) => routeURL('responses/' + path(run.id, fileStem(step.name) + '.html'));
const indexHref = run => routeURL('responses/' + path(run.id, 'index.html'));
const pill = status => '<span class="pill ' + esc(status) + '"><i></i>' + esc(human(status)) + '</span>';
const button = (label, action, options = {}) => '<button type="button" class="btn ' + (options.primary ? 'primary' : options.danger ? 'danger' : '') + '" data-action="' + esc(action) + '"' + (options.value !== undefined ? ' data-value="' + esc(options.value) + '"' : '') + (options.title ? ' aria-label="' + esc(options.title) + '"' : '') + '>' + (options.icon ? icon(options.icon) : '') + esc(label) + '</button>';
const link = (label, url) => '<a class="btn" href="' + esc(url) + '">' + esc(label) + '</a>';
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
function notify(message = '') {
  const panel = $('#notice');
  panel.hidden = !message;
  panel.textContent = message;
}
async function request(endpoint, method = 'GET', body, headers = {}) {
  const response = await fetch(routeURL('api/' + endpoint), {
    method, ...(method === 'GET' ? {} : {headers: {'Content-Type':'application/json', ...headers}, body: JSON.stringify(body ?? {})})
  });
  const result = await response.json();
  if (!response.ok) throw Object.assign(new Error(result.error || 'Request failed'), {status: response.status, code: result.code, fields: result.fields});
  return {result, tag: response.headers.get('ETag')?.replace(/^W\//, '')};
}
async function api(...options) { return (await request(...options)).result; }
async function refresh(draw = true) {
  try {
    state = await api('status?limit=' + recentRuns);
    await refreshOlderRuns();
    const [view, id] = getRoute();
    if (['run','step'].includes(view) && !state.runs.some(run => run.id === id)) await loadRun(id);
    $('#zone').textContent = state.timezone;
    $('#service-status').textContent = state.healthy ? 'Service online' : 'State unavailable';
    $('.service').classList.toggle('offline', !state.healthy);
    if (draw && ['tonight','runs','run','step','responses'].includes(getRoute()[0] || 'tonight')) renderLive();
  } catch (error) {
    $('#service-status').textContent = 'Service disconnected';
    $('.service').classList.add('offline');
    if (!page.hasChildNodes()) notify(error.message);
  }
}
const allRuns = () => [...state.runs, ...[...olderRuns.values()].filter(run => !state.runs.some(recent => recent.id === run.id))].sort((a, b) => new Date(b.started) - new Date(a.started));
const findRun = id => allRuns().find(run => run.id === id);
// A waiting inbox snapshot is newer than the run it waits for, so take the oldest.
const activeRun = () => state.runs.filter(run => !valid(run.finished)).pop();
async function loadRun(id) {
  try { olderRuns.set(id, await api('runs/' + encode(id))); }
  catch (error) {
    if (error.status !== 404) throw error;
    olderRuns.delete(id);
  }
}
// Keeps runs on the page when newer ones push them out of the status response.
async function refreshOlderRuns() {
  if (!olderRuns.size) return;
  for (const run of state.runs) olderRuns.set(run.id, run);
  const finishing = [...olderRuns.values()].filter(run => !valid(run.finished) && !state.runs.some(recent => recent.id === run.id));
  await Promise.all(finishing.map(run => loadRun(run.id)));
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
    '<section class="lane"><div class="lane-title"><strong>' + (chain === 'ignored' ? 'Ignored files' : 'Chain ' + esc(chain)) +
    '</strong><small>' + steps.length + (steps.length === 1 ? ' step' : ' steps') + '</small></div>' +
    steps.map(render).join('') + '</section>').join('') + '</div>';
}
function waitTime(step) {
  let total = 0;
  for (let i = 0; i < step.events.length; i++) {
    if (step.events[i].status === 'waiting_for_budget') {
      const end = step.events[i + 1]?.at;
      total += (end ? +new Date(end) : Date.now()) - +new Date(step.events[i].at);
    }
  }
  return total;
}
function stepCard(run, step) {
  const next = valid(step.next) ? ' · next in ' + duration(+new Date(step.next) - Date.now()) : '';
  const elapsed = valid(step.started) ? duration((valid(step.finished) ? +new Date(step.finished) : Date.now()) - +new Date(step.started)) : '';
  return '<a class="card" href="' + esc(stepHref(run, step)) + '"><h3>' + esc(step.slug) + '</h3><div class="mono">' + esc(step.name) +
    '</div><div class="row">' + pill(step.status) + '<small>' + esc(elapsed) + '</small></div><div class="row"><small>' +
    step.attempts + (step.attempts === 1 ? ' attempt' : ' attempts') + esc(next) + '</small></div></a>';
}
function tonight() {
  const run = activeRun() || state.runs[0];
  const live = run && !valid(run.finished);
  const actions = live ? button(run.paused ? 'Resume run' : 'Pause run', run.paused ? 'resume' : 'pause') :
    button('Run now', 'start', {primary:true,icon:'play'});
  const next = valid(state.next) ? 'Next inbox run in ' + duration(+new Date(state.next) - Date.now()) : 'No scheduled inbox runs';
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
      return '<article class="list-row"><div class="row"><div><h3><a href="#run/' + encode(run.id) + '">' + esc(run.id) +
        '</a></h3><small>' + done + ' complete · ' + failed + ' failed · ' + skipped + ' skipped or stopped · ' +
        duration(run.steps.reduce((n, s) => n + waitTime(s), 0)) + ' budget wait</small> ' + originLink(run) + '</div>' +
        link('Night overview', indexHref(run)) + '</div></article>';
    }).join('') + olderRunsButton() : empty('No runs yet', 'Scheduled and manual runs will appear here.', link('Back to Tonight', '#tonight')));
}
function runDetail(run) {
  if (!run) return empty('Run unavailable', 'This run could not be found.', link('View runs', '#runs'));
  const actions = link('Night overview', indexHref(run)) + (!valid(run.finished) ?
    button(run.paused ? 'Resume run' : 'Pause run', run.paused ? 'resume' : 'pause') : '');
  return header(run.id, time(run.started) + (valid(run.finished) ? ' · Finished ' + time(run.finished) : ' · In progress'),actions) + originLink(run) +
    lanes(run.steps, step => stepCard(run, step));
}
function responses() {
  return header('Responses', 'Open morning reports and raw output.') +
    (state.runs.length ? allRuns().map(run => '<section class="panel"><div class="section-title"><h2>' + esc(run.id) +
      '</h2>' + originLink(run) + link('Night overview', indexHref(run)) + '</div>' +
      run.steps.map(step => '<article class="list-row"><div class="row"><div><h3><a href="' + esc(stepHref(run,step)) + '">' +
      esc(step.slug) + '</a></h3><small class="mono">' + esc(step.name) + '</small></div><div class="actions">' +
      pill(step.report || step.status) + (step.report === 'ready' ? link('Open report', reportHref(run,step)) : '') +
      (step.status === 'done' || step.report === 'ready' ? link('Raw output', routeURL('results/' + path(run.id,fileStem(step.name) + '.md'))) : '') +
      '</div></div></article>').join('') + '</section>').join('') + olderRunsButton() : empty('No responses yet', 'A report is queued when a prompt finishes.'));
}
function detailInfo(run, step, rerun = false) {
  const actions = terminal(step.status) ?
    button('Retry step', 'retry') + button('Rerun chain from here', 'rerun', {primary:rerun}) + (step.attempts ? button('Regenerate report', 'report') : '') :
    button('Cancel step', 'cancel', {danger:true});
  return header(step.slug, step.name, actions) +
    '<div class="actions">' + link('Back to run', '#run/' + encode(run.id)) + pill(step.status) + originLink(run) +
    (step.report === 'ready' ? link('Open report',reportHref(run,step)) : '') + '</div>';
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
function renderLive() {
  const [view, id, name, intent] = getRoute();
  const run = findRun(id);
  if (view === 'step') {
    const step = run?.steps.find(item => item.name === name);
    if (!step) { page.innerHTML = empty('Step unavailable', 'This step could not be found.', link('View runs', '#runs')); return; }
    if (!$('#detail-header')) {
      page.innerHTML = '<div id="detail-header"></div><div class="details-grid" style="margin-top:14px"><section class="panel"><div class="section-title"><h2>Live log</h2>' +
        button('Pause scrolling','scroll') + '</div><pre class="log" id="log" tabindex="0" aria-label="Harness log"></pre></section><section class="panel" id="detail-facts"></section></div>';
      openLog(id, name);
    }
    replaceIfChanged($('#detail-header'), detailInfo(run, step, intent === 'rerun'));
    replaceIfChanged($('#detail-facts'), detailFacts(run,step));
    return;
  }
  replaceIfChanged(page, ({runs:runsList,run:() => runDetail(run),responses,tonight}[view] || tonight)());
}
const lastRendered = new WeakMap();
function replaceIfChanged(element, content) {
  if (lastRendered.get(element) === content) return;
  const focused = element.contains(document.activeElement) ? document.activeElement.outerHTML : '';
  element.innerHTML = content;
  lastRendered.set(element, content);
  if (focused) [...element.querySelectorAll('a,button')].find(item => item.outerHTML === focused)?.focus({preventScroll:true});
}
function openLog(id, name) {
  if (connection) connection.close();
  scrollLog = true;
  const log = $('#log');
  connection = new EventSource(routeURL('api/log/' + path(id,name) + '/stream'));
  connection.onmessage = event => {
    log.textContent = (log.textContent + JSON.parse(event.data)).slice(-350000);
    if (scrollLog) log.scrollTop = log.scrollHeight;
  };
}

async function promptsView(version) {
  const prompts = await api('prompts');
  if (version !== routeVersion) return;
  page.innerHTML = header('Prompts', 'Edit the shared inbox and preview chain order. Each prompt here runs once.', link('Recurring prompts','#schedules') + button('New prompt','new',{primary:true,icon:'plus'})) +
    '<div id="prompt-editor"></div>' +
    (prompts.length ? lanes(prompts, item => {
      const peers = prompts.filter(p => p.chain === item.chain && !p.ignored);
      const index = peers.indexOf(item);
      return '<article class="card"><h3>' + esc(item.slug) + '</h3><div class="mono">' + esc(item.name) +
        '</div>' + (item.issue ? '<p class="error-text">' + esc(item.issue) + '</p>' : '') +
        '<div class="actions" style="margin-top:10px">' + button('Edit','edit',{value:item.name}) +
        (index > 0 ? button('↑','swap',{value:JSON.stringify([item.name,peers[index-1].name]),title:'Move ' + item.name + ' up'}) : '') +
        (index >= 0 && index < peers.length - 1 ? button('↓','swap',{value:JSON.stringify([item.name,peers[index+1].name]),title:'Move ' + item.name + ' down'}) : '') +
        '</div></article>';
    }) : empty('Inbox is empty', 'Create a prompt or drop a Markdown file into the shared inbox.'));
  if (editor) renderEditor();
}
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
const sections = {schedule:'Schedule',budget:'Budget & retries',chains:'Chains & Git',harness:'Harness',claude:'Claude Code settings merge',report:'Report model (vLLM)',recurring:'Recurring prompts',folders:'Folders',server:'Server'};
const hostOnly = ['recurring.scripts_enabled'];
const descriptions = {
  'recurring.enabled':'Run the prompts in the scheduled folder automatically. Turning this off drops their pending dates.',
  'recurring.scripts_enabled':'Allow schedules that calculate their next date with JavaScript. Change it in the configuration file or environment, then restart.',
  'recurring.scan_interval':'How often to look for changes in the scheduled folder, from 1s to 5m.',
  'folders.scheduled':'One folder per recurring prompt. Restart the service to apply.',
  'schedule.days':'JSON array of weekday names. An empty array disables scheduled runs.',
  'schedule.start':'Local time to snapshot the inbox and start the scheduled run.',
  'schedule.stop_after':'Local time to stop launching attempts. Attempts already running can finish. Clear for no cutoff.',
  'harness.command':'The command that starts a session. Type words, with quotes around spaces, or a JSON array. No shell runs, so $VARIABLES stay text. Placeholders: {prompt}, {night_note}, {extra_args}.',
  'harness.resume_command':'The whole command for a saved session, with {session_id} and {prompt}. Leave empty to reuse the command above and add the resume args.',
  'harness.resume_args':'Added after the extra args for a saved session, when there is no resume command.',
  'harness.extra_args':'Flags added to every run, such as --dangerously-skip-permissions. They replace {extra_args} in the command, or go at its end.',
  'harness.model':'Passed as --model. Leave empty for the harness default.',
  'report.token':'Leave the masked value alone to keep the saved token.',
  'server.password':'Leave the masked value alone to keep the saved password.',
  'server.port':'TCP port for the UI and API. Restart the service to apply.',
  'server.bind':'Use 0.0.0.0 for remote browsers. Restart the service to apply.',
  'server.base_path':'Optional reverse proxy path, such as /nightagent. Restart the service to apply.'
};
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
async function settingsView(version) {
  settingsData = await api('settings');
  if (version !== routeVersion) return;
  settingsChanged = false;
  const settings = settingsData;
  page.innerHTML = header('Settings', 'Configure this NightAgent service.') +
    '<section class="panel"><div class="actions">' + button('Test harness','test',{value:'harness'}) + button('Test vLLM connection','test',{value:'vllm'}) +
    '</div><p id="settings-result" class="settings-result" role="status">' + esc(settingsSaved || (settings.restart_required ? 'Restart NightAgent to apply pending listener or path changes.' : '')) + '</p></section>' +
    '<form id="settings-form"><div class="settings-grid">' +
    Object.entries(sections).map(([section,title]) => '<section class="panel"><h2>' + esc(title) + '</h2>' + (section === 'harness' ? presetButtons(settings.harness_presets) : '') +
      Object.entries(settings.values[section]).map(([name,value]) => {
        const key = section + '.' + name;
        const origin = settings.environment[key];
        const id = 'setting-' + section + '-' + name;
        const type = Array.isArray(value) ? 'list' : typeof value;
        const locked = origin || hostOnly.includes(key);
        const disabled = locked ? ' disabled' : '';
        const input = type === 'boolean' ? '<input id="' + id + '" type="checkbox"' + (value ? ' checked' : '') + disabled :
          '<input id="' + id + '" type="' + (['report.token','server.password'].includes(key) ? 'password' : type === 'number' ? 'number' : 'text') +
          '"' + (type === 'number' ? ' step="any"' : '') + ' class="mono" value="' + esc(type !== 'list' ? value ?? '' : section === 'harness' ? formatWords(value || []) : JSON.stringify(value || [])) + '"' +
          (locked ? ' readonly' : '');
        return '<div class="field"><label for="' + id + '">' + esc(human(name)) + '</label>' + input + ' data-key="' + esc(key) +
          '" data-type="' + type + '"' + (locked ? ' data-environment="true"' : '') + '>' +
          (origin ? '<small class="mono">Environment · ' + esc(origin) + '</small>' : '') +
          (descriptions[key] ? '<small>' + esc(descriptions[key]) + '</small>' : '') + '</div>';
      }).join('') + '</section>').join('') + '</div><button class="btn primary" type="submit">Save settings</button></form>';
}
async function route() {
  if (!leaveScheduleEditor()) return;
  const version = ++routeVersion;
  if (connection) { connection.close(); connection = null; }
  const [view] = getRoute();
  activeRoute = view || 'tonight';
  page.dataset.view = activeRoute;
  const parent = ['run','step'].includes(activeRoute) ? 'runs' : activeRoute;
  for (const element of document.querySelectorAll('nav a')) {
    if (element.dataset.page === parent) element.setAttribute('aria-current','page');
    else element.removeAttribute('aria-current');
  }
  $('#crumb').textContent = ['run','step'].includes(activeRoute) ? 'Runs / ' + human(activeRoute) : human(activeRoute);
  notify();
  page.innerHTML = '';
  lastRendered.delete(page);
  try {
    if (activeRoute === 'prompts') await promptsView(version);
    else if (activeRoute === 'settings') await settingsView(version);
    else if (activeRoute === 'schedules') await schedulesView(version);
    else {
      if (['run','step'].includes(activeRoute) && !findRun(getRoute()[1])) await loadRun(getRoute()[1]);
      if (version === routeVersion) renderLive();
    }
  } catch (error) { if (version === routeVersion) notify(error.message); }
}
// Focus moves without changing the address, which holds the current page.
$('.skip-link').addEventListener('click', event => { event.preventDefault(); page.focus(); });
page.addEventListener('input', event => {
  if (event.target.form?.id === 'settings-form') settingsChanged = true;
  if (event.target.id === 'prompt-content') { editor.content = event.target.value; preview(); }
  if (event.target.id === 'prompt-name') { editor.name = event.target.value; updateFilenameHint(); }
  scheduleInput(event.target);
});
page.addEventListener('click', async event => {
  const target = event.target.closest('button[data-action]');
  if (!target) return;
  const {action, value} = target.dataset;
  notify();
  target.disabled = true;
  try {
    if (scheduleActions[action]) {
      await scheduleActions[action](value);
    } else if (action === 'older-runs') {
      await loadOlderRuns();
    } else if (action === 'scroll') {
      scrollLog = !scrollLog;
      target.textContent = scrollLog ? 'Pause scrolling' : 'Resume scrolling';
      if (scrollLog) $('#log').scrollTop = $('#log').scrollHeight;
    } else if (action === 'new' || action === 'edit') {
      const result = action === 'edit' ? await api('prompts/' + encode(value)) : {name:'',content:''};
      editor = {...result,original:result.name};
      renderEditor();
      $('#prompt-name').focus();
    } else if (action === 'close-editor') {
      editor = null;
      renderEditor();
    } else if (action === 'delete') {
      if (!confirm('Delete ' + value + ' from the inbox?')) return;
      await api('prompts/' + encode(value),'DELETE');
      editor = null;
      await promptsView(routeVersion);
      notify('Prompt deleted.');
    } else if (action === 'swap') {
      const [first,second] = JSON.parse(value);
      await api('prompts/reorder','POST',{first,second});
      editor = null;
      await promptsView(routeVersion);
      notify('Chain order updated.');
    } else if (action === 'preset') {
      applyPreset(value);
    } else if (action === 'test' && settingsChanged) {
      $('#settings-result').textContent = 'Save your changes first. The test uses the saved settings.';
    } else if (action === 'test') {
      $('#settings-result').textContent = 'Testing…';
      try {
        const result = await api('test/' + value,'POST');
        $('#settings-result').textContent = [result.harness,result.model,result.result,result.latency_ms + ' ms'].filter(Boolean).join(' · ');
      } catch (error) { $('#settings-result').textContent = error.message; }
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
  } catch (error) { notify(error.message); }
  finally { target.disabled = false; }
});
page.addEventListener('submit', async event => {
  event.preventDefault();
  const form = event.target;
  const submit = $('button[type=submit]',form);
  if (submit) submit.disabled = true;
  notify();
  try {
    if (form.id === 'schedule-form') {
      await saveSchedule();
    } else if (form.id === 'prompt-form') {
      const name = $('#prompt-name').value.trim();
      await api('prompts/' + encode(name),'PUT',{content:$('#prompt-content').value,original:editor.original});
      editor = null;
      await promptsView(routeVersion);
      notify('Prompt saved.');
    } else if (form.id === 'settings-form') {
      $('#settings-result').textContent = '';
      const result = {};
      for (const input of form.querySelectorAll('[data-key]:not([data-environment])')) {
        const [section,key] = input.dataset.key.split('.');
        let value = input.value;
        if (input.dataset.type === 'boolean') value = input.checked;
        if (input.dataset.type === 'number') {
          if (value === '') throw new Error(human(key) + ' requires a number.');
          value = Number(value);
        }
        if (input.dataset.type === 'list') {
          if (section === 'harness') value = parseWords(value,human(key));
          else try { value = JSON.parse(value); } catch { throw new Error(human(key) + ' requires a JSON array.'); }
          if (!Array.isArray(value)) throw new Error(human(key) + ' requires a JSON array.');
        }
        (result[section] ||= {})[key] = value;
      }
      const saved = await api('settings','PUT',result);
      settingsSaved = saved.restart_required ? 'Settings saved. Restart NightAgent to apply listener or path changes.' : 'Settings saved.';
      await settingsView(routeVersion);
      notify(settingsSaved);
    }
  } catch (error) {
    notify(error.message);
    $('#notice').scrollIntoView({block:'center'});
  }
  finally { if (submit) submit.disabled = false; }
});
window.addEventListener('hashchange',route);
refresh(false).then(route);
setInterval(refresh,1500);
