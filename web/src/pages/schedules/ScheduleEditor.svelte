<script lang="ts">
  import Empty from '../../lib/ui/Empty.svelte';
  import Notice from '../../lib/ui/Notice.svelte';
  import Dialog from '../../lib/ui/Dialog.svelte';
  import Field from '../../lib/ui/Field.svelte';
  import { onMount } from 'svelte';
  import { APIError, requestJSON } from '../../lib/api';
  import { nightly } from '../../lib/format';
  import { notify, resolve, resolveLoadsOnDestroy } from '../../lib/notices';
  import { optionsProblem } from '../../lib/queue/options';
  import Icon from '../../lib/ui/Icon.svelte';
  import { guardLeave } from '../../lib/ui/leave-guard';
  import WeekdayPicker from '../settings/WeekdayPicker.svelte';
  import { weekdays, type Weekday } from '../settings/schedule-window';
  import PromptEditor from '../../lib/ui/PromptEditor.svelte';
  import ProjectPicker from '../prompts/project/ProjectPicker.svelte';
  import ScheduleOutput from './ScheduleOutput.svelte';
  import { readKey, writeKey } from '../../lib/queue/front-matter';
  import type { ProjectChoice } from '../../lib/queue';
  import Segmented from '../../lib/ui/Segmented.svelte';
  import Switch from '../../lib/ui/Switch.svelte';
  import TimeZone from '../../lib/ui/TimeZone.svelte';
  import { instantOf, readSchedule, saveDefinition, wallTime, zones, type Capabilities, type Rule, type ScheduleDefinition, type ScheduleList } from './api';

  const exampleScript = `const after = Date.parse(process.env.AFTER)\nconsole.log(new Date(after + 6 * 3600000).toISOString())\n`;
  export let mode: 'new' | 'edit';
  export let scheduleID = '';
  const pageActive = resolveLoadsOnDestroy();

  let loading = true;
  let error = '';
  let nameTouched = false;
  let capabilities: Capabilities | null = null;
  let etag = '';
  let name = '';
  let id = '';
  let idEdited = false;
  let enabled = true;
  let timezone = 'UTC';
  let ruleType = 'daily';
  let at = '09:00';
  let days: Weekday[] = ['Monday'];
  let expression = '0 9 * * MON-FRI';
  let everyCount = '6';
  let everyUnit = 'h';
  let anchor = `${new Date().toISOString().slice(0, 16)}:00Z`;
  let script = exampleScript;
  let prompt = '';
  let promptError = '';
  let outputError = '';
  let original = '';
  let rawSettings = '';
  let preview: Array<{ at: string }> = [];
  let warnings: Array<{ message: string }> = [];
  let previewError = '';
  let previewHint = '';
  let previewPending = false;
  let previewRequest = 0;
  let previewTimer: number | undefined;
  let saving = false;
  let dirty = false;
  let leaveOpen = false;
  let pendingLeave: (() => void) | null = null;
  // Opens by itself when the name gives no valid ID, and is never closed by the form.
  let advancedOpen = false;
  $: if (name.trim() && idInvalid) advancedOpen = true;
  $: back = mode === 'edit' ? `#schedules/${encodeURIComponent(scheduleID)}` : '#schedules';
  let loadedHadScript = false;
  let scriptRemovalConfirmed = false;
  let removeScriptOpen = false;
  // Counts the prompts taken from the saved version: what was picked for the one before is over then.
  let promptsTaken = 0;
  let conflict: { current: ScheduleDefinition; etag: string; fields: string[] } | null = null;

  $: {
    name;
    id;
    enabled;
    timezone;
    ruleType;
    at;
    days;
    expression;
    everyCount;
    everyUnit;
    anchor;
    script;
    prompt;
    rawSettings;
    dirty = !loading && snapshot() !== original;
  }
  $: nameInvalid = !name.trim() || Array.from(name.trim()).length > 120;
  $: idInvalid = !/^[a-z0-9][a-z0-9-]{0,62}$/.test(id) || /^(new|preview|con|prn|aux|nul|com[0-9]|lpt[0-9])$/.test(id);
  $: promptProblem = promptError || optionsProblem(prompt);
  $: projectKey = readKey(prompt, 'project');
  $: outputKey = readKey(prompt, 'output_dir');
  $: choice = projectKey.state === 'set' && projectKey.value ? { use: 'project' as const, id: projectKey.value } : undefined;
  $: projectLocked = projectKey.state === 'unclear' ? 'The front matter of this prompt names its project in a way that only the text can change. Edit it in the prompt below.' : '';
  $: missing = loading || saving ? ''
    : nameInvalid ? 'Enter a name.'
    : !id ? 'Enter a folder ID.'
    : !prompt.trim() ? 'Enter a prompt.'
    : ruleType === 'script' && !script.trim() ? 'Enter the script.'
    : idInvalid || promptProblem || outputError || previewError ? 'Correct the marked field.' : '';
  $: noDays = ruleType === 'weekly' && !days.length;
  $: submitDisabled = loading || saving || !!missing || previewPending;

  // The choice lives only in the text. Picking changes one line of it and nothing else.
  function edit(text: string) { prompt = text; promptError = ''; }
  const pickProject = (next: ProjectChoice | undefined) => edit(writeKey(prompt, 'project', next?.use === 'project' ? next.id : null));

  function snapshot() {
    return JSON.stringify({ name, id, enabled, timezone, ruleType, at, days, expression, everyCount, everyUnit, anchor, script, prompt, rawSettings });
  }
  function buildRule(): Rule {
    if (ruleType === 'daily') return { type: 'daily', at };
    if (ruleType === 'weekly') return { type: 'weekly', days: weekdays.filter((day) => days.includes(day)), at };
    if (ruleType === 'cron') return { type: 'cron', expression };
    if (ruleType === 'interval') return { type: 'interval', every: `${everyCount}${everyUnit}`, anchor };
    return { type: 'script' };
  }
  function definition(): ScheduleDefinition {
    return { id, prompt, settings: { version: 1, name: name.trim(), enabled, timezone, schedule: buildRule() }, ...(ruleType === 'script' ? { script } : {}) };
  }
  function applyRule(schedule: Rule) {
    ruleType = ['daily', 'weekly', 'cron', 'interval', 'script'].includes(schedule.type) ? schedule.type : 'daily';
    at = typeof schedule.at === 'string' ? schedule.at : at;
    days = Array.isArray(schedule.days) ? weekdays.filter((day) => (schedule.days as unknown[]).includes(day)) : days;
    expression = typeof schedule.expression === 'string' ? schedule.expression : expression;
    const interval = /^(\d+)([smhdw])?$/.exec(typeof schedule.every === 'string' ? schedule.every : '');
    everyCount = interval?.[1] ?? everyCount;
    everyUnit = interval?.[2] ?? 'm';
    anchor = typeof schedule.anchor === 'string' ? schedule.anchor : anchor;
  }
  function applyDefinition(value: ScheduleDefinition) {
    id = value.id;
    idEdited = true;
    prompt = value.prompt ?? '';
    if (value.script !== undefined) script = value.script;
    rawSettings = value.raw_settings ?? '';
    const settings = value.settings;
    // Settings that cannot be read never turn a schedule on.
    if (!settings) { enabled = false; return; }
    name = typeof settings.name === 'string' ? settings.name : value.id;
    enabled = typeof settings.enabled === 'boolean' ? settings.enabled : false;
    timezone = typeof settings.timezone === 'string' ? settings.timezone : timezone;
    const schedule = settings.schedule && typeof settings.schedule === 'object' ? settings.schedule : { type: 'daily' };
    applyRule(schedule);
  }
  function slug(value: string) { return value.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '').slice(0, 63); }
  function nameInput(value: string) {
    name = value;
    if (!idEdited) id = slug(value);
  }
  function pickDays(changed: Weekday[], on: boolean) { days = on ? [...days, ...changed] : days.filter((day) => !changed.includes(day)); requestPreview(); }

  async function load() {
    loading = true;
    try {
      const list = await requestJSON<ScheduleList>('schedules?limit=1');
      if (!pageActive()) return;
      capabilities = list.capabilities;
      timezone = capabilities.service_timezone || 'UTC';
      at = capabilities.default_time?.padStart(5, '0') || '09:00';
      if (mode === 'edit') {
        const result = await readSchedule(scheduleID);
        if (!pageActive()) return;
        etag = result.etag;
        loadedHadScript = typeof result.definition.script === 'string';
        applyDefinition(result.definition);
      }
      original = snapshot();
      error = '';
      if (mode === 'edit' && rawSettings) previewHint = 'Repair settings.json or fill in the form before saving.';
      else await requestPreview();
    } catch (reason) { if (pageActive()) error = reason instanceof Error ? reason.message : String(reason); }
    finally { if (pageActive()) { loading = false; original = snapshot(); } }
  }

  // Typing asks once it stops. The last error stays until the next answer, so it is not announced at every key.
  function previewSoon() {
    previewRequest += 1;
    previewPending = true;
    preview = [];
    warnings = [];
    window.clearTimeout(previewTimer);
    previewTimer = window.setTimeout(requestPreview, 300);
  }

  async function requestPreview(forceScript = false) {
    window.clearTimeout(previewTimer);
    const request = ++previewRequest;
    preview = [];
    warnings = [];
    previewHint = '';
    previewPending = ruleType !== 'script' || forceScript;
    if (!previewPending) { previewError = ''; previewHint = 'Select Preview next five to run the script.'; return; }
    if (ruleType === 'interval' && !anchor) { previewPending = false; previewError = 'Pick the first run.'; return; }
    try {
      const result = await requestJSON<{ occurrences: Array<{ at: string }>; warnings: Array<{ message: string }> }>('schedules/preview', {
        method: 'POST', body: { timezone, schedule: buildRule(), ...(ruleType === 'script' ? { script } : {}), count: 5 }
      });
      if (!pageActive() || request !== previewRequest) return;
      preview = result.occurrences;
      warnings = result.warnings;
      previewError = '';
    } catch (reason) {
      if (!pageActive() || request !== previewRequest) return;
      preview = [];
      warnings = [];
      // Only a refused timing is a wrong field. Any other failure says so and leaves saving to the service.
      const problem = reason instanceof Error ? reason.message : String(reason);
      const refused = reason instanceof APIError && reason.status === 422;
      previewError = refused ? problem : '';
      previewHint = refused ? '' : `The next dates could not be shown: ${problem}`;
    } finally { if (pageActive() && request === previewRequest) previewPending = false; }
  }

  function submit() {
    error = '';
    conflict = null;
    if (submitDisabled) return;
    if (mode === 'edit' && loadedHadScript && ruleType !== 'script' && !scriptRemovalConfirmed) {
      removeScriptOpen = true;
      return;
    }
    void save();
  }

  async function save() {
    if (submitDisabled) return;
    const submitted = definition();
    const submittedSnapshot = snapshot();
    const noticeKey = `action:schedule-save:${id}`;
    saving = true;
    try {
      await saveDefinition(submitted, etag);
      resolve(noticeKey);
      if (!pageActive()) return;
      original = submittedSnapshot;
      if (snapshot() === submittedSnapshot) window.location.hash = `#schedules/${encodeURIComponent(id)}`;
    } catch (reason) {
      const problem = reason instanceof Error ? reason.message : String(reason);
      // not_ready: the project of the prompt has just gone. The schedule itself is as it was.
      const changed = reason instanceof APIError && (reason.status === 409 || reason.status === 412) && reason.code !== 'not_ready' && mode === 'edit';
      const notice = changed ? 'This schedule changed while you were editing.' : problem;
      if (!pageActive()) { notify({ tone: 'error', text: notice, key: noticeKey }); return; }
      if (changed) {
        try {
          const current = await readSchedule(scheduleID);
          if (!pageActive()) { notify({ tone: 'error', text: notice, key: noticeKey }); return; }
          const mine = definition();
          const fields = [
            current.definition.settings?.name !== mine.settings?.name && 'Name',
            current.definition.settings?.enabled !== mine.settings?.enabled && 'Enabled',
            current.definition.settings?.timezone !== mine.settings?.timezone && 'Time zone',
            JSON.stringify(current.definition.settings?.schedule) !== JSON.stringify(mine.settings?.schedule) && 'Timing',
            current.definition.script !== mine.script && 'Script',
            current.definition.prompt !== mine.prompt && 'Prompt'
          ].filter(Boolean) as string[];
          conflict = { current: current.definition, etag: current.etag, fields };
          error = 'This schedule changed while you were editing.';
        } catch {
          if (!pageActive()) notify({ tone: 'error', text: notice, key: noticeKey });
          else error = problem;
        }
      } else if (reason instanceof APIError && reason.code === 'invalid_prompt' && submitted.prompt === prompt) {
        promptError = problem;
      } else if (reason instanceof APIError && reason.code.startsWith('script_') && ruleType === 'script' && submitted.script === script) {
        previewError = problem;
      } else error = problem;
    } finally { if (pageActive()) saving = false; }
  }

  function applyConflict() {
    if (!conflict) return;
    const saved = conflict.current;
    loadedHadScript = typeof saved.script === 'string';
    for (const field of conflict.fields) {
      const choice = document.querySelector<HTMLInputElement>(`input[name="conflict-${field}"]:checked`)?.value;
      if (choice !== 'saved') continue;
      if (field === 'Name') name = saved.settings?.name ?? name;
      if (field === 'Enabled') enabled = saved.settings?.enabled ?? enabled;
      if (field === 'Time zone') timezone = saved.settings?.timezone ?? timezone;
      if (field === 'Timing' && saved.settings) applyRule(saved.settings.schedule);
      if (field === 'Script') script = saved.script ?? '';
      if (field === 'Prompt') { prompt = saved.prompt; promptError = ''; promptsTaken += 1; }
    }
    etag = conflict.etag;
    conflict = null;
    error = '';
    requestPreview();
  }

  function readRaw() {
    try {
      const settings = JSON.parse(rawSettings);
      applyDefinition({ id, prompt, settings });
      rawSettings = '';
      previewError = '';
      requestPreview();
    } catch (reason) { error = `settings.json is not valid yet: ${reason instanceof Error ? reason.message : String(reason)}`; }
  }

  function beforeUnload(event: BeforeUnloadEvent) { if (dirty) event.preventDefault(); }
  // Esc that closes a dialog, a menu or the list of zones does not close the page as well: asked first, in capture.
  function escape(event: KeyboardEvent) {
    if (event.key !== 'Escape' || event.defaultPrevented || document.querySelector('[role="dialog"],[role="alertdialog"],[role="menu"],[data-tz][open]')) return;
    window.location.hash = back;
  }
  function leave() {
    original = snapshot();
    leaveOpen = false;
    pendingLeave?.();
    pendingLeave = null;
  }
  onMount(() => {
    window.addEventListener('beforeunload', beforeUnload);
    const unguard = guardLeave({ blocks: () => !loading && snapshot() !== original, ask: (go) => { pendingLeave = go; leaveOpen = true; } });
    load();
    return () => { unguard(); window.clearTimeout(previewTimer); window.removeEventListener('beforeunload', beforeUnload); };
  });
