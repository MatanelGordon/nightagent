<script lang="ts">
  import { onMount, tick } from 'svelte';
  import { requestJSON } from '../../lib/api';
  import { actionBar, notify, resolve, resolveLoadsOnDestroy } from '../../lib/notices';
  import { readStatus } from '../../lib/page-reads';
  import { parseHash, settingsAddress, settingsLocation, type ModelsView } from '../../lib/router';
  import type { StartState } from '../../lib/runs';
  import { openRun } from '../../lib/runs/open';
  import RunNow from '../../lib/runs/RunNow.svelte';
  import NoWeekdayLeft from './NoWeekdayLeft.svelte';
  import SettingsConflict from './SettingsConflict.svelte';
  import { clone, same, saveSettings, valueIn, withValues, type SaveQuestion } from './settings-save';
  import Button from '../../lib/ui/Button.svelte';
  import Icon from '../../lib/ui/Icon.svelte';
  import { guardLeave } from '../../lib/ui/leave-guard';
  import FoldersSettings from './folders/FoldersSettings.svelte';
  import type { FoldersState } from './folders/types';
  import { helpFor, keysFor, labelFor, plainKeysFor, sectionFor, sections, type SectionID, type SettingsValues } from './metadata';
  import ConnectSettings from './ConnectSettings.svelte';
  import ModelsSettings from './ModelsSettings.svelte';
  import SourcesSettings from './SourcesSettings.svelte';
  import SettingFieldLabel from './SettingFieldLabel.svelte';

  import { daysValue, otherEntries, pickedDays, samePicks } from './schedule-window';
  import AssistantPrompt from './AssistantPrompt.svelte';
  import type { AssistChange, AssistInfo } from './assistant';
  import ClockField from './ClockField.svelte';
  import HoursForm from './HoursForm.svelte';
  import { windowsOf } from './hours-windows';
  import SettingsAssistant from './SettingsAssistant.svelte';
  import { showTheme } from '../../lib/theme';
  import ThemePicker from './ThemePicker.svelte';
  import WeekdayPicker from './WeekdayPicker.svelte';

  type Preset = { name: string; command: string[]; resume_command: string[]; resume_args: string[]; unattended?: string };
  type SettingsResponse = { values: SettingsValues; environment: Record<string, string>; harness_presets: Preset[]; restart_required?: boolean; etag: string };
  export let title = 'Settings';
  const pageActive = resolveLoadsOnDestroy();
  let data: SettingsResponse | null = null;
  let draft: SettingsValues = {};
  let saved: SettingsValues = {};
  const initialLocation = settingsLocation(window.location.hash);
  let section: SectionID = initialLocation.section;
  let modelsView = initialLocation.modelsView;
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
  // The settings that are a time of day, and what each says next to Start.
  const clockKeys = new Map<string, { after?: boolean; optional?: boolean; verb?: string; length?: boolean; empty?: string }>([
    ['schedule.start', {}],
    ['schedule.stop_after', { after: true, optional: true, verb: 'Stops', length: true, empty: 'No stop time is set, so working hours last 24 hours.' }],
    ['budget.cutoff', { after: true, optional: true, verb: 'Gives up', length: false, empty: 'No cutoff is set.' }]
  ]);
  // Picking the same days as were saved is no change, even when the saved list was in another order.
  function setDays(key: string, next: unknown[]) {
    const before = valueIn(saved, key);
    const same = samePicks(pickedDays(next), pickedDays(before)) && JSON.stringify(otherEntries(next)) === JSON.stringify(otherEntries(before));
    setValue(key, same ? clone(before) : daysValue(pickedDays(next), otherEntries(next)));
  }
  // The settings of Simple. While schedule.windows has rows, the rows are the working hours and these are not
  // shown. What was changed in them and not saved waits in the form for Simple: it is not counted and not sent.
  const simpleKeys = ['schedule.days', 'schedule.start', 'schedule.stop_after'];
  const waits = (key: string, values: SettingsValues) => simpleKeys.includes(key) && windowsOf(values.schedule).length > 0;
  const pendingOf = (keys: Set<string>, values: SettingsValues) => [...keys].filter((key) => !waits(key, values));
  $: pending = pendingOf(changed, draft);
  // The same for a function, which may run before the line above did.
  const unsaved = () => pendingOf(changed, draft);
  $: shownKeys = plainKeysFor(draft, section).filter((key) => !waits(key, draft));
  function isList(key: string, value: unknown) { return Array.isArray(value) || key === 'budget.exit_codes'; }
  function shown(value: unknown, key: string) {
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
        const parsed = key.startsWith('harness.') ? parseWords(text) : JSON.parse(text);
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

  // Only Working hours shows Run now. An answer is dropped when a later request was answered first.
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
      // A setting of Simple has no field while there are rows, so the notice says what no field can.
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
  // rows again nothing shows Start and Stop after of Simple, so those go back too; in Simple their edits stay.
  function keepSchedule() {
    question = null;
    const keys = windowsOf(saved.schedule).length ? ['schedule.windows', ...simpleKeys] : ['schedule.windows', 'schedule.days'];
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
      testMessage = [result.harness, result.model, result.result, result.latency_ms !== undefined ? `${result.latency_ms} ms` : ''].filter(Boolean).join(' · ');
    } catch (reason) {
      if (pageActive()) testMessage = '';
      notify({ tone: 'error', text: 'The connection test could not run. Try again.', detail: reason instanceof Error ? reason.message : String(reason), key: `action:test-${kind}` });
    }
  }
  function show(id: SectionID) {
    section = id;
    const address = settingsAddress(id, modelsView);
    if (window.location.hash !== address) window.history.replaceState(window.history.state, '', address);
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
    show(next.id);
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
    return () => { window.clearInterval(timer); unguard(); window.removeEventListener('beforeunload', beforeUnload); if (data) showTheme(themeOf(saved)); };
  });
