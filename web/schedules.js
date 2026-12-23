'use strict';

// The Schedules pages. Shared helpers such as api, esc, button and header are in app.js.

const weekdayNames = ['Sunday','Monday','Tuesday','Wednesday','Thursday','Friday','Saturday'];
const ruleLabels = {daily:'Daily',weekly:'Weekly',cron:'Cron',interval:'Interval',script:'JavaScript'};
const intervalUnits = {s:'seconds',m:'minutes',h:'hours',d:'days',w:'weeks'};
const scheduleProblems = ['invalid','blocked'];
const hostProblems = ['scripts_disabled','state_unavailable']; // Calculating again does not help.
const maxPromptBytes = 65536;
const schedulesPerPage = 50;
const schedulePollMs = 5000;
const exampleScript = `const after = Date.parse(process.env.AFTER)
const hours = new Date(after).getDay() === 5 ? 3 : 1.5
console.log(new Date(after + hours * 3600000).toISOString())
`;

let scheduleFilters = {q:'',state:'',type:''};
let scheduleList = null;   // The last list response, with every page loaded so far.
let scheduleDetail = null; // {id, definition, tag, history, cursor}
let draft = null;          // The open editor, kept until it is saved or discarded.
let previewTimer;
let previewVersion = 0;
let scheduleMessage = '';  // Shown once, after the next page opens.

const scheduleHref = (id, action) => '#schedules/' + path(...[id, action].filter(Boolean));
const plural = (n, word) => n + ' ' + word + (n === 1 ? '' : 's');
const browserZone = Intl.DateTimeFormat().resolvedOptions().timeZone;
const timezones = () => ['UTC', ...(Intl.supportedValuesOf?.('timeZone') || [])];

function inZone(date, zone) {
  try { return formatDate(date, zone); }
  catch { return formatDate(date, 'UTC'); } // The browser may not know a recent zone.
}
function formatDate(date, zone) {
  return new Intl.DateTimeFormat(undefined, {timeZone:zone,weekday:'short',day:'numeric',month:'short',year:'numeric',hour:'2-digit',minute:'2-digit',hourCycle:'h23',timeZoneName:'shortOffset'}).format(new Date(date));
}
function originLink(run) {
  return run.origin ? '<a class="origin" href="' + esc(scheduleHref(run.origin.schedule_id)) + '">' + icon('clock') + esc(run.origin.name) + '</a>' : '';
}
// The line on Tonight about recurring prompts, when there is something to say.
function recurringStrip(recurring) {
  if (!recurring) return '';
  const parts = [];
  if (recurring.issue) parts.push('Recurring prompts are paused: ' + recurring.issue.error);
  if (recurring.pending_inbox_at) parts.push('The inbox snapshot from ' + time(recurring.pending_inbox_at) + ' starts after the current run');
  if (recurring.waiting_count) parts.push(plural(recurring.waiting_count, 'recurring prompt') + ' waiting');
  else if (recurring.next_at) parts.push('Next recurring prompt ' + time(recurring.next_at));
  if (recurring.problem_count) parts.push(plural(recurring.problem_count, 'schedule') + ' with a problem');
  return parts.length ? '<div class="schedule">' + icon('clock') + '<strong>' + esc(parts.join(' · ')) + '</strong><span><a href="#schedules">View schedules</a></span></div>' : '';
}

async function schedulesView(version) {
  const [, id, action] = getRoute();
  const message = scheduleMessage;
  scheduleMessage = '';
  if (!id) await scheduleListView(version);
  else if (id === 'new') await scheduleEditorView(version, null);
  else if (action === 'edit') await scheduleEditorView(version, id);
  else await scheduleDetailView(version, id);
  if (message && version === routeVersion) notify(message);
}

// Replaces the view also when it is open already, so its inputs show the current values.
function renderSchedules(html, fill) {
  shownRoute = null;
  page.inert = false; // The view is complete, and an inert page cannot focus the field with an error.
  render(html, fill);
}

// List

const fetchSchedules = options => api('schedules?' + new URLSearchParams({...scheduleFilters, cursor:'', limit:schedulesPerPage, ...options}));
const showSchedules = () => patch($('#schedule-list'), scheduleRows());

