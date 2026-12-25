<script lang="ts">
  import { onDestroy, onMount, tick } from 'svelte';
  import { requestJSON } from '../../../lib/api';
  import Button from '../../../lib/ui/Button.svelte';
  import type { SettingsValues } from '../metadata';
  import ContainerNote from './ContainerNote.svelte';
  import FolderPicker from './FolderPicker.svelte';
  import FolderRow from './FolderRow.svelte';
  import HistorySettings from './HistorySettings.svelte';
  import SavePlan from './SavePlan.svelte';
  import { dataFolder, folderKeys, folders, hasError, historyFolder, nameOf, storedValue, type FolderText } from './folder-utils';
  import type { FolderKey, FolderReport, FoldersState, FoldersView, HistoryStorage } from './types';

  export let values: SettingsValues;
  export let saved: SettingsValues;
  export let environment: Record<string, string> = {};
  export let fieldError: { key: string; text: string } | null = null;
  export let onvalue: (key: string, value: unknown) => void;
  export let onstate: (state: FoldersState) => void = () => undefined;

  let base: FoldersView | null = null; // the saved settings
  let view: FoldersView | null = null; // what is on the page
  let storage: HistoryStorage | null = null;
  let error = '';
  let openKey: FolderKey | null = null;
  let picking: FolderText | null = null;
  let problems: Partial<Record<FolderKey, string>> = {};
  let sent = ''; // the values of the last check, which can still run
  let checked = ''; // the values that view describes
  let baseFor = ''; // the saved values that base describes
  let planAsked = false;
  let asked = 0;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let alive = true;

  const text = (reason: unknown) => reason instanceof Error ? reason.message : String(reason);
  const folderValue = (from: SettingsValues, key: FolderKey) => String(from.folders?.[key] ?? '');
  // Only what differs is sent, so a setting that the file does not have stays absent.
  const draftOf = (now: SettingsValues, before: SettingsValues) => Object.fromEntries(folderKeys.filter((key) => folderValue(now, key) !== folderValue(before, key)).map((key) => [key, folderValue(now, key)]));
  $: wanted = JSON.stringify([draftOf(values, saved), folderKeys.map((key) => folderValue(saved, key))]);
  $: if (wanted !== sent) schedule(wanted);
  $: reports = new Map((view?.folders ?? []).map((report) => [report.key, report]));
  $: data = reports.get('share')?.path ?? '';
  $: checking = (key: FolderKey, report: FolderReport) => report.value !== folderValue(values, key) && !environment[`folders.${key}`];
  // The saved Data folder shows its full path, also when the settings hold a relative one. A typed value stays as typed.
  $: savedData = base?.folders.find((report) => report.key === 'share')?.path ?? '';
  $: shown = (from: SettingsValues, key: FolderKey) => key === 'share' && savedData && folderValue(from, key) === folderValue(saved, key) ? savedData : folderValue(from, key);
  $: container = view?.container ?? null;
  // A Data folder that is not on a volume can still be put on one of them.
  $: onVolume = !!container && reports.get('share')?.state !== 'off_volume';
  $: fixedData = container && onVolume ? (container.runtime === 'Docker' ? 'A Docker volume. Change it in docker-compose.yml, not here.' : 'A volume of the container. Change it where the container is described.') : '';
  $: onlyInside = container?.volumes.length === 1 ? 'This container has one volume, so a folder anywhere else would be lost with the container.' : '';
  $: snapshot = String(values.folders?.snapshot ?? 'move');
  $: byName = values.folders?.schedule_by_name !== false;
  $: waiting = !!view?.folders.some((report) => report.in_use);
  $: paths = Object.keys(draftOf(values, saved)).length;
  // Only a draft that was checked can be saved.
  $: blocked = paths > 0 && (wanted !== checked || !view || !!view.problem || view.changes.some((change) => hasError(reports.get(change.key)!)));
  $: onstate({ paths, blocked });
  $: planned = !!view?.changes.length && paths > 0 && !error;
  $: if (planAsked && planned) void goToPlan();
  // A save that the server refused opens the folder that it named.
  $: refused = fieldError?.key.startsWith('folders.') ? { key: fieldError.key.slice(8) as FolderKey, text: fieldError.text.replace(/^folders\.[a-z_]+: /, '') } : null;
  $: if (refused && folderKeys.includes(refused.key)) reveal(refused.key);

  function reveal(key: FolderKey) { openKey = key; }
  // The save bar asks for the plan, also before it is there.
  export function showPlan() { planAsked = true; }
  async function goToPlan() {
    planAsked = false;
    await tick();
    const plan = document.getElementById('folders-plan');
    plan?.scrollIntoView({ block: 'start' });
    plan?.focus({ preventScroll: true });
  }
  function schedule(next: string) {
    sent = next;
    checked = '';
    clearTimeout(timer);
    timer = setTimeout(() => void check(next), base ? 300 : 0);
  }
  async function check(next: string) {
    const turn = ++asked;
    error = checked = '';
    const [draft, savedValues] = JSON.parse(next) as [Record<string, string>, string[]];
    try {
      if (!base || baseFor !== savedValues.join('\n')) {
        const found = await requestJSON<FoldersView>('folders');
        if (!alive || turn !== asked) return;
        base = found;
        baseFor = savedValues.join('\n');
      }
      const found = Object.keys(draft).length ? await requestJSON<FoldersView>('folders/check', { method: 'POST', body: { folders: draft } }) : base;
      if (!alive || turn !== asked) return;
      view = found;
      checked = next;
    } catch (reason) {
      if (!alive || turn !== asked) return;
      error = text(reason);
      planAsked = false;
    }
  }
  async function loadStorage() {
    try { const found = await requestJSON<HistoryStorage>('history/storage'); if (alive) storage = found; }
    catch { /* The line about the size is left out. The History folder says what is wrong. */ }
  }
  async function create(key: FolderKey, path: string) {
    problems = { ...problems, [key]: '' };
    try { await requestJSON('fs/dirs', { method: 'POST', body: { path } }); }
    catch (reason) { if (alive) problems = { ...problems, [key]: text(reason) }; }
    baseFor = '';
    if (alive) await check(wanted);
  }
  function set(key: FolderKey, value: string) {
    problems = { ...problems, [key]: '' };
    planAsked = false;
    const same = key === 'share' && value === savedData;
    onvalue(`folders.${key}`, same ? folderValue(saved, key) : value);
  }
  function use(path: string, root: string) {
    if (picking) set(picking.key, storedValue(picking.key, path, picking.key === 'share' ? '' : data || root));
    picking = null;
  }
  // A refused save focuses the row; the field in it is where to type.
  const focusField = (event: FocusEvent) => (event.currentTarget as HTMLElement).querySelector('input')?.focus();

  onMount(() => { void loadStorage(); });
  onDestroy(() => { alive = false; clearTimeout(timer); });
