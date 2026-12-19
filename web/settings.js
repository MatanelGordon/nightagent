'use strict';

// The Settings page. Shared helpers such as api, esc, button and header are in app.js, and the tabs
// and the text of every "i" in settings-help.js.

let settingsData = null;
let settingsMessage = ''; // the result of the last save or connection test
let settingsChanged = false;
let settingsTab = 'schedule'; // the open section stays open across saves and other views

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
// A test can end after a save or after another view, so the message outlives the element that shows it.
function showSettingsMessage(text) {
  settingsMessage = text;
  const output = $('#settings-result');
  if (output) output.textContent = text;
}
async function settingsView(version) {
  settingsData = await api('settings');
  if (version !== routeVersion) return;
  settingsChanged = false;
  const settings = settingsData;
  shownRoute = null; // saved values replace what is in the form
  render(header('Settings', 'Configure this NightAgent service.') +
    '<section class="panel"><div class="actions">' + button('Test harness','test',{value:'harness'}) + button('Test vLLM connection','test',{value:'vllm'}) +
    '</div><p id="settings-result" class="settings-result" role="status">' + esc(settingsMessage) + '</p>' +
    (settings.restart_required ? '<p id="restart-note" class="settings-result">Restart NightAgent to apply listener or path changes.</p>' : '') + '</section>' +
    '<form id="settings-form" novalidate><div class="tabs settings-tabs" role="tablist" aria-label="Settings">' +
    Object.entries(settingTabs).map(([section,title]) => '<button type="button" role="tab" id="tab-' + section + '" data-tab="' + section + '" aria-controls="panel-' + section + '">' + esc(title) + '</button>').join('') + '</div>' +
    Object.keys(settingTabs).map(section => '<section class="panel" role="tabpanel" id="panel-' + section + '" aria-labelledby="tab-' + section + '">' + (section === 'harness' ? presetButtons(settings.harness_presets) : '') +
      '<div class="settings-grid">' + Object.keys(settingHelp[section]).map(name => settingField(section, name)).join('') + '</div></section>').join('') +
    '<div class="actions"><button class="btn primary" type="submit">Save settings</button><small>Saves the changes in all tabs.</small></div></form>', () => showTab(settingsTab));
}
const hostOnly = ['recurring.scripts_enabled'];
function settingField(section, name) {
  const key = section + '.' + name;
  const value = settingsData.values[section][name] ?? []; // only a list that is empty in the file comes as null
  const origin = settingsData.environment[key];
  const locked = origin || hostOnly.includes(key);
  const id = 'setting-' + section + '-' + name;
  const type = Array.isArray(value) ? 'list' : typeof value;
  const shown = type !== 'list' ? value : section === 'harness' ? formatWords(value) : JSON.stringify(value);
  const kind = ['report.token','server.password'].includes(key) ? 'password' : type === 'number' ? 'number' : 'text';
  return '<div class="field' + (type === 'list' || name.endsWith('pattern') ? ' wide' : '') + '"><div class="field-label"><label for="' + id + '">' + esc(human(name)) + '</label>' +
    '<span class="help"><button type="button" class="info" aria-label="About ' + esc(human(name)) + '" aria-describedby="' + id + '-help">' + icon('info') + '</button>' +
    '<span class="tip" role="tooltip" id="' + id + '-help">' + esc(settingHelp[section][name]) + '</span></span></div>' +
    '<input id="' + id + '" aria-describedby="' + id + '-help" data-key="' + esc(key) + '" data-type="' + type + '"' + (locked ? ' data-environment="true"' : '') +
    (type === 'boolean' ? ' type="checkbox"' + (value ? ' checked' : '') + (locked ? ' disabled' : '') :
      ' type="' + kind + '"' + (type === 'number' ? ' step="any"' : '') + ' class="mono" value="' + esc(shown) + '"' + (locked ? ' readonly' : '')) + '>' +
    (origin ? '<small class="mono">Environment · ' + esc(origin) + '</small>' : '') + '</div>';
}
function showTab(section) {
  settingsTab = section;
  for (const tab of page.querySelectorAll('[role=tab]')) {
    const open = tab.dataset.tab === section;
    tab.setAttribute('aria-selected', open);
    tab.tabIndex = open ? 0 : -1;
    $('#' + tab.getAttribute('aria-controls')).hidden = !open;
  }
}
function readSetting(input, name, isCommand) {
  if (input.dataset.type === 'boolean') return input.checked;
  if (input.dataset.type === 'number' && input.value === '') throw new Error(name + ' requires a number.');
  if (input.dataset.type === 'number') return Number(input.value);
  if (input.dataset.type !== 'list') return input.value;
  let items;
  try { items = isCommand ? parseWords(input.value,name) : JSON.parse(input.value); }
  catch (error) { throw isCommand ? error : new Error(name + ' requires a JSON array.'); }
  if (!Array.isArray(items)) throw new Error(name + ' requires a JSON array.');
  return items;
}
// A mistake can be in a tab that is not open.
function showMistake(input) {
  if (!input) return;
  showTab(input.dataset.key.split('.')[0]);
  input.focus();
}
// Every error of the service about a setting names it, such as "server.port".
const namedSetting = message => (message.match(/[a-z]+\.[a-z_]+/g) || []).map(key => $('[data-key="' + key + '"]',page)).find(Boolean);
function settingsInput(target) {
  if (target.form?.id === 'settings-form') settingsChanged = true;
}
async function testConnection(kind) {
  if (settingsChanged) {
    $('#settings-result').textContent = 'Save your changes first. The test uses the saved settings.';
    return;
  }
  showSettingsMessage('Testing…');
  try {
    const result = await api('test/' + kind,'POST');
    showSettingsMessage([result.harness,result.model,result.result,result.latency_ms + ' ms'].filter(Boolean).join(' · '));
  } catch (error) { showSettingsMessage(error.message); }
}
// The buttons of the page, by their data-action.
const settingsActions = {preset: applyPreset, test: testConnection};
async function saveSettings(form, version) {
  $('#settings-result').textContent = '';
  const result = {};
  for (const input of form.querySelectorAll('[data-key]:not([data-environment])')) {
    const [section,key] = input.dataset.key.split('.');
    try { (result[section] ||= {})[key] = readSetting(input,human(key),section === 'harness'); }
    catch (error) { showMistake(input); throw error; }
  }
  const saved = await api('settings','PUT',result).catch(error => { showMistake(namedSetting(error.message)); throw error; });
  settingsMessage = 'Settings saved.';
  if (version === routeVersion) await settingsView(version);
  notify(saved.restart_required ? 'Settings saved. Restart NightAgent to apply listener or path changes.' : 'Settings saved.');
}