async function scheduleListView(version) {
  const result = await fetchSchedules();
  if (version !== routeVersion) return;
  scheduleList = result;
  const options = (values, selected) => Object.entries(values).map(([value, label]) => '<option value="' + value + '"' + (value === selected ? ' selected' : '') + '>' + esc(label) + '</option>').join('');
  const states = {'':'All states',problem:'Problems',waiting:'Waiting',scheduled:'Scheduled',blocked:'Blocked',invalid:'Invalid',suspended:'Suspended',disabled:'Disabled'};
  renderSchedules(header('Schedules', 'Recurring prompts in scheduled/. Times are in each job’s own zone.', link('Inbox prompts','#prompts') + '<a class="btn primary" href="#schedules/new">' + icon('plus') + 'New schedule</a>') +
    '<div class="filters"><input type="search" aria-label="Search by name or ID" placeholder="Search by name or ID" data-filter="q" value="' + esc(scheduleFilters.q) + '">' +
    '<select aria-label="State" data-filter="state">' + options(states, scheduleFilters.state) + '</select>' +
    '<select aria-label="Rule type" data-filter="type">' + options({'':'All rule types',...ruleLabels}, scheduleFilters.type) + '</select></div><div id="schedule-list"></div>', showSchedules);
}
async function loadSchedules(version, options = {}) {
  const filters = scheduleFilters, previous = scheduleList;
  const result = await fetchSchedules(options);
  if (version !== routeVersion || filters !== scheduleFilters || !$('#schedule-list')) return;
  if (!options.cursor && scheduleList !== previous) return; // Another response arrived first.
  scheduleList = options.cursor ? {...result, items:[...scheduleList.items, ...result.items]} : result;
  showSchedules();
}
function scheduleRows() {
  const {items, capabilities, next_cursor: next} = scheduleList;
  const filtered = Object.values(scheduleFilters).some(Boolean);
  const issues = capabilities.scan_issues;
  const off = !capabilities.enabled ? '<p class="notice">Automatic scheduling is off. Saved prompts will wait until you enable it in <a href="#settings">Settings</a>.</p>' : '';
  const outage = capabilities.issue ? '<p class="notice">' + esc(capabilities.issue.error) + (capabilities.last_scan_at ? ' Last successful scan: ' + esc(time(capabilities.last_scan_at)) + '.' : '') + '</p>' : '';
  const table = items.length ? '<table class="schedules"><thead><tr><th scope="col">Prompt</th><th scope="col">Rule</th><th scope="col">Next due</th><th scope="col">Last run</th><th scope="col"><span class="visually-hidden">Actions</span></th></tr></thead><tbody>' +
    items.map(scheduleRow).join('') + '</tbody></table><p class="subtle">' + plural(items.length, 'schedule') + (next ? ' shown' : '') + '</p>' + (next ? button('Load more','more-schedules',{value:next}) : '') :
    filtered ? empty('No matches', 'No schedule matches these filters.', button('Clear filters','clear-filters')) :
    empty('No scheduled prompts yet', 'Create one here, or add a folder such as scheduled/monday-review/ with prompt.md and settings.json.', '<a class="btn primary" href="#schedules/new">New schedule</a>');
  return off + outage + table + (issues.length ? '<section class="panel"><h2>Entries that need attention</h2><ul>' + issues.map(({entry, issue}) => '<li><span class="mono">' + esc(entry) + '</span> · ' + esc(issue.error) + '</li>').join('') + '</ul></section>' : '');
}
function scheduleRow(item) {
  const cell = (label, content) => '<td data-label="' + label + '">' + content + '</td>';
  const last = item.last_run;
  return '<tr data-key="' + esc(item.id) + '">' + cell('Prompt', '<strong><a href="' + esc(scheduleHref(item.id)) + '">' + esc(item.name) + '</a></strong><br><small class="mono">' + esc(item.id) + '</small>') +
    cell('Rule', esc(item.summary || '—') + '<br><small>' + esc(item.timezone) + '</small>') + cell('Next due', nextDue(item)) +
    cell('Last run', last ? '<a href="' + esc(stepHref({id:last.id},{name:last.step})) + '">' + pill(last.status) + '</a><br><small>' + esc(time(last.started)) + '</small>' : '<small>No runs yet</small>') +
    cell('Actions', '<a class="btn" aria-label="' + (scheduleProblems.includes(item.state) ? 'Fix ' : 'Edit ') + esc(item.name) + '" href="' + esc(scheduleHref(item.id,'edit')) + '">' + (scheduleProblems.includes(item.state) ? 'Fix' : 'Edit') + '</a>') + '</tr>';
}
function nextDue(item) {
  const running = item.active_run ? '<a href="' + esc(stepHref({id:item.active_run.id},{name:item.active_run.step})) + '">' + pill(item.active_run.status) + '</a><br>' : '';
  if (item.state === 'scheduled') return running + esc(inZone(item.next_at, item.timezone)) + '<br><small>in ' + esc(duration(+new Date(item.next_at) - now())) + '</small>';
  if (item.state === 'waiting') return running + pill('waiting') + ' since ' + esc(inZone(item.next_at, item.timezone)) + (item.blocking_run_id ? '<br><a href="#run/' + encode(item.blocking_run_id) + '">View blocking run</a>' : '');
  return running + pill(item.state) + (item.issue ? '<br><small>' + esc(item.issue.error) + '</small>' : '');
}

// Detail

const orMissing = response => response.catch(error => { if (error.status === 404) return null; throw error; });
const showHistory = () => patch($('#schedule-history'), historyTable());

