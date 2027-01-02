<script lang="ts">
  import Dialog from '../../lib/ui/Dialog.svelte';
  import { duration } from '../../lib/format';
  import { onMount, tick } from 'svelte';
  import { requestJSON } from '../../lib/api';
  import { notify, resolve, resolveLoadsOnDestroy } from '../../lib/notices';
  import { readStatus } from '../../lib/page-reads';
  import { parseHash, settingsAddress, settingsLocation, type ModelsView } from '../../lib/router';
  import type { StartState } from '../../lib/runs';
  import NoWeekdayLeft from './NoWeekdayLeft.svelte';
  import SettingsConflict from './SettingsConflict.svelte';
  import { clone, hoursKeys, same, saveSettings, valueIn, withValues, type SaveQuestion } from './settings-save';
  import Empty from '../../lib/ui/Empty.svelte';
  import Notice from '../../lib/ui/Notice.svelte';
  import Icon from '../../lib/ui/Icon.svelte';
  import { guardLeave, pushEntry } from '../../lib/ui/leave-guard';
  import FoldersSettings from './folders/FoldersSettings.svelte';
  import type { FoldersState } from './folders/types';
  import { listText, parseList } from './list-field';
  import { formFor, isAdvanced, helpFor, keysFor, labelFor, unitFor, plainKeysFor, sectionFor, sections, type SectionID, type SettingsValues } from './metadata';
  import ConnectSettings from './ConnectSettings.svelte';
  import ModelsSettings from './ModelsSettings.svelte';
  import SourcesSettings from './SourcesSettings.svelte';
  import ProjectsSettings from '../projects/ProjectsSettings.svelte';
  import SettingFieldLabel from './SettingFieldLabel.svelte';
  import OutputNote from './OutputNote.svelte';

  import { daysValue, otherEntries, pickedDays, samePicks } from './schedule-window';
  import AssistantPrompt from './AssistantPrompt.svelte';
  import type { AssistChange, AssistInfo } from './assistant';
  import Switch from '../../lib/ui/Switch.svelte';
  import ClockField from './ClockField.svelte';
  import HoursForm from './HoursForm.svelte';
  import { windowsOf } from './hours-windows';
  import SettingsAssistant from './SettingsAssistant.svelte';
  import { showTheme } from '../../lib/theme';
  import ThemePicker from './ThemePicker.svelte';

  type Preset = { name: string; command: string[]; resume_command: string[]; resume_args: string[]; unattended?: string };
  // A saved setting that the service could not check. The key of setting stands in text.
  type Warning = { setting: string; text: string };
  type SettingsResponse = { values: SettingsValues; environment: Record<string, string>; harness_presets: Preset[]; restart_required?: boolean; warnings?: Warning[]; etag: string };
  export let title = 'Settings';
  const pageActive = resolveLoadsOnDestroy();
  let data: SettingsResponse | null = null;
  let draft: SettingsValues = {};
  let saved: SettingsValues = {};
  const initialLocation = settingsLocation(window.location.hash);
  let section: SectionID = initialLocation.section;
  let modelsView = initialLocation.modelsView;
  // On a phone Settings is two pages: the list of sections, and one section with a way back. listed says which.
  // Wider screens show both, whatever it says. An address without a section opens the list.
  const bare = () => !parseHash(window.location.hash).params.section;
  let listed = bare();
  let loading = true;
  let error = '';
  let start: StartState | undefined;
  let startReads = 0;
  let startAnswered = 0;
  let fieldError: { key: string; text: string } | null = null;
  let changed = new Set<string>();
  let saving = false;
  let question: SaveQuestion<SettingsResponse> | null = null;
  const latestShown = 'The form shows the latest settings. Nothing was saved.';
  let message = '';
  let testMessage = '';
  let restartRequired = false;
  let warnings: Warning[] = [];
  // The Settings assistant: what the service says about it, read when the panel or its tab is opened.
  let assist: AssistInfo | null = null;
  let assistError = '';
  let assistAsked = false;
  async function loadAssist() {
    if (assistAsked) return;
    assistAsked = true;
    try { assist = await requestJSON<AssistInfo>('settings/assist'); assistError = ''; }
    catch (reason) { assistAsked = false; assistError = reason instanceof Error ? reason.message : String(reason); }
  }
  $: if (section === 'assistant' && data) void loadAssist();
  // The chosen proposals become ordinary unsaved edits: Save stays the owner's.
  function applyAssist(changes: AssistChange[]) {
    const counts = new Map<string, number>();
    let count = 0;
    for (const change of changes) {
      if (data?.environment[change.key] || change.key === 'recurring.scripts_enabled') continue;
      setValue(change.key, change.value);
      const title = sections.find((item) => item.id === sectionFor(change.key.split('.')[0], change.key.split('.')[1]))?.title ?? '';
      counts.set(title, (counts.get(title) ?? 0) + 1);
      count += 1;
    }
    if (!count) return 'Nothing was put into the form.';
    if (counts.size === 1) {
      const target = sections.find((item) => counts.has(item.title));
      if (target) show(target.id);
    }
    const where = [...counts].map(([title, n]) => `${title} (${n})`).join(', ');
    return `${count} ${count === 1 ? 'change is' : 'changes are'} in the form: ${where}. Check ${count === 1 ? 'it' : 'them'}, then press Save.`;
  }
  let leaveOpen = false;
  let pendingLeave: (() => void) | null = null;
  let folderState: FoldersState = { blocked: false, paths: 0 };
  let foldersPage: FoldersSettings | undefined;
  $: current = sections.find((item) => item.id === section) ?? sections[0];
  $: if (section === 'schedule') void loadStart();
  $: if (section === 'harness') void loadWarnings();
  // The page wears the theme of the form at once. Leaving Settings brings the saved one back.
  const themeOf = (values: SettingsValues) => String(valueIn(values, 'ui.theme') ?? '');
  $: if (data) showTheme(themeOf(draft));

  // The template calls valueIn with draft itself, so a legacy-mode {@const} recomputes when draft changes.
  function valueFor(key: string) { return valueIn(draft, key); }
  function setValue(key: string, value: unknown) {
    if (fieldError?.key === key) fieldError = null;
    const [group, name] = key.split('.');
    draft = { ...draft, [group]: { ...draft[group], [name]: value } };
    const next = new Set(changed);
    if (JSON.stringify(value) === JSON.stringify(saved[group]?.[name])) next.delete(key); else next.add(key);
    changed = next;
    message = '';
  }
  // Picking the same days as were saved is no change, even when the saved list was in another order.
  function setDays(key: string, next: unknown[]) {
    const before = valueIn(saved, key);
    const same = samePicks(pickedDays(next), pickedDays(before)) && JSON.stringify(otherEntries(next)) === JSON.stringify(otherEntries(before));
    setValue(key, same ? clone(before) : daysValue(pickedDays(next), otherEntries(next)));
  }
  // The form of the working hours shows its settings itself. One line of it is the three simple ones. While
  // schedule.windows has rows, the rows are the working hours: what was changed in the three and not saved is
  // not shown, not counted and not sent.
  const [, ...simpleKeys] = hoursKeys;
  const hoursFormKeys = [...hoursKeys, 'schedule.timezone'];
  const waits = (key: string, values: SettingsValues) => simpleKeys.includes(key) && windowsOf(values.schedule).length > 0;
  const pendingOf = (keys: Set<string>, values: SettingsValues) => [...keys].filter((key) => !waits(key, values));
  $: pending = pendingOf(changed, draft);
  // The same for a function, which may run before the line above did.
  const unsaved = () => pendingOf(changed, draft);
  $: shownKeys = plainKeysFor(draft, section).filter((key) => key === hoursKeys[0] || !hoursFormKeys.includes(key));
  // The folder for prompts without a project has a part of its own, with the note that names it.
  const projectless = (key: string) => key === 'harness.output_dir' || key === 'harness.output_per_step';
  $: fieldGroups = [
    { advanced: false, projectless: false, keys: shownKeys.filter((key) => !isAdvanced(key) && !projectless(key)) },
    { advanced: false, projectless: true, keys: shownKeys.filter(projectless) },
    { advanced: true, projectless: false, keys: shownKeys.filter(isAdvanced) }
  ];
  // The note is read again when the saved folder or the saved path of the note changes.
  $: noteRevision = `${valueIn(saved, 'harness.output_dir') ?? ''}\n${valueIn(saved, 'harness.output_note') ?? ''}`;
  let advancedOpen = false;
  // A value that Save refused is shown, also behind the disclosure.
  $: if (fieldError && isAdvanced(fieldError.key)) advancedOpen = true;
  // A warning is about the saved value: it waits while the field has its own error or an unsaved change.
  const warningOf = (key: string, list: Warning[], refused: typeof fieldError, edited: Set<string>) => refused?.key === key || edited.has(key) ? undefined : list.find((item) => item.setting === key);
  $: warned = new Set(sections.filter((item) => keysFor(draft, item.id).some((key) => warningOf(key, warnings, fieldError, changed))).map((item) => item.id));
  const warningText = (item: Warning) => item.text.split(item.setting).join(labelFor(item.setting));
  $: if (shownKeys.some((key) => isAdvanced(key) && warningOf(key, warnings, fieldError, changed))) advancedOpen = true;
  const byLine = (key: string) => formFor(key) === 'lines' || formFor(key) === 'numbers';
  function isList(key: string, value: unknown) { return Array.isArray(value) || key === 'budget.exit_codes'; }
  function shown(value: unknown, key: string) {
    if (byLine(key)) return listText(value);
    if (isList(key, value)) {
      const items = Array.isArray(value) ? value : [];
      return key.startsWith('harness.') ? items.map((item) => /[\s"'\\]/.test(String(item)) ? JSON.stringify(item) : item).join(' ') : JSON.stringify(items);
    }
    return String(value ?? '');
  }
  function parseWords(text: string) {
    text = text.trim();
    if (!text) return [];
    if (text.startsWith('[')) {
      try {
        const parsed = JSON.parse(text);
        if (!Array.isArray(parsed)) throw new Error('requires a JSON array.');
        return parsed;
      } catch {
        if (!text.endsWith(']')) throw new Error('should be typed without brackets.');
        text = text.slice(1, -1);
        const matches = text.match(/(?:[^\s,"']|"[^"]*"|'[^']*')+/g) ?? [];
        return matches.map((item) => item.replace(/^(?:"([^"]*)"|'([^']*)')$/, (_all, double, single) => double ?? single));
      }
    }
    const matches = text.match(/(?:[^\s"']|"[^"]*"|'[^']*')+/g) ?? [];
    if ((text.match(/"/g)?.length ?? 0) % 2 || (text.match(/'/g)?.length ?? 0) % 2) throw new Error('has an unclosed quote.');
    if (/\\["'\s]/.test(text)) throw new Error('does not use backslashes for quoting.');
    return matches.map((item) => item.replace(/^(["'])(.*)\1$/, '$2'));
  }
  function inputValue(key: string, text: string, checked = false) {
    const current = valueFor(key);
    const savedValue = valueIn(saved, key);
    const valueType = savedValue === undefined ? current : savedValue;
    try {
      if (typeof valueType === 'boolean') setValue(key, checked);
      else if (typeof valueType === 'number') setValue(key, text === '' ? '' : Number(text));
      else if (isList(key, valueType)) {
        const parsed = byLine(key) ? parseList(text, formFor(key) === 'numbers') : key.startsWith('harness.') ? parseWords(text) : JSON.parse(text);
        if (!Array.isArray(parsed)) throw new Error('requires a JSON array.');
        setValue(key, parsed);
      }
      else setValue(key, text);
    } catch (reason) { fieldError = { key, text: `${labelFor(key)} ${reason instanceof Error ? reason.message : String(reason)}` }; }
  }

  // take shows the settings of an answer, with what the form says about keys on top.
  function take(next: SettingsResponse, keys: string[] = []) {
    data = next;
    saved = next.values;
    draft = withValues(saved, draft, keys);
    changed = new Set(keys.filter((key) => !same(valueIn(draft, key), valueIn(saved, key))));
    restartRequired = !!next.restart_required;
    warnings = next.warnings ?? [];
  }

  // A disk can be mounted, or go away, while the page is open. Only the notices are taken from the answer, and
  // not when a save was answered meanwhile.
  async function loadWarnings() {
    if (!data || document.visibilityState === 'hidden') return;
    const before = data;
    const next = await requestJSON<SettingsResponse>('settings').catch(() => null);
    if (next && pageActive() && data === before) warnings = next.warnings ?? [];
  }

  async function load() {
    loading = true;
    try {
      const next = await requestJSON<SettingsResponse>('settings');
      if (!pageActive()) return;
      take(next);
      error = '';
      fieldError = null;
    } catch (reason) { if (pageActive()) error = reason instanceof Error ? reason.message : String(reason); }
    finally { if (pageActive()) loading = false; }
  }

  // The dialog about no weekday left shows whether a run can start. An answer is dropped when a later request was answered first.
  async function loadStart() {
    if (section !== 'schedule' || !pageActive()) return;
    const read = ++startReads;
    const next = await readStatus(undefined, null).then((status) => status.start, () => undefined);
    if (read < startAnswered) return;
    startAnswered = read;
    start = next;
  }

  // Everything that saves goes through here, also when it goes on after a question.
  async function save() {
    if (!data) return;
    saving = true;
    question = null;
    fieldError = null;
    const submitted = clone(draft);
    const editable = () => unsaved().filter((key) => !data?.environment[key] && key !== 'recurring.scripts_enabled');
    const keys = editable();
    try {
      const answer = await saveSettings(data, submitted, keys, () => withValues({}, draft, editable()));
      if (!('saved' in answer)) {
        if (!pageActive()) throw new Error('Saving them needs an answer on the Settings page.');
        ask(answer);
        return;
      }
      // Nothing was sent when another tab saved meanwhile and every submitted value was changed again here.
      const sent = answer.sent.length > 0;
      if (sent) resolve('action:settings-save');
      if (!pageActive()) return;
      // What was changed during the save, or could not be sent, stays in the form.
      take(answer.saved, [...new Set([...keys, ...changed])].filter((key) => !answer.sent.includes(key) || !same(valueIn(draft, key), valueIn(submitted, key))));
      message = sent ? 'Settings saved.' : unsaved().length ? 'Nothing was saved yet: press Save again.' : latestShown;
      if (sent) await loadStart();
    } catch (reason) {
      const problem = reason instanceof Error ? reason.message : String(reason);
      if (!pageActive()) {
        notify({ tone: 'error', text: 'The settings were not saved. Try again.', detail: problem, key: 'action:settings-save' });
        return;
      }
      const named = /([a-z]+\.[a-z_]+)/.exec(problem)?.[1];
      const target = named ? sections.find((item) => keysFor(draft, item.id).includes(named)) : undefined;
      if (named && target) {
        fieldError = { key: named, text: problem };
        show(target.id);
        await tick();
      }
      // One of the three simple settings has no field while there are rows, so the notice says what no field can.
      const field = named && target ? document.querySelector<HTMLElement>(`[data-key="${named}"]`) : null;
      if (field) field.focus();
      else notify({ tone: 'error', text: 'The settings were not saved. Try again.', detail: problem, key: 'action:settings-save' });
    } finally { if (pageActive()) saving = false; }
  }

  function ask(next: SaveQuestion<SettingsResponse>) {
    question = next;
    if (!('waiting' in next)) return;
    startAnswered = ++startReads;
    start = next.waiting.start;
    show('schedule');
  }
  // The rows and the weekdays decide whether there are working hours, so they go back to what was saved. With
  // rows again nothing shows the times of the one line, so those go back too; without rows their edits stay.
  function keepSchedule() {
    question = null;
    const keys = windowsOf(saved.schedule).length ? hoursKeys : ['schedule.windows', 'schedule.days'];
    for (const key of keys) if (valueIn(saved, key) !== undefined) setValue(key, clone(valueIn(saved, key)));
  }
  // settle puts what is kept of the form on top of the latest settings and goes on with the save.
  function settle(latest: SettingsResponse, kept: string[]) {
    question = null;
    take(latest, kept);
    if (unsaved().length) void save();
    else message = latestShown;
  }

  function discard() { draft = clone(saved); changed = new Set(); fieldError = null; message = 'Changes discarded.'; folderState = { blocked: false, paths: 0 }; }
  async function showSavePlan() {
    show('folders');
    await tick();
    foldersPage?.showPlan();
  }
  function applyPresetValue(key: string, value: unknown) {
    if (data?.environment[key] || key === 'recurring.scripts_enabled') return;
    setValue(key, value);
  }
  function applyPreset(preset: Preset) {
    applyPresetValue('harness.command', preset.command);
    applyPresetValue('harness.resume_command', preset.resume_command);
    applyPresetValue('harness.resume_args', preset.resume_args);
    applyPresetValue('harness.extra_args', []);
    applyPresetValue('harness.model', '');
    message = `${preset.name} is filled in. Save before testing it.`;
  }
  async function testConnection(kind: 'harness' | 'vllm') {
    if (unsaved().length) { testMessage = 'Save your changes first. The test uses saved settings.'; return; }
    testMessage = 'Testing…';
    try {
      const result = await requestJSON<{ harness?: string; model?: string; result?: string; latency_ms?: number }>(`test/${kind}`, { method: 'POST', body: {} });
      resolve(`action:test-${kind}`);
      if (!pageActive()) return;
      testMessage = [result.harness, result.model, result.result, result.latency_ms !== undefined ? duration(result.latency_ms) : ''].filter(Boolean).join(' · ');
    } catch (reason) {
      if (pageActive()) testMessage = '';
      notify({ tone: 'error', text: 'The connection test could not run. Try again.', detail: reason instanceof Error ? reason.message : String(reason), key: `action:test-${kind}` });
    }
  }
  const onPhone = () => typeof window.matchMedia === 'function' && window.matchMedia('(max-width: 619px)').matches;
  // On a phone a tapped section is a page of its own: it gets an entry in the history, so the phone's Back
  // returns to the list, and the focus goes to its way back because the tapped row is gone.
  let entered = false;
  async function openSection(id: SectionID) {
    if (!onPhone()) { show(id); return; }
    show(id, true);
    window.scrollTo?.({ top: 0 });
    await tick();
    document.querySelector<HTMLElement>('[data-section-back]')?.focus();
  }
  async function backToList() {
    listed = true;
    if (entered) window.history.back();
    else if (window.location.hash !== '#settings') window.history.replaceState(window.history.state, '', '#settings');
    entered = false;
    await tick();
    document.getElementById(`tab-${section}`)?.focus();
  }
  function show(id: SectionID, enter = false) {
    section = id;
    listed = false;
    // On a phone plain #settings is the list, so Working hours takes its long address there.
    const address = id === 'schedule' && onPhone() ? '#settings/schedule' : settingsAddress(id, modelsView);
    if (window.location.hash === address) return;
    if (enter) { pushEntry(address); entered = true; }
    else window.history.replaceState(window.history.state, '', address);
  }
  function showModelsView(view: ModelsView) {
    modelsView = view;
    const address = settingsAddress('models', view);
    if (window.location.hash !== address) window.location.hash = address;
  }
  function followAddress() {
    if (!/^#\/?settings(?:\/|$)/.test(window.location.hash)) return;
    const next = settingsLocation(window.location.hash);
    revealSection = next.section === 'sources' || next.section === 'models' ? next.section : null;
    section = next.section;
    modelsView = next.modelsView;
    listed = bare();
    entered = false;
  }
  // On a phone the sections stand above the panel, so a directly addressed list goes down to it once its
  // content is present. Before that the page is too short to go so far.
  let revealSection: SectionID | null = section === 'sources' || section === 'models' ? section : null;
  function sectionReady(id: SectionID) {
    if (revealSection !== id) return;
    revealSection = null;
    if (typeof window.matchMedia !== 'function' || !window.matchMedia('(max-width: 619px)').matches) return;
    document.getElementById(`settings-${id}`)?.scrollIntoView({ block: 'start' });
  }
  function beforeUnload(event: BeforeUnloadEvent) { if (unsaved().length) event.preventDefault(); }
  function interceptNavigation(event: MouseEvent) {
    if (!unsaved().length || event.defaultPrevented || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    const anchor = (event.target as Element | null)?.closest<HTMLAnchorElement>('a[href^="#"]');
    // Between Settings sections the page stays, and so do the changes.
    if (!anchor || parseHash(anchor.hash).id === 'settings') return;
    event.preventDefault();
    event.stopPropagation();
    pendingLeave = () => { window.location.hash = anchor.hash; };
    leaveOpen = true;
  }
  function leave() {
    changed = new Set();
    leaveOpen = false;
    pendingLeave?.();
    pendingLeave = null;
  }
  async function sectionKey(event: KeyboardEvent, id: SectionID) {
    const index = sections.findIndex((item) => item.id === id);
    const target = ({ ArrowDown: index + 1, ArrowRight: index + 1, ArrowUp: index - 1, ArrowLeft: index - 1, Home: 0, End: sections.length - 1 } as Record<string, number>)[event.key];
    if (target === undefined) return;
    event.preventDefault();
    const next = sections[Math.max(0, Math.min(sections.length - 1, target))];
    // On a phone the list is a page of its own: the keys walk it, and only a tap or Enter opens a section.
    if (!onPhone()) show(next.id);
    await tick();
    document.getElementById(`tab-${next.id}`)?.focus();
  }
  void load();
  onMount(() => {
    window.addEventListener('beforeunload', beforeUnload);
    const unguard = guardLeave({
      blocks: (hash) => unsaved().length > 0 && parseHash(hash).id !== 'settings',
      ask: (go) => { pendingLeave = go; leaveOpen = true; }
    });
    const timer = window.setInterval(loadStart, 5_000);
    document.addEventListener('visibilitychange', loadWarnings);
    return () => { window.clearInterval(timer); document.removeEventListener('visibilitychange', loadWarnings); unguard(); window.removeEventListener('beforeunload', beforeUnload); if (data) showTheme(themeOf(saved)); };
  });
</script>

<svelte:window on:hashchange={followAddress} on:click|capture={interceptNavigation} />

<!-- The list of a phone reaches both edges of the screen (-mx-4), so nothing may clip it at the sides of the page. -->
<section data-route="settings" aria-label={title} class={`min-w-0 pb-32 ${listed ? 'tab:overflow-x-clip' : 'overflow-x-clip'}`}>
  <h1 class="sr-only">{title}</h1>
  {#if loading}<Empty title="Loading settings…" state="loading" />
  {:else if error && !data}<Notice action="Try again" onclick={load}><p>{error}</p></Notice>
  {:else if data}
    <div class="mb-6 max-w-[820px]"><SettingsAssistant info={assist} infoError={assistError} values={draft} environment={data.environment} {section} onapply={applyAssist} onopen={() => void loadAssist()} onprompt={() => { show('assistant'); window.scrollTo?.({ top: 0 }); }} /></div>
    <div class="grid gap-y-6 tab:grid-cols-[184px_minmax(0,1fr)] tab:gap-x-8 desk:grid-cols-[216px_minmax(0,1fr)] desk:gap-x-12">
      <nav class={`min-w-0 tab:sticky tab:top-[76px] tab:self-start ${listed ? '' : 'max-tab:hidden'}`} aria-label="Settings sections"><ul role="tablist" aria-label="Settings" class="-mx-4 border-y border-line tab:mx-0 tab:space-y-0.5 tab:border-0">{#each sections as item}<li role="presentation" class="border-b border-line/60 tab:border-0"><button type="button" role="tab" id={`tab-${item.id}`} aria-controls={`panel-${item.id}`} aria-selected={section === item.id} tabindex={section === item.id ? 0 : -1} aria-label={warned.has(item.id) ? `${item.title}, warning` : item.title} class={`flex min-h-14 w-full items-center gap-3 px-4 max-tab:py-2 text-left hover:bg-ink-800 tab:h-9 tab:min-h-0 tab:rounded-ctl tab:px-2.5 ${section === item.id ? 'bg-ink-700 text-fg' : 'text-muted'}`} aria-current={section === item.id ? 'true' : undefined} on:click={() => openSection(item.id)} on:keydown={(event) => sectionKey(event, item.id)}><span class="min-w-0 flex-1"><span class="block text-sm font-medium tab:text-sm">{item.title}</span><span class="block text-xs text-faint tab:hidden">{item.description}</span></span>{#if keysFor(draft, item.id).some((key) => pending.includes(key))}<i class="dot bg-muted" aria-label="Unsaved changes"></i>{/if}{#if warned.has(item.id)}<i class="dot bg-warn" data-warning></i>{/if}<Icon name="chevron-right" size="tab:hidden" /></button></li>{/each}</ul></nav>
      <div class={`min-w-0 ${listed ? 'max-tab:hidden' : ''}`} data-section-page>
        <button type="button" class="btn-quiet -ml-2 mb-3 min-h-11 tab:hidden" data-section-back on:click={backToList}><Icon name="back" />All settings</button>
        <div role="tabpanel" id={`panel-${section}`} class={section === 'models' && modelsView === 'canvas' ? '' : section === 'sources' || section === 'projects' || section === 'models' || section === 'folders' || section === 'mcp' ? 'max-w-[760px]' : 'max-w-[600px]'} aria-labelledby={`tab-${section}`} tabindex={section === 'projects' ? 0 : undefined}><h2 id={`settings-${section}`} class="page-title scroll-mt-20">{current.title}</h2><p class="mt-1 text-sm text-muted">{#if section === 'projects'}A project is a name for a folder that prompts can work in. Any folder will do; git is not needed. Projects are optional: <a class="link" href="#settings/harness">prompts without one</a> run as always.{:else}{current.description}{/if}</p>
          <!-- Changed folders stay on the page behind the other sections, so that their check goes on for the save bar. -->
          {#if section === 'folders' || folderState.paths}<div hidden={section !== 'folders'}><FoldersSettings bind:this={foldersPage} values={draft} {saved} environment={data.environment} {fieldError} onvalue={setValue} onstate={(state) => { if (state.blocked !== folderState.blocked || state.paths !== folderState.paths) folderState = state; }} /></div>{/if}
          {#if section === 'sources'}<SourcesSettings onready={() => sectionReady('sources')} onschedule={() => show('schedule')} />
          {:else if section === 'projects'}<ProjectsSettings workdir={String(saved.harness?.workdir ?? '')} />
          {:else if section === 'appearance'}<ThemePicker value={themeOf(draft)} saved={themeOf(saved)} lockedBy={data.environment['ui.theme'] ?? ''} onchange={(name) => setValue('ui.theme', name)} />
          {:else if section === 'mcp'}<ConnectSettings values={draft.mcp ?? {}} changed={new Set([...changed].filter((key) => key.startsWith('mcp.')))} environment={data.environment} refused={fieldError?.key.startsWith('mcp.') ? fieldError : null} onchange={setValue} />
          {:else}
            {#if section === 'models'}<ModelsSettings view={modelsView} onview={showModelsView} onready={() => sectionReady('models')} />{/if}
            <div class={section === 'models' ? 'max-w-[760px]' : ''}>
            {#if section === 'models'}<h3 class="subheading mt-8 border-t border-line pt-6">Report generation</h3><p class="mt-1 text-xs text-muted">Timing and templates shared by every report.</p>{/if}
            {#if section === 'assistant'}<p class="mt-4 text-sm text-muted" data-assist-status>{#if assist?.ready}The assistant asks {assist.model}{assist.host ? ` at ${assist.host}` : ''}. Choose another model with the use Settings assistant in Settings › LLM models.{:else if assist}{assist.reason}{:else if assistError}{assistError}{:else}Looking for its model…{/if}</p>{/if}
            {#if section === 'folders'}<h3 class="subheading mt-8 border-t border-line pt-6">Names and limits</h3>{/if}
            {#if section === 'harness' && data.harness_presets.length}<div class="mt-5"><span class="label">Fill in a harness</span><div class="mt-1 flex flex-wrap gap-2">{#each data.harness_presets as preset}<button type="button" class="btn" on:click={() => applyPreset(preset)}>{preset.name}</button>{/each}</div></div>{/if}
            {#each fieldGroups as group}{#if group.keys.length}{@const waiting = group.advanced ? pending.filter((key) => group.keys.includes(key)).length : 0}
            {#if group.projectless}<h3 class="subheading mt-8 border-t border-line pt-6">Prompts without a project</h3>{/if}
            <svelte:element this={group.advanced ? 'details' : 'div'} data-advanced={group.advanced || undefined} open={group.advanced ? advancedOpen : undefined} class={group.advanced ? 'mt-6 border-t border-line pt-4' : ''} on:toggle={(event: Event) => { if (group.advanced) advancedOpen = (event.currentTarget as HTMLDetailsElement).open; }}>
            {#if group.advanced}<summary class="cursor-pointer text-sm font-medium text-muted hover:text-fg max-tab:py-3">Advanced{#if waiting}<span data-advanced-changed class="ml-2 font-normal">{waiting} {waiting === 1 ? 'change' : 'changes'}</span>{/if}</summary>{/if}
            <div class="mt-6 grid gap-5 desk:grid-cols-2">{#each group.keys as key}
              {@const value = valueIn(draft, key)}{@const savedValue = valueIn(saved, key)}{@const locked = !!data.environment[key] || key === 'recurring.scripts_enabled'}{@const help = helpFor(key)}{@const warn = warningOf(key, warnings, fieldError, changed)}
              <div class:desk:col-span-2={isList(key, savedValue) || String(key).includes('pattern') || key === 'assistant.prompt'} class="min-w-0">{#if key === hoursKeys[0]}<HoursForm schedule={draft.schedule} environment={data.environment} error={fieldError && hoursFormKeys.includes(fieldError.key) ? fieldError : null} onset={(name, next) => name === 'schedule.days' ? setDays(name, next as unknown[]) : setValue(name, next)} />
                {:else}<SettingFieldLabel id={`setting-${key.replace('.', '-')}`} label={labelFor(key)} {help}>{#if locked}<span class="ml-auto text-xs text-faint">Locked</span>{/if}</SettingFieldLabel>
                {#if key === 'folders.schedule_by_name'}<Switch id={`setting-${key.replace('.', '-')}`} data-key={key} class="-ml-1.5 mt-1" label={labelFor(key)} checked={value === true} disabled={locked} aria-invalid={fieldError?.key === key ? 'true' : undefined} onchange={(on) => inputValue(key, '', on)} />
                {:else if key === 'assistant.prompt' && typeof savedValue === 'string'}<AssistantPrompt invalid={fieldError?.key === key} id={`setting-${key.replace('.', '-')}`} value={String(value ?? '')} shipped={assist ? assist.default_prompt : null} max={assist?.prompt_chars ?? 20000} {locked} oninput={(text) => inputValue(key, text)} />
                {:else if key === 'budget.cutoff' && typeof savedValue === 'string'}<ClockField optional invalid={fieldError?.key === key} id={`setting-${key.replace('.', '-')}`} {key} value={shown(value, key)} {locked} oninput={(text) => inputValue(key, text)} />
                {:else if typeof savedValue === 'boolean'}<input id={`setting-${key.replace('.', '-')}`} data-key={key} type="checkbox" checked={value === true} aria-invalid={fieldError?.key === key ? 'true' : undefined} disabled={locked} class="mt-2 size-5" on:change={(event) => inputValue(key, '', event.currentTarget.checked)}>
                {:else if byLine(key)}<textarea id={`setting-${key.replace('.', '-')}`} data-key={key} class="input mt-1 min-h-20 font-mono" rows={Math.max(3, shown(value, key).split('\n').length + 1)} spellcheck="false" value={shown(value, key)} readonly={locked} aria-readonly={locked} aria-invalid={fieldError?.key === key ? 'true' : undefined} aria-describedby={warn ? `setting-${key.replace('.', '-')}-warning` : undefined} on:input={(event) => inputValue(key, event.currentTarget.value)}></textarea>
                {:else}{@const unit = unitFor(key)}<div class="mt-1 flex items-center gap-2"><input id={`setting-${key.replace('.', '-')}`} data-key={key} class="input min-w-0 flex-1 font-mono" aria-describedby={[unit ? `setting-${key.replace('.', '-')}-unit` : '', warn ? `setting-${key.replace('.', '-')}-warning` : ''].filter(Boolean).join(' ') || undefined} type={key === 'report.token' || key === 'server.password' ? 'password' : typeof savedValue === 'number' ? 'number' : 'text'} value={shown(value, key)} readonly={locked} aria-readonly={locked} aria-invalid={fieldError?.key === key ? 'true' : undefined} on:input={(event) => inputValue(key, event.currentTarget.value)}>{#if unit}<span id={`setting-${key.replace('.', '-')}-unit`} data-unit class="flex-none text-sm text-muted">{unit}</span>{/if}</div>{/if}
                {#if warn}<p id={`setting-${key.replace('.', '-')}-warning`} class="mt-1 break-words text-xs text-warn" role="status">{warningText(warn)}</p>{/if}
                {#if fieldError?.key === key}<p id={`setting-${key.replace('.', '-')}-error`} class="mt-1 break-words text-xs text-bad" role="alert">{fieldError.text}</p>{/if}
                {#if data.environment[key]}<p class="help mt-1">Set by <span class="font-mono">{data.environment[key]}</span></p>{/if}{/if}
              </div>
            {/each}</div>{#if group.projectless}<OutputNote folder={String(valueIn(draft, 'harness.output_dir') ?? '')} savedFolder={String(valueIn(saved, 'harness.output_dir') ?? '')} perStep={valueIn(draft, 'harness.output_per_step') === true} revision={noteRevision} busy={saving} />{/if}</svelte:element>{/if}{/each}
            {#if section === 'harness'}<div class="mt-6 flex flex-wrap items-center gap-3"><button type="button" class="btn" on:click={() => testConnection('harness')}>Test harness</button>{#if testMessage}<p role="status">{testMessage}</p>{/if}</div>{/if}
            </div>
          {/if}
        </div>
        {#if restartRequired}<p id="restart-note" class="mt-4 text-warn" role="status">Restart NightAgent to apply listener or path changes.</p>{/if}
        {#if message}<p class="mt-4 text-muted" role="status">{message}</p>{/if}
      </div>
    </div>
    <div data-notice-floor class="float fixed inset-x-4 max-tab:[&_button]:min-h-11 bottom-[calc(72px+env(safe-area-inset-bottom))] z-20 flex items-center gap-2 px-2 py-2 pl-4 tab:bottom-6 tab:left-[304px] tab:right-6 tab:max-w-[600px] desk:left-[520px]" role="region" aria-label={pending.length ? 'Unsaved changes' : 'Save settings'}><p class="min-w-0 flex-1 truncate">{#if pending.length}<span class="inline-flex items-center gap-2 font-medium"><i class="dot bg-muted"></i>{pending.length} {pending.length === 1 ? 'change' : 'changes'}</span>{:else}<span class="text-muted">No changes</span>{/if}</p>{#if folderState.paths}<button type="button" class="btn-quiet" on:click={showSavePlan}>What Save does</button>{/if}<button type="button" class="btn-quiet" disabled={!pending.length} on:click={discard}>Discard</button><button type="button" class="btn-primary" disabled={!pending.length || saving || folderState.blocked} on:click={save}>Save</button></div>
    {#if leaveOpen}<Dialog title="Discard unsaved settings?" cancel="Keep editing" confirm="Discard and leave" danger onclose={() => leaveOpen = false} onconfirm={leave}><p class="mt-2 text-muted">Changes across the settings sections have not been saved.</p></Dialog>{/if}
    {#if question && 'waiting' in question}<NoWeekdayLeft queue={question.waiting.queue} {start} keep={windowsOf(saved.schedule).length ? 'Keep the saved hours' : undefined} onclose={() => question = null} onkeep={keepSchedule} onsave={save} />
    {:else if question}{@const { latest, mine, changes } = question.conflict}{@const asked = changes.flatMap((change) => change.keys)}<SettingsConflict {changes} latest={latest.values} {mine} onclose={() => question = null} onlatest={() => settle(latest, [...changed].filter((key) => !asked.includes(key)))} onmine={() => settle(latest, [...new Set([...changed, ...asked])])} />{/if}
  {/if}
</section>