</script>

<svelte:window on:keydown|capture={escape} />

<section class="min-w-0" aria-label={mode === 'new' ? 'New schedule' : 'Edit schedule'}>
  <form class="flex w-full max-w-[800px] flex-col" on:submit|preventDefault={submit}>
    <header class="flex min-h-9 items-center gap-2">
      <a href={back} class="btn-icon" aria-label="Back"><Icon name="back" /></a>
      <h1 class="page-title min-w-0 flex-1 truncate">{mode === 'new' ? 'New schedule' : `Edit ${name || scheduleID}`}</h1>
    </header>
    <div class="min-w-0 py-5">
      {#if loading}<Empty title="Loading schedule…" state="loading" />
      {:else}
        {#if error}<Notice class="mb-4">{error}</Notice>{/if}
        {#if rawSettings}<section class="panel mb-5 p-4"><label class="label" for="schedule-raw">settings.json as stored</label><textarea id="schedule-raw" class="input mt-1 min-h-32 font-mono" bind:value={rawSettings}></textarea><button class="btn mt-3" type="button" on:click={readRaw}>Read into form</button></section>{/if}
        <Field id="schedule-name" label="Name" value={name} onchange={nameInput} maxlength={120} required error={nameTouched && nameInvalid ? 'Enter a name of 1 to 120 characters.' : ''} on:blur={() => nameTouched = true} />
        <label class="mt-4 flex min-h-11 items-center gap-2"><Switch label="Enabled" checked={enabled} onchange={(next) => enabled = next} /><span>Enabled</span></label>

        <div class="mt-6 border-t border-line pt-5">
          <span class="label">Repeats</span>
          <div class="mt-1 overflow-x-auto pb-1"><Segmented label="Repeats" value={ruleType} options={[{value:'daily',label:'Daily'},{value:'weekly',label:'Weekly'},{value:'cron',label:'Cron'},{value:'interval',label:'Interval'},{value:'script',label:'Script'}]} onchange={(next) => { ruleType = next; requestPreview(); }} /></div>
          {#if ruleType === 'daily' || ruleType === 'weekly'}
            {#if ruleType === 'weekly'}<fieldset class="mt-5"><legend class="label">On</legend><div class="mt-1 @container"><WeekdayPicker key="schedule-rule.days" value={days} invalid={!!previewError && noDays} note="schedule-timing-error" onpick={pickDays} /></div></fieldset>{/if}
            <label class="label mt-5 block" for="schedule-at">At</label><div class="relative mt-1 flex min-w-0 items-center gap-1 [&_[data-tz]]:static [&_[data-tz]>div]:left-0 [&_[data-tz]>div]:right-auto [&_[data-tz]>div]:top-full [&_[data-tz]>div]:mt-1"><input id="schedule-at" class="input w-auto flex-none font-mono" type="time" value={at} on:input={(event) => { at = event.currentTarget.value; requestPreview(); }} on:change={(event) => { if (at !== event.currentTarget.value) { at = event.currentTarget.value; requestPreview(); } }} aria-invalid={previewError && !noDays ? 'true' : undefined} aria-describedby={previewError && !noDays ? 'schedule-timing-error' : undefined}><TimeZone id="schedule-timezone" mode="rule" time={at} value={timezone} zones={zones()} onchange={(next) => { timezone = next; requestPreview(); }} /></div>
          {:else if ruleType === 'cron'}
            <label class="label mt-5 block" for="schedule-cron">Cron expression</label><input id="schedule-cron" class="input mt-1 font-mono" value={expression} on:input={(event) => { expression = event.currentTarget.value; previewSoon(); }} aria-invalid={previewError ? 'true' : undefined} aria-describedby={previewError ? 'schedule-timing-error' : undefined}>
          {:else if ruleType === 'interval'}
            <div class="mt-5 grid grid-cols-[1fr_1fr] gap-3"><label><span class="label">Every</span><input class="input mt-1 font-mono" type="number" min="1" value={everyCount} on:input={(event) => { everyCount = event.currentTarget.value; previewSoon(); }} aria-invalid={previewError ? 'true' : undefined} aria-describedby={previewError ? 'schedule-timing-error' : undefined}></label><label><span class="label">Unit</span><select class="input mt-1" value={everyUnit} on:change={(event) => { everyUnit = event.currentTarget.value; requestPreview(); }}><option value="m">minutes</option><option value="h">hours</option><option value="d">days</option><option value="w">weeks</option></select></label></div><label class="label mt-4 block" for="schedule-anchor">First run</label><div class="relative mt-1 flex min-w-0 items-center gap-1 [&_[data-tz]]:static [&_[data-tz]>div]:left-0 [&_[data-tz]>div]:right-auto [&_[data-tz]>div]:top-full [&_[data-tz]>div]:mt-1"><input id="schedule-anchor" class="input w-auto flex-none font-mono" type="datetime-local" value={wallTime(anchor, timezone)} on:input={(event) => { anchor = instantOf(event.currentTarget.value, timezone); if (anchor) previewSoon(); else requestPreview(); }} aria-invalid={previewError ? 'true' : undefined} aria-describedby={previewError ? 'schedule-timing-error' : undefined}><TimeZone id="schedule-timezone" mode="rule" time={wallTime(anchor, timezone).slice(11)} value={timezone} zones={zones()} onchange={(next) => { timezone = next; requestPreview(); }} /></div>
          {:else}
            <label class="label mt-5 block" for="schedule-script">Script (JavaScript)</label><p class="help">Prints the next run time.</p><textarea id="schedule-script" class="input mt-1 min-h-36 font-mono" value={script} on:input={(event) => { script = event.currentTarget.value; requestPreview(); }} aria-invalid={previewError ? 'true' : undefined} aria-describedby={previewError ? 'schedule-timing-error' : undefined}></textarea><div class="mt-2 flex gap-2"><button type="button" class="btn" on:click={() => { script = exampleScript; requestPreview(); }}>Insert example</button><button type="button" class="btn" on:click={() => requestPreview(true)}>Preview next five</button></div>
          {/if}
          {#if previewError}<p id="schedule-timing-error" class="mt-2 text-xs text-bad" role="alert">{previewError}</p>{/if}
        </div>

        <section class="mt-6" aria-labelledby="next-dates"><h2 id="next-dates" class="heading">Next 5 dates</h2>{#if previewPending}<p class="mt-2 text-xs text-muted" role="status">Working out the dates…</p>{:else if previewHint}<p class="mt-2 text-xs text-muted" role="status">{previewHint}</p>{:else if !previewError}<ol class="mt-2 space-y-1">{#each preview as item}<li class="grid min-h-8 grid-cols-[10px_1fr] items-center gap-3"><i class="dot bg-faint"></i><span>{nightly(item.at, { timeZone: timezone })}</span></li>{/each}</ol>{/if}{#each warnings as warning}<p class="mt-1 text-warn">{warning.message}</p>{/each}</section>
        <div class="mt-6 border-t border-line pt-5"><ProjectPicker id="schedule-project" value={choice} own={{ id: '', from: 'prompt' }} onpick={pickProject} outputDir={outputKey.state === 'set'} locked={projectLocked} />{#key promptsTaken}<ScheduleOutput text={prompt} inProject={projectKey.state === 'set' && !!projectKey.value} onchange={edit} bind:error={outputError} />{/key}<label class="label mt-5 block" for="schedule-prompt">Prompt</label><div class="mt-1"><PromptEditor id="schedule-prompt" label="Prompt" name="prompt.md" {dirty} body={prompt} required invalid={!!promptProblem} describedby={promptProblem ? 'schedule-prompt-error' : undefined} onedit={edit} /></div>{#if promptProblem}<p class="mt-1 text-xs text-bad" id="schedule-prompt-error" role="alert">{promptProblem}</p>{/if}<p class="help mt-1">Markdown with optional model, max_retries, timeout, workdir, project and output_dir front matter.</p></div>

        <details class="mt-6 border-t border-line pt-4" open={advancedOpen}><summary class="label cursor-pointer max-tab:py-3.5">Advanced</summary><div class="mt-3"><Field id="schedule-id" label="Folder ID" mono value={id} readonly={mode === 'edit'} onchange={(next) => { id = next; idEdited = true; }} required help="The name of the schedule's folder. It is made from the name and cannot change later." error={id && idInvalid ? 'Use 1 to 63 lowercase letters, digits and dashes. Some names are reserved.' : ''} /></div></details>

        {#if conflict}<section class="panel mt-5 p-4" aria-labelledby="conflict-title"><h2 id="conflict-title" class="heading">This schedule changed while you were editing</h2><p class="mt-1 text-muted">Choose which version to keep for each difference.</p>{#each conflict.fields as field}<fieldset class="mt-3 border-t border-line pt-3"><legend>{field}</legend><label class="choice mr-4 inline-flex"><input type="radio" name={`conflict-${field}`} value="mine" checked>Your draft</label><label class="choice inline-flex"><input type="radio" name={`conflict-${field}`} value="saved">Saved version</label></fieldset>{/each}<button type="button" class="btn mt-4" on:click={applyConflict}>Apply selected changes</button></section>{/if}
      {/if}
    </div>
    <footer class="flex shrink-0 items-center justify-end gap-2 border-t border-line pt-3">{#if missing}<p id="schedule-missing" class="mr-auto text-xs text-muted" role="status">{missing}</p>{/if}<a class="btn" href={back}>Cancel</a><button class="btn-primary" type="submit" disabled={submitDisabled} aria-describedby={missing ? 'schedule-missing' : undefined}>{mode === 'new' ? 'Create schedule' : 'Save'}</button></footer>
  </form>
  {#if leaveOpen}<Dialog title="Discard unsaved schedule changes?" cancel="Keep editing" confirm="Discard and leave" danger onclose={() => leaveOpen = false} onconfirm={leave}><p class="mt-2 text-muted">The schedule draft has not been saved.</p></Dialog>{/if}
  {#if removeScriptOpen}<Dialog title="Remove the script?" cancel="Keep editing" confirm="Remove script and save" danger onclose={() => removeScriptOpen = false} onconfirm={() => { removeScriptOpen = false; scriptRemovalConfirmed = true; void save(); }}><p class="mt-2 text-muted">Changing this script schedule to {ruleType} deletes its saved script.</p></Dialog>{/if}
</section>