async function scheduleDetailView(version, id) {
  const endpoint = 'schedules/' + encode(id);
  const [definition, history, status] = await Promise.all([orMissing(request(endpoint)), orMissing(api(endpoint + '/runs')), orMissing(api(endpoint + '/status'))]);
  if (version !== routeVersion) return;
  if (!history && !definition) {
    renderSchedules(empty('Schedule unavailable', 'This schedule could not be found.', link('View schedules','#schedules')));
    return;
  }
  scheduleDetail = {id, definition: definition?.result, tag: definition?.tag, status, history: history?.items || [], cursor: history?.next_cursor};
  renderSchedules('<div id="schedule-live"></div>' + (definition ? definitionPanels(definition.result) : '') + '<section class="panel"><h2>History</h2><div id="schedule-history"></div></section>',
    () => { showScheduleStatus(); showHistory(); });
}
function definitionPanels({settings, raw_settings: raw, prompt, script}) {
  const code = (title, text) => '<section class="panel"><h2>' + title + '</h2><pre class="log">' + esc(text) + '</pre></section>';
  return '<div class="details-grid"><div>' + code('prompt.md', prompt ?? 'Missing or unreadable.') + (script !== undefined ? code('next.js', script ?? 'Unreadable.') : '') + '</div>' +
    code('settings.json', settings ? JSON.stringify(settings, null, 2) : raw ?? 'Missing or unreadable.') + '</div>';
}
async function refreshScheduleStatus(version) {
  if (!scheduleDetail.definition) return; // The folder was removed, so there is no status.
  const status = await orMissing(api('schedules/' + encode(scheduleDetail.id) + '/status'));
  if (version !== routeVersion || !$('#schedule-live')) return;
  scheduleDetail.status = status;
  showScheduleStatus();
}
function showScheduleStatus() {
  const {id, definition, tag, status} = scheduleDetail;
  if (!definition) {
    const name = scheduleDetail.history[0] ? findRun(scheduleDetail.history[0].id)?.origin?.name : '';
    patch($('#schedule-live'), header(name || id, 'This folder was removed. Its past runs remain below.', link('View schedules','#schedules')));
    return;
  }
  const changed = !status || '"' + status.revision + '"' !== tag;
  const last = status?.last_run;
  const actions = changed ? button('Reload','reload-schedule',{primary:true}) :
    link(scheduleProblems.includes(status.state) ? 'Fix' : 'Edit', scheduleHref(id,'edit')) +
    (status.state === 'blocked' && !hostProblems.includes(status.issue?.code) ? button('Recalculate','recalculate') : '') +
    (definition.settings && !definition.protected && status.state !== 'invalid' ? button(status.enabled ? 'Disable' : 'Enable','toggle-schedule') : '');
  patch($('#schedule-live'), header(status?.name || id, [id, status?.summary, status?.timezone].filter(Boolean).join(' · '), actions) +
    (changed ? '<p class="notice">This schedule was edited or removed since this page opened. Reload to see the current version.</p>' : '') +
    (definition.protected ? '<p class="notice">' + esc(definition.protected) + '</p>' : '') +
    (status ? '<section class="panel"><dl class="meta"><dt>Next due</dt><dd>' + nextDue(status) + '</dd><dt>Last result</dt><dd>' +
      (last ? '<a href="' + esc(stepHref({id:last.id},{name:last.step})) + '">' + esc(human(last.status)) + '</a> · due ' + esc(inZone(last.scheduled_for, status.timezone || 'UTC')) + ' · ' + esc(lateness(last)) : 'No runs yet') + '</dd></dl></section>' : ''));
}
function lateness({scheduled_for: due, started}) {
  if (!started) return 'never started';
  const late = +new Date(started) - +new Date(due);
  return late < 60000 ? 'started on time' : 'started ' + duration(late) + ' late';
}
function historyTable() {
  const {history, cursor, tag} = scheduleDetail;
  if (!history.length) return '<p class="subtle">No runs yet.</p>';
  return '<table class="schedules"><thead><tr><th scope="col">Due</th><th scope="col">Started</th><th scope="col">Outcome</th><th scope="col">Links</th></tr></thead><tbody>' + history.map(entry => {
    const run = {id:entry.id}, step = {name:entry.step};
    return '<tr data-key="' + esc(entry.id) + '"><td data-label="Due">' + esc(inZone(entry.scheduled_for, entry.timezone)) + '<br><small>' + esc(entry.summary) + ('"' + entry.revision + '"' === tag ? '' : ' · Earlier version') + '</small></td>' +
      '<td data-label="Started">' + esc(entry.started ? inZone(entry.started, entry.timezone) : '—') + '<br><small>' + esc(lateness(entry)) + '</small></td>' +
      '<td data-label="Outcome">' + pill(entry.status) + '</td><td data-label="Links"><a href="#run/' + encode(entry.id) + '">Run</a> · <a href="' + esc(stepHref(run,step)) + '">Log</a>' +
      (entry.report === 'ready' ? ' · <a href="' + esc(documentHref('report', run, step)) + '">Report</a>' : '') + '</td></tr>';
  }).join('') + '</tbody></table>' + (cursor ? button('Load older runs','more-history') : '');
}
async function refreshHistory(version) {
  const result = await api('schedules/' + encode(scheduleDetail.id) + '/runs');
  if (version !== routeVersion || !$('#schedule-history')) return;
  const recent = new Set(result.items.map(item => item.id));
  const older = scheduleDetail.history.filter(item => !recent.has(item.id));
  scheduleDetail.history = [...result.items, ...older];
  if (!older.length) scheduleDetail.cursor = result.next_cursor;
  showHistory();
}
async function toggleSchedule() {
  const {id, definition, tag, status} = scheduleDetail;
  const enabled = !definition.settings.enabled;
  if (enabled) {
    const {timezone, schedule} = definition.settings;
    const {occurrences: [first]} = await api('schedules/preview','POST',{timezone,schedule,script:definition.script,count:1});
    if (!confirm('Enable this schedule? Its next run is due ' + inZone(first.at, timezone) + '.')) return;
  } else if (!confirm('Future runs will stop.' + (status.active_run ? ' The active run will continue.' : '') + (status.state === 'waiting' ? ' The waiting occurrence will be removed.' : ''))) return;
  await api('schedules/' + encode(id),'PUT',{...definition,settings:{...definition.settings,enabled}},{'If-Match':tag});
  scheduleMessage = enabled ? 'Schedule enabled.' : 'Schedule disabled.';
  await route();
}

