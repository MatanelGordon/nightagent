<script lang="ts">
  import { onMount } from 'svelte';
  import { APIError, requestJSON } from '../../lib/api';
  import { nightly } from '../../lib/format';
  import { notify, resolve, resolveLoadsOnDestroy } from '../../lib/notices';
  import { optionsProblem } from '../../lib/queue/options';
  import Icon from '../../lib/ui/Icon.svelte';
  import Segmented from '../../lib/ui/Segmented.svelte';
  import TimeZone from '../../lib/ui/TimeZone.svelte';
  import { readSchedule, saveDefinition, zones, type Capabilities, type Rule, type ScheduleDefinition, type ScheduleList } from './api';

  const weekdays = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday'];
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
  let days = ['Monday'];
  let expression = '0 9 * * MON-FRI';
  let everyCount = '6';
  let everyUnit = 'h';
  let anchor = new Date().toISOString().replace(/\.\d+Z$/, 'Z');
  let script = exampleScript;
  let prompt = '';
  let promptError = '';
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
  let pendingHash = '';
  let loadedHadScript = false;
  let scriptRemovalConfirmed = false;
  let removeScriptOpen = false;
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
  $: missing = loading || saving ? ''
    : nameInvalid ? 'Enter a name.'
    : !id ? 'Enter a folder ID.'
    : !prompt.trim() ? 'Enter a prompt.'
    : ruleType === 'script' && !script.trim() ? 'Enter the script.'
    : idInvalid || promptProblem || previewError ? 'Correct the marked field.' : '';
  $: noDays = ruleType === 'weekly' && !days.length;
  $: submitDisabled = loading || saving || !!missing || previewPending;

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
    days = Array.isArray(schedule.days) ? schedule.days.filter((day): day is string => typeof day === 'string') : days;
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
  function toggleDay(day: string) { days = days.includes(day) ? days.filter((item) => item !== day) : [...days, day]; requestPreview(); }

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
      const changed = reason instanceof APIError && (reason.status === 409 || reason.status === 412) && mode === 'edit';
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
      if (field === 'Prompt') { prompt = saved.prompt; promptError = ''; }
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
  function interceptNavigation(event: MouseEvent) {
    if (!dirty || event.defaultPrevented || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    const anchor = (event.target as Element | null)?.closest<HTMLAnchorElement>('a[href^="#"]');
    if (!anchor || anchor.hash === window.location.hash) return;
    event.preventDefault();
    event.stopPropagation();
    pendingHash = anchor.hash;
    leaveOpen = true;
  }
  function leave() {
    original = snapshot();
    leaveOpen = false;
    window.location.hash = pendingHash;
  }
  onMount(() => {
    window.addEventListener('beforeunload', beforeUnload);
    load();
    return () => { window.clearTimeout(previewTimer); window.removeEventListener('beforeunload', beforeUnload); };
  });
</script>

<svelte:window on:click|capture={interceptNavigation} on:keydown={(event) => { if (event.key === 'Escape') { leaveOpen = false; removeScriptOpen = false; } }} />

<section class="fixed inset-0 z-40 flex justify-end bg-ink-950/70 [&_button]:min-h-11 tab:[&_button]:min-h-8" aria-label={mode === 'new' ? 'New schedule' : 'Edit schedule'}>
  <form class="flex h-full w-full flex-col bg-ink-900 tab:w-[560px] tab:border-l tab:border-line-strong tab:bg-ink-800" on:submit|preventDefault={submit}>
    <header class="flex min-h-14 items-center gap-2 border-b border-line px-4 tab:px-5">
      <a href={mode === 'edit' ? `#schedules/${encodeURIComponent(scheduleID)}` : '#schedules'} class="btn-icon" aria-label="Close"><Icon name="back" /></a>
      <div class="min-w-0 flex-1"><h1 class="truncate text-[15px] font-semibold">{mode === 'new' ? 'New schedule' : `Edit ${name || scheduleID}`}</h1><p class="truncate font-mono text-[11px] text-faint">scheduled/{id || 'new'}</p></div>
    </header>
    <div class="min-h-0 flex-1 overflow-y-auto px-4 py-5 tab:px-5">
      {#if loading}<p class="py-12 text-center text-muted" role="status">Loading schedule…</p>
      {:else}
        {#if error}<p class="mb-4 rounded-panel border border-bad/40 bg-bad/10 px-3 py-2 text-bad" role="alert">{error}</p>{/if}
        {#if rawSettings}<section class="panel mb-5 p-4"><label class="label" for="schedule-raw">settings.json as stored</label><textarea id="schedule-raw" class="input mt-1 min-h-32 font-mono" bind:value={rawSettings}></textarea><button class="btn mt-3" type="button" on:click={readRaw}>Read into form</button></section>{/if}
        <div class="grid gap-4 tab:grid-cols-[minmax(0,1fr)_auto]">
          <div><label class="label" for="schedule-name">Name</label><input id="schedule-name" class="input mt-1" value={name} on:input={(event) => nameInput(event.currentTarget.value)} on:blur={() => nameTouched = true} maxlength="120" required aria-invalid={nameTouched && nameInvalid ? 'true' : undefined} aria-describedby={nameTouched && nameInvalid ? 'schedule-name-error' : undefined}>{#if nameTouched && nameInvalid}<p class="mt-1 text-[12px] text-bad" id="schedule-name-error" role="alert">Enter a name of 1 to 120 characters.</p>{/if}</div>
          <div><label class="label" for="schedule-id">Folder ID</label><input id="schedule-id" class="input mt-1 font-mono" bind:value={id} readonly={mode === 'edit'} on:input={() => idEdited = true} required aria-invalid={id && idInvalid ? 'true' : undefined} aria-describedby={id && idInvalid ? 'schedule-id-error' : undefined}>{#if id && idInvalid}<p class="mt-1 text-[12px] text-bad" id="schedule-id-error" role="alert">Use 1 to 63 lowercase letters, digits and dashes. Some names are reserved.</p>{/if}</div>
        </div>
        <label class="mt-4 flex min-h-11 items-center gap-2"><button type="button" role="switch" aria-checked={enabled} aria-label="Enabled" class="group inline-grid h-11 w-11 place-items-center" on:click={() => enabled = !enabled}><span class="flex h-[18px] w-8 items-center rounded-full border border-line-strong bg-ink-700 p-[2px] group-aria-checked:bg-accent/25"><span class="size-3 rounded-full bg-faint transition-transform group-aria-checked:translate-x-[14px] group-aria-checked:bg-accent"></span></span></button><span>Enabled</span></label>

        <div class="mt-6 border-t border-line pt-5">
          <span class="label">Repeats</span>
          <div class="mt-1 overflow-x-auto pb-1"><Segmented label="Repeats" value={ruleType} options={[{value:'daily',label:'Daily'},{value:'weekly',label:'Weekly'},{value:'cron',label:'Cron'},{value:'interval',label:'Interval'},{value:'script',label:'Script'}]} onchange={(next) => { ruleType = next; requestPreview(); }} /></div>
          {#if ruleType === 'daily' || ruleType === 'weekly'}
            {#if ruleType === 'weekly'}<fieldset class="mt-5" aria-describedby={previewError && noDays ? 'schedule-timing-error' : undefined}><legend class="label">On</legend><div class="mt-1 grid grid-cols-7 gap-1">{#each weekdays as day}<button type="button" class="h-11 rounded-ctl border border-line text-[11px] aria-pressed:border-accent aria-pressed:bg-accent/10" class:border-bad={previewError && noDays} aria-pressed={days.includes(day)} aria-label={day.slice(0, 3)} on:click={() => toggleDay(day)}>{day.slice(0, 2)}</button>{/each}</div></fieldset>{/if}
            <label class="label mt-5 block" for="schedule-at">At</label><div class="relative mt-1 flex min-w-0 items-center gap-1 [&_[data-tz]]:static [&_[data-tz]>div]:left-0 [&_[data-tz]>div]:right-auto [&_[data-tz]>div]:top-full [&_[data-tz]>div]:mt-1"><input id="schedule-at" class="input w-auto flex-none font-mono" type="time" value={at} on:input={(event) => { at = event.currentTarget.value; requestPreview(); }} on:change={(event) => { if (at !== event.currentTarget.value) { at = event.currentTarget.value; requestPreview(); } }} aria-invalid={previewError && !noDays ? 'true' : undefined} aria-describedby={previewError && !noDays ? 'schedule-timing-error' : undefined}><TimeZone id="schedule-timezone" mode="rule" time={at} value={timezone} zones={zones()} onchange={(next) => { timezone = next; requestPreview(); }} /></div>
          {:else if ruleType === 'cron'}
            <label class="label mt-5 block" for="schedule-cron">Cron expression</label><input id="schedule-cron" class="input mt-1 font-mono" value={expression} on:input={(event) => { expression = event.currentTarget.value; previewSoon(); }} aria-invalid={previewError ? 'true' : undefined} aria-describedby={previewError ? 'schedule-timing-error' : undefined}>
          {:else if ruleType === 'interval'}
            <div class="mt-5 grid grid-cols-[1fr_1fr] gap-3"><label><span class="label">Every</span><input class="input mt-1 font-mono" type="number" min="1" value={everyCount} on:input={(event) => { everyCount = event.currentTarget.value; previewSoon(); }} aria-invalid={previewError ? 'true' : undefined} aria-describedby={previewError ? 'schedule-timing-error' : undefined}></label><label><span class="label">Unit</span><select class="input mt-1" value={everyUnit} on:change={(event) => { everyUnit = event.currentTarget.value; requestPreview(); }}><option value="m">minutes</option><option value="h">hours</option><option value="d">days</option><option value="w">weeks</option></select></label></div><label class="label mt-4 block" for="schedule-anchor">First run</label><input id="schedule-anchor" class="input mt-1 font-mono" value={anchor} on:input={(event) => { anchor = event.currentTarget.value; previewSoon(); }} aria-invalid={previewError ? 'true' : undefined} aria-describedby={previewError ? 'schedule-timing-error' : undefined}>
          {:else}
            <label class="label mt-5 block" for="schedule-script">next.js</label><textarea id="schedule-script" class="input mt-1 min-h-36 font-mono" value={script} on:input={(event) => { script = event.currentTarget.value; requestPreview(); }} aria-invalid={previewError ? 'true' : undefined} aria-describedby={previewError ? 'schedule-timing-error' : undefined}></textarea><div class="mt-2 flex gap-2"><button type="button" class="btn" on:click={() => { script = exampleScript; requestPreview(); }}>Insert example</button><button type="button" class="btn" on:click={() => requestPreview(true)}>Preview next five</button></div>
          {/if}
          {#if previewError}<p id="schedule-timing-error" class="mt-2 text-[12px] text-bad" role="alert">{previewError}</p>{/if}
        </div>

        <section class="mt-6" aria-labelledby="next-dates"><h2 id="next-dates" class="label">Next 5 dates</h2>{#if previewHint}<p class="mt-2 text-[12px] text-muted" role="status">{previewHint}</p>{:else if !previewError}<ol class="mt-2 space-y-1">{#each preview as item}<li class="grid min-h-8 grid-cols-[10px_1fr] items-center gap-3"><i class="dot bg-accent"></i><span>{nightly(item.at, { timeZone: timezone })}</span></li>{/each}</ol>{/if}{#each warnings as warning}<p class="mt-1 text-warn">{warning.message}</p>{/each}</section>
        <div class="mt-6 border-t border-line pt-5"><label class="label" for="schedule-prompt">Prompt</label><textarea id="schedule-prompt" class="input mt-1 min-h-64 resize-y font-mono text-[12.5px] leading-relaxed" bind:value={prompt} required on:input={() => promptError = ''} aria-invalid={promptProblem ? 'true' : undefined} aria-describedby={promptProblem ? 'schedule-prompt-error' : undefined}></textarea>{#if promptProblem}<p class="mt-1 text-[12px] text-bad" id="schedule-prompt-error" role="alert">{promptProblem}</p>{/if}<p class="help mt-1">Markdown with optional model, max_retries, timeout and workdir front matter.</p></div>

        {#if conflict}<section class="panel mt-5 p-4" aria-labelledby="conflict-title"><h2 id="conflict-title" class="font-semibold">This schedule changed while you were editing</h2><p class="mt-1 text-muted">Choose which version to keep for each difference.</p>{#each conflict.fields as field}<fieldset class="mt-3 border-t border-line pt-3"><legend>{field}</legend><label class="choice mr-4 inline-flex"><input type="radio" name={`conflict-${field}`} value="mine" checked>Your draft</label><label class="choice inline-flex"><input type="radio" name={`conflict-${field}`} value="saved">Saved version</label></fieldset>{/each}<button type="button" class="btn mt-4" on:click={applyConflict}>Apply selected changes</button></section>{/if}
      {/if}
    </div>
    <footer class="flex shrink-0 items-center justify-end gap-2 border-t border-line px-4 pb-[max(12px,env(safe-area-inset-bottom))] pt-3 tab:px-5">{#if missing}<p id="schedule-missing" class="mr-auto text-[12px] text-muted" role="status">{missing}</p>{/if}<a class="btn" href={mode === 'edit' ? `#schedules/${encodeURIComponent(scheduleID)}` : '#schedules'}>Cancel</a><button class="btn-primary" type="submit" disabled={submitDisabled} aria-describedby={missing ? 'schedule-missing' : undefined}>{mode === 'new' ? 'Create schedule' : 'Save'}</button></footer>
  </form>
  {#if leaveOpen}<div class="absolute inset-0 z-50 grid place-items-center bg-black/60 p-4"><div class="float w-full max-w-[420px] p-4" role="alertdialog" aria-modal="true" aria-labelledby="leave-schedule-title"><h2 id="leave-schedule-title" class="font-semibold">Discard unsaved schedule changes?</h2><p class="mt-2 text-muted">The schedule draft has not been saved.</p><div class="mt-4 flex justify-end gap-2"><button type="button" class="btn" on:click={() => leaveOpen = false}>Keep editing</button><button type="button" class="btn-primary" on:click={leave}>Discard and leave</button></div></div></div>{/if}
  {#if removeScriptOpen}<div class="absolute inset-0 z-50 grid place-items-center bg-black/60 p-4"><div class="float w-full max-w-[420px] p-4" role="alertdialog" aria-modal="true" aria-labelledby="remove-script-title"><h2 id="remove-script-title" class="font-semibold">Remove next.js?</h2><p class="mt-2 text-muted">Changing this script schedule to {ruleType} deletes its saved next.js file.</p><div class="mt-4 flex justify-end gap-2"><button type="button" class="btn" on:click={() => removeScriptOpen = false}>Keep editing</button><button type="button" class="btn-primary" on:click={() => { removeScriptOpen = false; scriptRemovalConfirmed = true; void save(); }}>Remove script and save</button></div></div></div>{/if}
</section>