</script>

<svelte:window on:hashchange={followAddress} on:click|capture={interceptNavigation} on:keydown={(event) => event.key === 'Escape' && (leaveOpen = false)} />

<section data-route="settings" aria-label={title} class="min-w-0 overflow-x-clip px-4 pb-32 pt-5 tab:px-6 tab:py-6">
  <h1 class="sr-only">{title}</h1>
  {#if loading}<p class="py-12 text-center text-muted" role="status">Loading settings…</p>
  {:else if error && !data}<div class="rounded-panel border border-bad/40 bg-bad/10 px-4 py-3" role="alert"><p class="text-bad">{error}</p><div class="mt-3"><Button label="Try again" onclick={load} /></div></div>
  {:else if data}
    <div class="mb-6 max-w-[820px]"><SettingsAssistant info={assist} infoError={assistError} values={draft} environment={data.environment} {section} onapply={applyAssist} onopen={() => void loadAssist()} onprompt={() => { show('assistant'); window.scrollTo?.({ top: 0 }); }} /></div>
    <div class="grid gap-y-6 tab:grid-cols-[184px_minmax(0,1fr)] tab:gap-x-8 desk:grid-cols-[216px_minmax(0,1fr)] desk:gap-x-12">
      <nav class="min-w-0 tab:sticky tab:top-[76px] tab:self-start" aria-label="Settings sections"><ul role="tablist" aria-label="Settings" class="-mx-4 border-y border-line tab:mx-0 tab:space-y-0.5 tab:border-0">{#each sections as item}<li role="presentation" class="border-b border-line/60 tab:border-0"><button type="button" role="tab" id={`tab-${item.id}`} aria-controls={`panel-${item.id}`} aria-selected={section === item.id} tabindex={section === item.id ? 0 : -1} aria-label={item.title} class={`flex min-h-14 w-full items-center gap-3 px-4 text-left hover:bg-ink-800 tab:h-9 tab:min-h-0 tab:rounded-ctl tab:px-2.5 ${section === item.id ? 'bg-ink-700 text-fg' : 'text-muted'}`} aria-current={section === item.id ? 'true' : undefined} on:click={() => show(item.id)} on:keydown={(event) => sectionKey(event, item.id)}><span class="min-w-0 flex-1"><span class="block text-[14px] font-medium tab:text-[13px]">{item.title}</span><span class="block truncate text-[12px] text-faint tab:hidden">{item.description}</span></span>{#if keysFor(draft, item.id).some((key) => pending.includes(key))}<i class="dot bg-accent" aria-label="Unsaved changes"></i>{/if}<Icon name="chevron-right" size="tab:hidden" /></button></li>{/each}</ul></nav>
      <div class="min-w-0">
        <div role="tabpanel" id={`panel-${section}`} class={section === 'models' && modelsView === 'canvas' ? '' : section === 'sources' || section === 'models' || section === 'folders' || section === 'mcp' ? 'max-w-[760px]' : 'max-w-[600px]'} aria-labelledby={`tab-${section}`}><h2 id={`settings-${section}`} class="scroll-mt-20 text-[18px] font-semibold tracking-tight">{current.title}</h2><p class="mt-1 text-[13px] text-muted">{current.description}</p>
          <!-- Changed folders stay on the page behind the other sections, so that their check goes on for the save bar. -->
          {#if section === 'folders' || folderState.paths}<div hidden={section !== 'folders'}><FoldersSettings bind:this={foldersPage} values={draft} {saved} environment={data.environment} {fieldError} onvalue={setValue} onstate={(state) => { if (state.blocked !== folderState.blocked || state.paths !== folderState.paths) folderState = state; }} /></div>{/if}
          {#if section === 'sources'}<SourcesSettings onready={() => sectionReady('sources')} onschedule={() => show('schedule')} />
          {:else if section === 'appearance'}<ThemePicker value={themeOf(draft)} saved={themeOf(saved)} lockedBy={data.environment['ui.theme'] ?? ''} onchange={(name) => setValue('ui.theme', name)} />
          {:else if section === 'mcp'}<ConnectSettings values={draft.mcp ?? {}} changed={new Set([...changed].filter((key) => key.startsWith('mcp.')))} environment={data.environment} refused={fieldError?.key.startsWith('mcp.') ? fieldError : null} onchange={setValue} />
          {:else}
            {#if section === 'models'}<ModelsSettings view={modelsView} onview={showModelsView} onready={() => sectionReady('models')} />{/if}
            <div class={section === 'models' ? 'max-w-[760px]' : ''}>
            {#if section === 'models'}<h3 class="mt-8 border-t border-line pt-6 font-semibold">Report generation</h3><p class="mt-1 text-[12px] text-muted">Timing and templates shared by every report.</p>{/if}
            {#if section === 'assistant'}<p class="mt-4 text-[13px] text-muted" data-assist-status>{#if assist?.ready}The assistant asks {assist.model}{assist.host ? ` at ${assist.host}` : ''}. Choose another model with the use Settings assistant in Settings › LLM models.{:else if assist}{assist.reason}{:else if assistError}{assistError}{:else}Looking for its model…{/if}</p>{/if}
            {#if section === 'folders'}<h3 class="mt-8 border-t border-line pt-6 font-semibold">Names and limits</h3>{/if}
            {#if section === 'harness' && data.harness_presets.length}<div class="mt-5"><span class="label">Fill in a harness</span><div class="mt-1 flex flex-wrap gap-2">{#each data.harness_presets as preset}<button type="button" class="btn" on:click={() => applyPreset(preset)}>{preset.name}</button>{/each}</div></div>{/if}
            <div class="mt-6 grid gap-5 desk:grid-cols-2">{#each shownKeys as key}
              {@const value = valueIn(draft, key)}{@const savedValue = valueIn(saved, key)}{@const locked = !!data.environment[key] || key === 'recurring.scripts_enabled'}{@const help = helpFor(key)}
              <div class:desk:col-span-2={isList(key, savedValue) || String(key).includes('pattern') || key === 'assistant.prompt'} class="min-w-0">{#if key === 'schedule.windows'}<HoursForm schedule={draft.schedule} {locked} error={fieldError?.key === key ? fieldError.text : ''} onset={(name, next) => name === 'schedule.days' ? setDays(name, next as unknown[]) : setValue(name, next)} />
                {:else}{#if key === 'schedule.days' && Array.isArray(savedValue)}<div class="flex min-h-6 items-center gap-1 desk:h-8"><span class="label" id="setting-schedule-days-label">{labelFor(key)}</span>{#if locked}<span class="ml-auto text-[11px] text-faint">Locked</span>{/if}</div>{:else}<SettingFieldLabel id={`setting-${key.replace('.', '-')}`} label={labelFor(key)} {help}>{#if locked}<span class="ml-auto text-[11px] text-faint">Locked</span>{/if}</SettingFieldLabel>{/if}
                {#if key === 'folders.schedule_by_name'}<button id={`setting-${key.replace('.', '-')}`} data-key={key} type="button" role="switch" aria-checked={value === true} aria-label={labelFor(key)} aria-invalid={fieldError?.key === key ? 'true' : undefined} disabled={locked} class="group -ml-1.5 mt-1 inline-grid h-9 w-11 place-items-center rounded-ctl disabled:cursor-not-allowed disabled:opacity-50" on:click={() => inputValue(key, '', value !== true)}><span class="flex h-[18px] w-8 items-center rounded-full border border-line-strong bg-ink-700 p-[2px] group-aria-checked:border-accent/50 group-aria-checked:bg-accent/25"><span class="size-3 rounded-full bg-faint transition-transform group-aria-checked:translate-x-[14px] group-aria-checked:bg-accent"></span></span></button>
                {:else if key === 'schedule.days' && Array.isArray(savedValue)}<WeekdayPicker invalid={fieldError?.key === key} id="setting-schedule-days" labelledby="setting-schedule-days-label" value={value} disabled={locked} onchange={(next) => setDays(key, next)} />
                {:else if key === 'assistant.prompt' && typeof savedValue === 'string'}<AssistantPrompt invalid={fieldError?.key === key} id={`setting-${key.replace('.', '-')}`} value={String(value ?? '')} shipped={assist ? assist.default_prompt : null} max={assist?.prompt_chars ?? 20000} {locked} oninput={(text) => inputValue(key, text)} />
                {:else if clockKeys.has(key) && typeof savedValue === 'string'}{@const clock = clockKeys.get(key)}<ClockField invalid={fieldError?.key === key} id={`setting-${key.replace('.', '-')}`} {key} label={labelFor(key)} value={shown(value, key)} start={clock?.after ? valueIn(draft, 'schedule.start') : undefined} optional={!!clock?.optional} verb={clock?.verb} length={!!clock?.length} emptyNote={clock?.empty} {locked} oninput={(text) => inputValue(key, text)} />
                {:else if typeof savedValue === 'boolean'}<input id={`setting-${key.replace('.', '-')}`} data-key={key} type="checkbox" checked={value === true} aria-invalid={fieldError?.key === key ? 'true' : undefined} disabled={locked} class="mt-2 size-5" on:change={(event) => inputValue(key, '', event.currentTarget.checked)}>
                {:else}<input id={`setting-${key.replace('.', '-')}`} data-key={key} class="input mt-1 font-mono" type={key === 'report.token' || key === 'server.password' ? 'password' : typeof savedValue === 'number' ? 'number' : 'text'} value={shown(value, key)} readonly={locked} aria-readonly={locked} aria-invalid={fieldError?.key === key ? 'true' : undefined} on:input={(event) => inputValue(key, event.currentTarget.value)}>{/if}
                {#if fieldError?.key === key}<p id={`setting-${key.replace('.', '-')}-error`} class="mt-1 break-words text-[12px] text-bad" role="alert">{fieldError.text}</p>{/if}{/if}
                {#if data.environment[key]}<p class="help mt-1">Set by <span class="font-mono">{data.environment[key]}</span></p>{/if}
              </div>
            {/each}</div>
            {#if section === 'schedule'}<div class="mt-7 flex flex-wrap items-center justify-between gap-3 border-t border-line pt-5"><p class="text-[13px] text-muted">Starts every prompt of the chain now instead of waiting for working hours. Unsaved changes here don’t apply.</p><div class="flex flex-wrap items-center justify-end gap-x-3 gap-y-1"><RunNow state={start} onstarted={openRun} /></div></div>{/if}
            {#if section === 'harness'}<div class="mt-6 flex flex-wrap items-center gap-3"><button type="button" class="btn" on:click={() => testConnection('harness')}>Test harness</button>{#if testMessage}<p role="status">{testMessage}</p>{/if}</div>{/if}
            </div>
          {/if}
        </div>
        {#if restartRequired}<p id="restart-note" class="mt-4 text-warn" role="status">Restart NightAgent to apply listener or path changes.</p>{/if}
        {#if message}<p class="mt-4 text-muted" role="status">{message}</p>{/if}
      </div>
    </div>
    {#if pending.length}<div use:actionBar class="float fixed inset-x-4 max-tab:[&_button]:min-h-11 bottom-[calc(72px+env(safe-area-inset-bottom))] z-20 flex items-center gap-2 px-2 py-2 pl-4 tab:bottom-6 tab:left-[304px] tab:right-6 tab:max-w-[600px] desk:left-[520px]" role="region" aria-label="Unsaved changes"><p class="min-w-0 flex-1 truncate"><span class="inline-flex items-center gap-2 font-medium"><i class="dot bg-accent"></i>{pending.length} {pending.length === 1 ? 'change' : 'changes'}</span></p>{#if folderState.paths}<button type="button" class="btn-quiet" on:click={showSavePlan}>What Save does</button>{/if}<button type="button" class="btn-quiet" on:click={discard}>Discard</button><button type="button" class="btn-primary" disabled={saving || folderState.blocked} on:click={save}>Save</button></div>{/if}
    {#if leaveOpen}<div class="fixed inset-0 z-50 grid place-items-center bg-black/60 p-4"><div class="float w-full max-w-[420px] p-4" role="alertdialog" aria-modal="true" aria-labelledby="leave-settings-title"><h2 id="leave-settings-title" class="font-semibold">Discard unsaved settings?</h2><p class="mt-2 text-muted">Changes across the settings sections have not been saved.</p><div class="mt-4 flex justify-end gap-2"><button type="button" class="btn" on:click={() => leaveOpen = false}>Keep editing</button><button type="button" class="btn-primary" on:click={leave}>Discard and leave</button></div></div></div>{/if}
    {#if question && 'waiting' in question}<NoWeekdayLeft queue={question.waiting.queue} {start} keep={windowsOf(saved.schedule).length ? 'Keep the saved hours' : undefined} onclose={() => question = null} onkeep={keepSchedule} onsave={save} />
    {:else if question}{@const { latest, mine, changes } = question.conflict}{@const asked = changes.flatMap((change) => change.keys)}<SettingsConflict {changes} latest={latest.values} {mine} onclose={() => question = null} onlatest={() => settle(latest, [...changed].filter((key) => !asked.includes(key)))} onmine={() => settle(latest, [...new Set([...changed, ...asked])])} />{/if}
  {/if}
</section>