// Editor

async function scheduleEditorView(version, id) {
  const {capabilities} = await api('schedules?limit=1');
  if (!draft || draft.original !== id) {
    const source = id ? await request('schedules/' + encode(id)) : null;
    if (version !== routeVersion) return;
    draft = source ? draftFrom(source) : newDraft(capabilities);
  }
  if (version !== routeVersion) return;
  draft.capabilities = capabilities;
  if (draft.original) draft.status = await api('schedules/' + encode(id) + '/status').catch(() => null);
  if (version !== routeVersion) return;
  renderScheduleEditor();
}
function newDraft(capabilities) {
  return {original:null, tag:null, dirty:false, id:'', idEdited:false, name:'', enabled:false, timezone:capabilities.service_timezone, type:'daily', prompt:'', script:exampleScript,
    rule:{at:capabilities.default_time.padStart(5,'0'), days:['Monday'], expression:'0 9 * * MON-FRI', count:'90', unit:'m', anchor:new Date(now()).toISOString().replace(/\.\d+Z$/,'Z')}};
}
// Values for the rule types that are not in use stay available while editing.
function draftFrom({result, tag}) {
  const base = newDraft({service_timezone:state.timezone, default_time:'09:00'});
  const fields = draftFields(result.settings, base);
  return {...base, ...fields, original:result.id, id:result.id, idEdited:true, tag, prompt:result.prompt ?? '', script:result.script ?? base.script, hadScript:result.script !== undefined,
    saved:result, raw:result.settings ? null : result.raw_settings, protection:result.protected, issue:result.issues?.[0]};
}
function draftFields(settings, base) {
  const schedule = settings?.schedule;
  const [, count = base.rule.count, unit = base.rule.unit] = /^(\d+)([smhdw])?$/.exec(schedule?.every) || [];
  return {...usableValues({name:'',enabled:false,timezone:base.timezone}, settings), type:ruleLabels[schedule?.type] ? schedule.type : base.type,
    rule:{...usableValues(base.rule, schedule), count, unit}};
}
// Hand-written JSON may miss a value or give it the wrong type. Those keep their default.
const usableValues = (defaults, values) => Object.fromEntries(Object.entries(defaults).map(([key, value]) =>
  [key, values?.[key]?.constructor === value.constructor ? values[key] : value]));
const ruleBuilders = {
  daily: ({at}) => ({type:'daily',at}),
  weekly: ({at, days}) => ({type:'weekly',days:weekdayNames.filter(day => days.includes(day)),at}),
  cron: ({expression}) => ({type:'cron',expression}),
  interval: ({count, unit, anchor}) => ({type:'interval',every:count + unit,anchor}),
  script: () => ({type:'script'})
};
const draftSettings = ({name, enabled, timezone, type, rule}) => ({version:1,name:name.trim(),enabled,timezone,schedule:ruleBuilders[type](rule)});
const draftBody = value => ({id:value.id,prompt:value.prompt,settings:draftSettings(value),...(value.type === 'script' ? {script:value.script} : {})});