</script>

{#snippet row(folder: FolderText, report: FolderReport)}
  <FolderRow {folder} {report} {data} {onlyInside} value={shown(values, folder.key)} saved={shown(saved, folder.key)} open={openKey === folder.key}
    checking={checking(folder.key, report)} fixed={folder.key === 'share' ? fixedData : ''} problem={problems[folder.key] || (refused?.key === folder.key && !report.issues.some((issue) => refused?.text.includes(issue.text)) ? refused.text : '')}
    ontoggle={() => openKey = openKey === folder.key ? null : folder.key} onvalue={(value) => set(folder.key, value)} onbrowse={() => picking = folder} oncreate={() => create(folder.key, report.path)} />
{/snippet}

{#if view}
  <p class="mt-1 text-[13px] text-muted">NightAgent runs as <span class="font-mono text-fg">{view.account}</span>, so that account needs access to every folder.</p>
  {#if error}<div class="mt-3 rounded-panel border border-bad/40 bg-bad/10 px-4 py-3" role="alert"><p class="text-bad">The folders could not be checked. {error}</p><div class="mt-3"><Button label="Try again" onclick={() => check(wanted)} /></div></div>{/if}
  <div class="mt-5 space-y-3">
    {#if container}<ContainerNote {container} {data} {onVolume} />{/if}
    <section class="panel px-4 py-3 outline-none" aria-labelledby="folder-name-share" data-key="folders.share" tabindex="-1" on:focus={focusField}>{@render row(dataFolder, reports.get('share')!)}</section>
    <ul class="panel divide-y divide-line/60" aria-label="Folders">{#each folders as folder (folder.key)}<li class="px-4 py-3 outline-none" data-key={`folders.${folder.key}`} aria-labelledby={`folder-name-${folder.key}`} tabindex="-1" on:focus={focusField}>{@render row(folder, reports.get(folder.key)!)}</li>{/each}</ul>
  </div>

  <h3 id="folders-start" class="mt-8 text-[15px] font-semibold">When a run starts</h3>
  <p class="mt-0.5 text-[13px] text-muted">What happens to an inbox file that the run takes. Other sources that schedule by name do the same, unless they have a choice of their own.</p>
  {#if !byName}<p class="mt-2 rounded-panel border border-info/30 bg-info/10 px-3 py-2 text-[12px] text-muted">The inbox does not use this now: a run takes inbox files by itself only while “Schedule new inbox files by their names” is on, under Settings › Schedule. A file you schedule on the Prompts page stays in the inbox.</p>{/if}
  <div class="mt-2 space-y-2" role="radiogroup" aria-labelledby="folders-start" data-key="folders.snapshot" tabindex="-1">
    <label class="flex items-start gap-2.5"><input class="mt-0.5" type="radio" name="folders-snapshot" value="move" checked={snapshot === 'move'} disabled={!!environment['folders.snapshot']} on:change={() => onvalue('folders.snapshot', 'move')}><span><span class="font-medium">Move it to History</span>{' '}<span class="text-[12px] text-ok">· recommended</span><span class="mt-0.5 block text-[13px] text-muted">The file leaves the inbox, so the prompt runs once. You can put it back from History.</span></span></label>
    <label class="flex items-start gap-2.5"><input class="mt-0.5" type="radio" name="folders-snapshot" value="keep" checked={snapshot !== 'move'} disabled={!!environment['folders.snapshot']} on:change={() => onvalue('folders.snapshot', saved.folders?.snapshot === 'copy' ? 'copy' : 'keep')}><span><span class="font-medium">Leave it in the inbox</span><span class="mt-0.5 block text-[13px] text-muted">The file stays, so the same prompt runs again at every start until you delete it. History still gets a copy.</span></span></label>
    {#if environment['folders.snapshot']}<p class="help">Set by <span class="font-mono">{environment['folders.snapshot']}</span>. Change it where NightAgent’s environment is set.</p>{/if}
    {#if refused?.key === ('snapshot' as FolderKey)}<p class="text-[12px] text-bad" role="alert">{refused.text}</p>{/if}
  </div>

  <HistorySettings days={values.history?.keep_days} environment={environment['history.keep_days']} {storage} problem={fieldError?.key === 'history.keep_days' ? fieldError.text : ''} ondays={(value) => onvalue('history.keep_days', value === '' ? '' : Number(value))}>
    <div class="outline-none" role="group" aria-labelledby="folder-name-archive" data-key="folders.archive" tabindex="-1" on:focus={focusField}>{@render row(historyFolder, reports.get('archive')!)}</div>
  </HistorySettings>

  {#if planned}<SavePlan {view} checking={wanted !== checked} />{/if}
  {#if waiting && !paths && view.restart}<p class="mt-6 text-[13px] text-warn">The new paths are used after a restart: <code class="break-all rounded bg-ink-950 px-1.5 py-0.5 font-mono text-fg">{view.restart}</code></p>{/if}
  {#if picking}<FolderPicker name={nameOf(picking.key)} path={reports.get(picking.key)?.path || data} onuse={use} onclose={() => picking = null} />{/if}
{:else if error}<div class="mt-5 rounded-panel border border-bad/40 bg-bad/10 px-4 py-3" role="alert"><p class="text-bad">The folders could not be read. {error}</p><div class="mt-3"><Button label="Try again" onclick={() => check(wanted)} /></div></div>
{:else}<p class="py-8 text-muted" role="status">Loading folders…</p>{/if}