function field(label, id, control, hint = '') {
  const described = hint ? control.replace('id="' + id + '"', '$& aria-describedby="' + id + '-hint"') : control;
  return '<div class="field"><label for="' + id + '">' + esc(label) + '</label>' + described + (hint ? '<small id="' + id + '-hint">' + hint + '</small>' : '') + '<small class="error-text" role="alert" data-error-for="' + id + '"></small></div>';
}
const textInput = (id, key, value, options = '') => '<input id="' + id + '" data-draft="' + key + '" value="' + esc(value) + '" ' + options + '>';

function renderScheduleEditor() {
  const title = draft.original ? 'Edit ' + (draft.name || draft.original) : 'New schedule';
  const overdue = draft.status?.state === 'waiting' ? '<p class="notice">An occurrence is waiting since ' + esc(inZone(draft.status.next_at, draft.status.timezone)) + '. Saving a new prompt changes what it runs. Changing the timing removes it.</p>' : '';
  renderSchedules('<form id="schedule-form" novalidate>' + header(title, '', link('Cancel', draft.original ? scheduleHref(draft.original) : '#schedules') +
    '<button class="btn primary" type="submit"' + (draft.protection ? ' disabled' : '') + '>' + (draft.original ? 'Save changes' : 'Create schedule') + '</button>') +
    '<div id="schedule-errors" role="alert"></div>' + (draft.protection ? '<p class="notice">' + esc(draft.protection) + '</p>' : '') + overdue + '<div id="schedule-conflict"></div>' + rawSettings() +
    '<div class="details-grid"><section class="panel">' +
    field('Name','schedule-name',textInput('schedule-name','name',draft.name,'maxlength="120"')) +
    field('Folder ID','schedule-id',textInput('schedule-id','id',draft.id,'class="mono"' + (draft.original ? ' readonly' : '')), '<span class="mono" id="schedule-path"></span>') +
    field('prompt.md','schedule-prompt','<textarea class="editor mono" id="schedule-prompt" data-draft="prompt">' + esc(draft.prompt) + '</textarea>','<span id="schedule-prompt-info"></span>') +
    '<details><summary>Preview prompt</summary><div class="preview" id="schedule-prompt-preview"></div></details></section>' +
    '<section class="panel"><div class="field"><label for="schedule-type">Repeat</label><select id="schedule-type" data-draft="type">' +
    Object.entries(ruleLabels).map(([value, label]) => '<option value="' + value + '"' + (value === draft.type ? ' selected' : '') + '>' + label + '</option>').join('') + '</select></div>' +
    '<div id="schedule-rule"></div>' +
    field('Time zone','schedule-timezone',textInput('schedule-timezone','timezone',draft.timezone,'list="timezones" autocomplete="off"'), browserZone === draft.timezone ? '' : 'Your browser is in ' + esc(browserZone) + '.') +
    '<datalist id="timezones">' + timezones().map(zone => '<option value="' + esc(zone) + '">').join('') + '</datalist>' +
    '<label class="check"><input type="checkbox" data-draft="enabled"' + (draft.enabled ? ' checked' : '') + '> Run automatically after saving</label>' +
    (draft.capabilities.enabled ? '' : '<p class="subtle">Automatic scheduling is off in <a href="#settings">Settings</a>, so this will wait.</p>') +
    '<hr><h2>Next five occurrences</h2><div id="schedule-preview" aria-live="polite"></div>' +
    '<details><summary>View settings.json</summary><pre class="log" id="schedule-json"></pre></details></section></div></form>');
  renderRuleFields();
  showConflict();
  updateDraftHints();
  requestPreview();
  if (draft.issue && !draft.dirty) showScheduleErrors({message:draft.issue.error, fields:draft.issue.fields});
}
function rawSettings() {
  if (draft.raw === null || draft.raw === undefined) return '';
  return '<section class="panel">' + field('settings.json as stored','schedule-raw','<textarea class="mono" id="schedule-raw">' + esc(draft.raw) + '</textarea>','Repair the JSON and read it into the form, or fill in the form yourself.') + button('Read into form','read-raw') + '</section>';
}
function renderRuleFields() {
  const {at, days, expression, count, unit, anchor} = draft.rule;
  const clock = field('Local time','schedule-at',textInput('schedule-at','rule.at',at,'type="time"'));
  const controls = {
    daily: () => clock + '<p class="subtle">Runs every day, including weekends.</p>',
    weekly: () => '<fieldset class="days"><legend>Days</legend>' + weekdayNames.map(day => '<label><input type="checkbox" data-day="' + day + '"' + (days.includes(day) ? ' checked' : '') + '> ' + day.slice(0,3) + '</label>').join('') + '</fieldset><small class="error-text" role="alert" data-error-for="schedule-days"></small>' + clock,
    cron: () => field('Cron expression','schedule-expression',textInput('schedule-expression','rule.expression',expression,'class="mono" spellcheck="false"'),
      'Minute (0–59), hour (0–23), day of month (1–31), month (1–12 or JAN–DEC), day of week (0–7 or SUN–SAT). If both day fields are set, either one matches.'),
    interval: () => '<div class="pair">' + field('Every','schedule-every',textInput('schedule-every','rule.count',count,'type="number" min="1" step="1"')) +
      field('Unit','schedule-unit','<select id="schedule-unit" data-draft="rule.unit">' + Object.entries(intervalUnits).map(([value, label]) => '<option value="' + value + '"' + (value === unit ? ' selected' : '') + '>' + label + '</option>').join('') + '</select>') + '</div>' +
      field('First run','schedule-anchor',textInput('schedule-anchor','rule.anchor',anchor,'class="mono"'),'Date and time with an offset, such as 2026-12-18T08:00:00Z. A day is always 24 hours. Use Daily to keep the same local hour when clocks change.'),
    script: () => field('next.js','schedule-script','<textarea class="editor mono" id="schedule-script" data-draft="script" spellcheck="false">' + esc(draft.script) + '</textarea>',
      'Runs with Node. The last line it prints is the next date, such as 2026-12-18T08:00:00Z. <code>process.env.AFTER</code> is the moment to count from, and local times are in the time zone of this schedule. It has 5 seconds.') +
      '<div class="actions">' + button('Insert example','script-example') + button('Preview next five','preview-schedule') + '</div>' +
      (draft.capabilities.scripts_enabled ? '' : '<p class="subtle">JavaScript schedules are turned off on this host, so you can only save a disabled draft.</p>')
  };
  $('#schedule-rule').innerHTML = controls[draft.type]();
}
function updateDraftHints() {
  const bytes = new TextEncoder().encode(draft.prompt).length;
  const frontMatter = /^---\r?\n([\s\S]*?)\r?\n---(\r?\n|$)/.exec(draft.prompt)?.[1] || '';
  const options = [...frontMatter.matchAll(/^(workdir|model|timeout):\s*(.+)$/gm)].map(([, key, value]) => key + ' ' + value);
  $('#schedule-prompt-info').textContent = [bytes + ' of ' + maxPromptBytes + ' bytes', ...options].join(' · ') + (options.length ? '' : '. Start with YAML front matter to set workdir, model or timeout.');
  $('#schedule-prompt-preview').innerHTML = renderMarkdown(draft.prompt);
  $('#schedule-path').textContent = 'scheduled/' + (draft.id || '…') + '/';
  $('#schedule-json').textContent = JSON.stringify(draftSettings(draft), null, 2);
}
function scheduleInput(target) {
  if (target.dataset.filter) {
    scheduleFilters = {...scheduleFilters, [target.dataset.filter]:target.value};
    clearTimeout(previewTimer);
    previewTimer = setTimeout(() => loadSchedules(routeVersion).catch(error => notify(error.message, true)), 250);
    return;
  }
  const {draft: key, day} = target.dataset;
  if (!draft || !key && !day) return;
  const value = target.type === 'checkbox' ? target.checked : target.value;
  draft.dirty = true;
  if (day) draft.rule.days = value ? [...draft.rule.days, day] : draft.rule.days.filter(other => other !== day);
  else if (key.startsWith('rule.')) draft.rule = {...draft.rule, [key.slice(5)]:value};
  else draft[key] = value;
  showScheduleErrors(null);
  if (key === 'id') draft.idEdited = value !== '';
  if (key === 'name' && !draft.idEdited) {
    draft.id = value.toLowerCase().replace(/[^a-z0-9]+/g,'-').replace(/^-+|-+$/g,'').slice(0,63);
    $('#schedule-id').value = draft.id;
  }
  if (key === 'type') renderRuleFields();
  updateDraftHints();
  if (day || key === 'type' || key === 'timezone' || key === 'script' || key.startsWith('rule.')) requestPreview();
}
// Built-in rules preview while typing. Scripts only run when asked.
function requestPreview() {
  clearTimeout(previewTimer);
  const version = ++previewVersion;
  if (draft.type === 'script') $('#schedule-preview').innerHTML = '<p class="subtle">Select “Preview next five” to run the script.</p>';
  else previewTimer = setTimeout(() => showPreview(version), 300);
}
async function showPreview(version) {
  if (!draft) return; // The editor closed during the delay.
  const {timezone, type, script, rule} = draft;
  let content;
  try {
    const result = await api('schedules/preview','POST',{timezone,schedule:ruleBuilders[type](rule),...(type === 'script' ? {script} : {})});
    content = '<ol class="events">' + result.occurrences.map(({at}) => '<li><strong>' + esc(inZone(at, timezone)) + '</strong><span class="event-note mono">' + esc(at) + '</span></li>').join('') + '</ol>' +
      result.warnings.map(({message, index}) => '<p class="subtle">' + (index ? 'Occurrence ' + index + ': ' : '') + esc(message) + '</p>').join('');
  } catch (error) { content = '<p class="error-text">' + esc(error.message) + '</p>'; }
  if (version === previewVersion && $('#schedule-preview')) $('#schedule-preview').innerHTML = content;
}
const fieldInputs = {
  id:'schedule-id', settings:'schedule-raw', prompt:'schedule-prompt', script:'schedule-script', 'settings.name':'schedule-name', 'settings.timezone':'schedule-timezone', 'settings.schedule.at':'schedule-at',
  'settings.schedule.days':'schedule-days', 'settings.schedule.expression':'schedule-expression', 'settings.schedule.every':'schedule-every', 'settings.schedule.anchor':'schedule-anchor'
};
function showScheduleErrors(error) {
  for (const element of document.querySelectorAll('[data-error-for]')) element.textContent = '';
  const inputs = Object.entries(error?.fields || {}).map(([name, message]) => [fieldInputs[name], message]).filter(([id]) => $('[data-error-for="' + id + '"]'));
  for (const [id, message] of inputs) $('[data-error-for="' + id + '"]').append(message);
  $('#schedule-errors').innerHTML = error && !inputs.length ? '<p class="notice">' + esc(error.message) + '</p>' : '';
  const first = inputs[0]?.[0] === 'schedule-days' ? $('[data-day]') : inputs[0] && $('#' + inputs[0][0]);
  first?.focus();
}
async function saveSchedule() {
  if (draft.hadScript && draft.type !== 'script' && !confirm('Saving removes next.js, because only a JavaScript schedule uses it. Continue?')) return;
  showScheduleErrors(null);
  const submitted = draft, body = draftBody(draft), form = $('#schedule-form');
  let failure;
  form.inert = true; // Text typed during the request would be lost.
  try {
    if (draft.original) await request('schedules/' + encode(draft.original),'PUT',body,{'If-Match':draft.tag});
    else await request('schedules','POST',body);
  } catch (error) { failure = error; }
  form.inert = false;
  if (draft !== submitted) return; // The editor was closed meanwhile.
  if (failure) await handleSaveError(failure, body);
  else scheduleSaved(body.id);
}
function scheduleSaved(id) {
  draft = null;
  scheduleMessage = 'Schedule saved.';
  location.hash = scheduleHref(id);
}
async function handleSaveError(error, body) {
  if (error.status === 404 && draft.original) {
    draft = {...draft, original:null, tag:null, idEdited:true, enabled:false, hadScript:false, dirty:true, saved:null, status:null};
    history.replaceState(null, '', '#schedules/new');
    renderScheduleEditor();
    showScheduleErrors(new Error('This schedule was removed while you were editing. Your draft is kept. Saving creates it again, turned off.'));
    return;
  }
  if (!['revision_changed','id_exists'].includes(error.code)) {
    showScheduleErrors(error.status ? error : new Error('NightAgent could not be reached. Your draft is kept, so try again.'));
    return;
  }
  // An earlier attempt may have been stored even though its response was lost.
  const submitted = draft;
  const current = await request('schedules/' + encode(body.id));
  if (draft !== submitted) return;
  const conflicts = conflictingFields(current.result, body);
  if (!conflicts.length) return scheduleSaved(body.id);
  if (error.code === 'id_exists') return showScheduleErrors(error);
  draft.conflict = {...current, fields:conflicts};
  showConflict();
}
// Sorted keys, because the server and the form order them differently.
const ruleText = rule => rule && JSON.stringify(rule, Object.keys(rule).sort());
const comparedFields = {
  Name: body => body.settings?.name, Enabled: body => body.settings?.enabled, 'Time zone': body => body.settings?.timezone,
  Timing: body => ruleText(body.settings?.schedule), 'prompt.md': body => body.prompt, 'next.js': body => body.script
};
const conflictingFields = (saved, mine) => Object.keys(comparedFields).filter(name => comparedFields[name](saved) !== comparedFields[name](mine));

function showConflict() {
  const element = $('#schedule-conflict');
  if (!draft.conflict) { element.innerHTML = ''; return; }
  const {result, fields} = draft.conflict;
  const mine = draftBody(draft);
  // Lines that the other version does not have are marked.
  const split = text => String(text ?? '').split(/\r?\n/);
  const lines = (text, other) => split(text ?? '(none)').map(line => split(other).includes(line) ? esc(line) : '<mark>' + esc(line) + '</mark>').join('\n');
  element.innerHTML = '<section class="panel"><h2 tabindex="-1">This schedule changed while you were editing</h2><p class="subtle">Choose what to keep for each difference. Nothing is saved until you select Save changes.</p>' +
    fields.map(name => {
      const read = comparedFields[name];
      const untouched = draft.saved && read(draft.saved) === read(mine);
      return '<fieldset class="conflict"><legend>' + name + '</legend>' + [['saved','Saved version',read(result),read(mine)],['mine','Your draft',read(mine),read(result)]].map(([value, label, text, other]) =>
        '<label><span><input type="radio" name="conflict-' + esc(name) + '" value="' + value + '"' + ((value === 'saved') === !!untouched ? ' checked' : '') + '> ' + label + '</span><pre class="log">' + lines(text, other) + '</pre></label>').join('') + '</fieldset>';
    }).join('') + '<div class="actions">' + button('Apply selected changes','apply-conflict',{primary:true}) + button('Reload saved version','reload-draft') + '</div></section>';
  $('h2', element).focus();
}
function applyConflict() {
  const {result, tag, fields} = draft.conflict;
  const keep = name => fields.includes(name) && $('input[name="conflict-' + name + '"]:checked').value === 'saved';
  const saved = draftFrom({result, tag});
  draft = {...draft, tag, saved:result, hadScript:saved.hadScript, conflict:null,
    ...(keep('Name') ? {name:saved.name} : {}), ...(keep('Enabled') ? {enabled:saved.enabled} : {}), ...(keep('Time zone') ? {timezone:saved.timezone} : {}),
    ...(keep('Timing') ? {type:saved.type,rule:saved.rule} : {}), ...(keep('prompt.md') ? {prompt:saved.prompt} : {}), ...(keep('next.js') ? {script:saved.script} : {})};
  renderScheduleEditor();
  notify('Your draft now starts from the current version. Review it, then save.');
}
// Returns false when the user stays with an unsaved draft.
function leaveScheduleEditor() {
  if (!draft) return true;
  const here = draft.original ? scheduleHref(draft.original,'edit') : '#schedules/new';
  if (location.hash === here) return true;
  if (draft.dirty && !confirm('Discard your unsaved changes?')) {
    history.replaceState(null, '', here);
    return false;
  }
  draft = null;
  return true;
}

const scheduleActions = {
  'more-schedules': async cursor => {
    try { await loadSchedules(routeVersion, {cursor}); }
    catch (error) {
      if (error.code !== 'list_changed') throw error;
      await loadSchedules(routeVersion);
    }
  },
  'clear-filters': () => { scheduleFilters = {q:'',state:'',type:''}; return route(); },
  'reload-schedule': () => route(),
  'toggle-schedule': toggleSchedule,
  recalculate: async () => {
    await api('schedules/' + encode(scheduleDetail.id) + '/recalculate','POST',{},{'If-Match':scheduleDetail.tag});
    await refreshScheduleStatus(routeVersion);
  },
  'more-history': async () => {
    const version = routeVersion;
    const result = await api('schedules/' + encode(scheduleDetail.id) + '/runs?cursor=' + scheduleDetail.cursor);
    if (version !== routeVersion) return;
    scheduleDetail = {...scheduleDetail, history:[...scheduleDetail.history, ...result.items], cursor:result.next_cursor};
    showHistory();
  },
  'script-example': () => {
    draft = {...draft, script:exampleScript, dirty:true};
    renderRuleFields();
    requestPreview();
  },
  'preview-schedule': () => {
    $('#schedule-preview').innerHTML = '<p class="subtle">Running the script…</p>';
    return showPreview(++previewVersion);
  },
  'read-raw': () => {
    let settings;
    try { settings = JSON.parse($('#schedule-raw').value); } catch (error) { throw new Error('This is not valid JSON yet. ' + error.message); }
    draft = {...draft, ...draftFields(settings, draft), raw:null, dirty:true};
    renderScheduleEditor();
  },
  'apply-conflict': applyConflict,
  'reload-draft': () => {
    if (!confirm('Discard your draft and load the saved version?')) return;
    draft = null;
    return route();
  }
};

window.addEventListener('beforeunload', event => { if (draft?.dirty) event.preventDefault(); });
// Live data only. Definitions and the editor are never replaced by polling.
let pollFailed = false;
async function refreshSchedules() {
  const [view, id, action] = getRoute();
  if (document.hidden || view !== 'schedules' || page.inert || shownRoute && (action || id === 'new')) return;
  const version = routeVersion;
  if (!shownRoute) { // After a failed load. The sidebar shows a lost connection.
    await schedulesView(version).catch(() => {});
    return;
  }
  try {
    const shown = scheduleList?.items.length || 0;
    // A longer list only changes on request.
    if (!id && $('#schedule-list') && shown <= maxPageSize) await loadSchedules(version, {limit:Math.max(schedulesPerPage, shown)});
    if (id && scheduleDetail?.id === id && $('#schedule-live')) await Promise.all([refreshScheduleStatus(version), refreshHistory(version)]);
    if (pollFailed && version === routeVersion) notify();
    pollFailed = false;
  } catch (error) {
    pollFailed = true;
    if (version === routeVersion) notify(error.message, true);
  }
}
async function pollSchedules() {
  await refreshSchedules();
  setTimeout(pollSchedules, schedulePollMs); // One at a time, so a slow answer cannot replace newer input.
}
setTimeout(pollSchedules, schedulePollMs);
