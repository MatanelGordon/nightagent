<script lang="ts">
  import { onMount, tick } from 'svelte';
  import {
    SOURCE_SECRET_MASK, SourceClientError, createSource, getSources, testSource, updateSource,
    type Source, type SourceDraft, type SourceField, type SourceKind, type SourceList, type SourceTest
  } from '../../lib/sources';
  import Button from '../../lib/ui/Button.svelte';
  import Icon from '../../lib/ui/Icon.svelte';
  import IconButton from '../../lib/ui/IconButton.svelte';
  import { checkLabel, clone, connectionKey, draftFrom, healthLabel, newDraft, plural, relativeAge } from './source-utils';

  export let list: SourceList;
  export let source: Source | null = null;
  export let initialKind = '';
  export let onclose: () => void;
  export let onlist: (next: SourceList) => void;
  export let onremove: (source: Source) => void;

  const isNew = source === null;
  const firstKind = list.kinds.find((item) => item.name === initialKind) ?? list.kinds[0];
  let baseline = source ? draftFrom(source) : newDraft(firstKind);
  let draft = clone(baseline);
  let result: SourceTest | null = null;
  let testing = false;
  let saving = false;
  let alert = '';
  let testError = '';
  let conflict = false;
  let fieldErrors: Record<string, string> = {};
  let leaveOpen = false;
  let pendingNavigation: HTMLElement | null = null;
  let sheet: HTMLElement;
  $: kind = list.kinds.find((item) => item.name === draft.kind) ?? firstKind;
  $: dirty = JSON.stringify(draft) !== JSON.stringify(baseline);
  $: needsTest = !source?.builtin && (isNew || connectionKey(draft) !== connectionKey(baseline));
  $: canSave = dirty && !saving && (!needsTest || !!result?.ok && !!result.test_id);

  function value(field: SourceField): string | number | boolean {
    const current = draft.fields[field.key];
    return (current ?? '') as string | number | boolean;
  }
  function invalidateConnection() { result = null; testError = ''; alert = ''; }
  function setTop(key: keyof SourceDraft, next: unknown, connection = false) {
    draft = { ...draft, [key]: next };
    fieldErrors = { ...fieldErrors, [String(key)]: '' };
    if (connection) invalidateConnection();
  }
  function setField(key: string, next: unknown) {
    draft = { ...draft, fields: { ...draft.fields, [key]: next } };
    fieldErrors = { ...fieldErrors, [key]: '' };
    invalidateConnection();
  }
  function setKind(name: string) {
    const next = list.kinds.find((item) => item.name === name);
    if (!next) return;
    draft = { ...newDraft(next), id: draft.id, name: draft.name, enabled: draft.enabled };
    baseline = newDraft(next);
    invalidateConnection();
  }
  function toggleReadOnly() {
    const readOnly = !draft.read_only;
    draft = { ...draft, read_only: readOnly, ...(readOnly ? { snapshot: 'keep' } : {}) };
    invalidateConnection();
  }
  function validate() {
    const errors: Record<string, string> = {};
    if (isNew && !/^[a-z][a-z0-9-]{0,31}$/.test(draft.id)) errors.id = 'Start with a letter, then use lowercase letters, digits and hyphens, at most 32.';
    if (!draft.name.trim()) errors.name = 'Give this source a name.';
    for (const field of kind.fields) if (field.required && !String(value(field)).trim()) errors[field.key] = `${field.label} is needed.`;
    fieldErrors = errors;
    if (Object.keys(errors).length) void focusError();
    return !Object.keys(errors).length;
  }
  async function focusError() {
    await tick();
    sheet.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus();
  }
  function errorMessage(reason: unknown, area: 'test' | 'save') {
    const message = reason instanceof Error ? reason.message : String(reason);
    if (!(reason instanceof SourceClientError)) { area === 'test' ? testError = message : alert = message; return; }
    if (Object.keys(reason.fields).length) { fieldErrors = { ...fieldErrors, ...reason.fields }; void focusError(); }
    if (reason.code === 'revision_changed') { conflict = true; return; }
    if (reason.code === 'source_test_required') { result = null; testError = 'Test this connection again before saving it.'; return; }
    if (reason.code === 'credentials_required') {
      testError = `${message} Replace the masked credentials, or restore the saved endpoint and CA file.`;
      return;
    }
    if (reason.code === 'id_exists') { fieldErrors = { ...fieldErrors, id: message }; void focusError(); return; }
    const prefixes: Record<string, string> = {
      precondition_required: 'Reload the sources before trying again. ', invalid_request: '',
      id_mismatch: '', kind_changed: '', builtin_source: '', not_found: ''
    };
    const shown = `${prefixes[reason.code] ?? ''}${message}`;
    area === 'test' ? testError = shown : alert = shown;
  }
  async function runTest() {
    if (!validate()) return;
    testing = true; result = null; testError = ''; alert = '';
    try { result = await testSource(draft); }
    catch (reason) { errorMessage(reason, 'test'); }
    finally { testing = false; }
  }
  async function save() {
    if (!canSave || !validate()) return;
    saving = true; alert = ''; testError = ''; conflict = false;
    const submitted = { ...draft, ...(needsTest && result?.test_id ? { test_id: result.test_id } : {}) };
    try {
      const { priority: _priority, ...withoutPriority } = submitted;
      const mutation = isNew
        ? await createSource(withoutPriority, list.etag)
        : await updateSource(submitted, list.etag);
      const item = mutation.item ?? ({
        ...source, ...draft, priority: draft.priority ?? 0, builtin: false, environment: {},
        status: { health: 'unknown', publishing: 0, copies_waiting: 0 }
      } as Source);
      const items = mutation.items ?? (isNew ? [...list.items, item] : list.items.map((entry) => entry.id === item.id ? item : entry));
      onlist({ ...list, etag: mutation.etag, items });
      onclose();
    } catch (reason) { errorMessage(reason, 'save'); }
    finally { saving = false; }
  }
  async function rebase() {
    try {
      const latest = await getSources();
      const live = latest.items.find((item) => item.id === draft.id);
      if (!live) { alert = 'This source was removed elsewhere. Your typed values are still here.'; return; }
      baseline = draftFrom(live);
      for (const [key, variable] of Object.entries(live.environment)) {
        if (variable) draft = { ...draft, fields: { ...draft.fields, [key]: live.fields[key] } };
      }
      conflict = false;
      onlist(latest);
    } catch (reason) { alert = reason instanceof Error ? reason.message : String(reason); }
  }
  function requestClose() { pendingNavigation = null; if (dirty) leaveOpen = true; else onclose(); }
  function beforeUnload(event: BeforeUnloadEvent) { if (dirty) event.preventDefault(); }
  function navigate(event: MouseEvent) {
    if (!dirty) return;
    const target = (event.target as Element | null)?.closest<HTMLElement>('a[href^="#"], button[role="tab"]');
    if (!target || sheet.contains(target)) return;
    event.preventDefault(); event.stopPropagation(); leaveOpen = true;
    pendingNavigation = target;
  }
  function discardAndClose() {
    const target = pendingNavigation;
    onclose();
    if (target) queueMicrotask(() => target.click());
  }
  function keydown(event: KeyboardEvent) {
    if (event.key === 'Escape') { if (leaveOpen) leaveOpen = false; else requestClose(); return; }
    if (event.key !== 'Tab' || leaveOpen) return;
    const focusable = [...sheet.querySelectorAll<HTMLElement>('button:not(:disabled), input:not(:disabled), select:not(:disabled), a[href], [tabindex="0"]')];
    if (!focusable.length) return;
    const first = focusable[0], last = focusable[focusable.length - 1];
    if (event.shiftKey && document.activeElement === first) { event.preventDefault(); last.focus(); }
    else if (!event.shiftKey && document.activeElement === last) { event.preventDefault(); first.focus(); }
  }
  onMount(() => sheet.focus());
</script>

<svelte:window on:beforeunload={beforeUnload} on:click|capture={navigate} on:keydown={keydown} />
<div class="fixed inset-0 z-40 bg-black/60" aria-hidden="true"></div>
<div bind:this={sheet} class="fixed inset-y-0 right-0 z-50 flex w-full min-w-0 flex-col overflow-hidden border-l border-line bg-ink-850 shadow-float tab:w-[520px]" role="dialog" aria-modal="true" aria-label={isNew ? 'Add source' : `Edit ${source?.name}`} tabindex="-1">
  <header class="flex min-h-14 flex-none items-center gap-2 border-b border-line px-4">
    <div class="min-w-0 flex-1"><h2 class="truncate text-[15px] font-semibold">{isNew ? 'Add source' : `Edit ${source?.name}`}</h2>{#if !isNew}<p class="truncate font-mono text-[11px] text-faint">{source?.id} · {kind.label}</p>{/if}</div>
    <IconButton label="Close source editor" icon="x" onclick={requestClose} />
  </header>
  <div class="min-h-0 flex-1 overflow-y-auto overflow-x-hidden px-4 py-5 tab:px-5">
    {#if conflict}<div class="mb-4 rounded-panel border border-bad/40 bg-bad/10 p-3" role="alert"><p class="font-semibold">The sources changed elsewhere.</p><p class="mt-1 text-muted">What you typed is still here and nothing was saved.</p><Button label="Reload and keep my changes" onclick={rebase} /></div>{/if}
    {#if alert}<p class="mb-4 rounded-panel border border-bad/40 bg-bad/10 p-3 text-bad" role="alert">{alert}</p>{/if}
    {#if source}<section class="panel mb-5 p-3" aria-label="Source status"><div class="flex flex-wrap items-center gap-2"><span class="st"><i class={`dot ${source.status.health === 'ok' ? 'bg-ok' : source.status.health === 'slow' ? 'bg-warn' : source.status.health === 'down' ? 'bg-bad' : 'bg-faint'}`}></i>{healthLabel(source.status)}</span><span class="text-[12px] text-muted">Last read {relativeAge(source.status.last_read_at)}{#if source.status.last_read_ms !== undefined}, took {source.status.last_read_ms} ms{/if}</span></div>{#if source.status.last_error}<p class="mt-2 text-[12px] text-bad">{source.status.last_error}</p>{/if}<p class="mt-2 text-[12px] text-muted">{plural(source.status.waiting ?? 0, 'file')} waiting · {plural(source.status.copies_waiting, 'answer')} still to copy back</p></section>{/if}
    {#if source?.builtin}<p class="mb-5 rounded-panel border border-line bg-ink-800 p-3 text-muted">This is NightAgent’s own share. It is always first and cannot be removed. Its folder and “By name” setting remain in Settings › Folders.</p>{/if}
    <div class="grid min-w-0 gap-4 tab:grid-cols-2">
      {#if isNew}<label class="min-w-0"><span class="label">Kind</span><select class="input mt-1" aria-label="Kind" value={draft.kind} on:change={(event) => setKind(event.currentTarget.value)}>{#each list.kinds as option}<option value={option.name}>{option.label}</option>{/each}</select></label>{/if}
      <label class="min-w-0"><span class="label">Name</span><input class="input mt-1" aria-label="Name" value={draft.name} aria-invalid={!!fieldErrors.name} on:input={(event) => setTop('name', event.currentTarget.value)}>{#if fieldErrors.name}<span class="help mt-1 block text-bad">{fieldErrors.name}</span>{/if}</label>
      {#if isNew}<label class="min-w-0"><span class="label">ID</span><input class="input mt-1 font-mono" aria-label="ID" value={draft.id} aria-invalid={!!fieldErrors.id} on:input={(event) => setTop('id', event.currentTarget.value, true)}>{#if fieldErrors.id}<span class="help mt-1 block text-bad">{fieldErrors.id}</span>{/if}</label>{/if}
      {#each kind.fields as field (field.key)}
        <div class={`min-w-0 ${field.secret || field.key === 'path' || field.key === 'endpoint' ? 'tab:col-span-2' : ''}`}>
          <label class="label" for={`source-field-${field.key}`}>{field.label}{#if !field.required && !field.secret} <span class="font-normal text-faint">optional</span>{/if}</label>
          {#if field.secret && source?.environment[field.key]}
            <p class="mt-1 flex min-h-8 items-center gap-2 font-mono text-muted"><span>{SOURCE_SECRET_MASK}</span><span aria-hidden="true">🔒</span><span class="font-sans text-[11px] text-faint">Locked</span></p>
          {:else if field.secret && value(field) === SOURCE_SECRET_MASK}
            <div class="mt-1 flex min-w-0 flex-wrap items-center gap-2"><span class="font-mono text-muted">{SOURCE_SECRET_MASK}</span><span class="text-[11px] text-faint">Set</span><button type="button" class="btn" on:click={() => setField(field.key, '')}>Replace</button></div>
          {:else if field.choices}
            <select id={`source-field-${field.key}`} class="input mt-1" aria-label={field.label} value={String(value(field))} disabled={!!source?.environment[field.key] || !!source?.builtin} on:change={(event) => setField(field.key, event.currentTarget.value)}>{#each field.choices as choice}<option value={choice}>{choice}</option>{/each}</select>
          {:else if field.type === 'boolean'}
            <input id={`source-field-${field.key}`} class="mt-2 size-5" aria-label={field.label} type="checkbox" checked={value(field) === true} disabled={!!source?.environment[field.key] || !!source?.builtin} on:change={(event) => setField(field.key, event.currentTarget.checked)}>
          {:else}
            <input id={`source-field-${field.key}`} class="input mt-1 font-mono" aria-label={field.label} type={field.secret ? 'password' : field.type === 'number' ? 'number' : 'text'} autocomplete={field.secret ? 'new-password' : undefined} value={String(value(field))} disabled={!!source?.environment[field.key] || !!source?.builtin} aria-invalid={!!fieldErrors[field.key]} on:input={(event) => setField(field.key, field.type === 'number' ? Number(event.currentTarget.value) : event.currentTarget.value)}>
          {/if}
          {#if fieldErrors[field.key]}<p class="help mt-1 text-bad">{fieldErrors[field.key]}</p>{/if}
          {#if source?.environment[field.key]}<p class="help mt-1">Locked · Environment · <span class="break-all font-mono">{source.environment[field.key]}</span></p>{:else if field.help}<p class="help mt-1">{field.help}</p>{/if}
        </div>
      {/each}
      <label class="min-w-0"><span class="label">Time limit</span><input class="input mt-1 font-mono" aria-label="Time limit" value={draft.timeout} aria-invalid={!!fieldErrors.timeout} on:input={(event) => setTop('timeout', event.currentTarget.value, true)}>{#if fieldErrors.timeout}<span class="help mt-1 block text-bad">{fieldErrors.timeout}</span>{/if}</label>
    </div>

    {#if !source?.builtin}<section class="mt-7 border-t border-line pt-5" aria-labelledby="source-test-title"><h3 id="source-test-title" class="font-semibold">Test connection</h3><p class="mt-1 text-[12px] text-muted">A new or changed connection must pass before you can save it.</p><div class="mt-3"><Button label={testing ? 'Testing…' : 'Test connection'} disabled={testing} onclick={runTest} /></div>{#if testError}<p class="mt-3 rounded-panel border border-bad/40 bg-bad/10 p-3 text-bad" role="alert">{testError}</p>{/if}{#if result}<div class="mt-3" role="status"><p class={result.ok ? 'font-semibold text-ok' : 'font-semibold text-bad'}>{result.ok ? 'It works' : 'It does not work yet'}</p><ul class="mt-2 space-y-2">{#each result.checks as check}<li class="grid grid-cols-[18px_minmax(0,1fr)_auto] items-start gap-1.5"><Icon name={check.ok ? 'check' : 'x'} size={check.ok ? 'text-ok' : 'text-bad'} /><span>{checkLabel(check.name)}{#if check.detail}<span class="block break-words text-[12px] text-bad">{check.detail}</span>{/if}</span><span class="font-mono text-[11px] text-faint">{check.latency_ms} ms</span></li>{/each}</ul>{#each result.warnings as warning}<p class="mt-3 rounded-panel border border-warn/40 bg-warn/10 p-3 text-warn">{warning}</p>{/each}</div>{/if}</section>{/if}

    <section class="mt-7 border-t border-line pt-5" aria-labelledby="source-use-title"><h3 id="source-use-title" class="font-semibold">How it is used</h3><div class="mt-3 space-y-4">
      <label class="flex items-center justify-between gap-3"><span><span class="block">Run its files by their names at each start</span><span class="help">Otherwise a file waits until you schedule it.</span></span><button type="button" role="switch" aria-label="Run by name" aria-checked={draft.schedule_by_name} class="group inline-grid h-9 w-11 flex-none place-items-center rounded-ctl" disabled={!!source?.builtin} on:click={() => setTop('schedule_by_name', !draft.schedule_by_name)}><span class="flex h-[18px] w-8 items-center rounded-full border border-line-strong bg-ink-700 p-[2px] group-aria-checked:border-accent/50 group-aria-checked:bg-accent/25"><span class="size-3 rounded-full bg-faint transition-transform group-aria-checked:translate-x-[14px] group-aria-checked:bg-accent"></span></span></button></label>
      {#if draft.schedule_by_name}<fieldset><legend class="label">After a start takes a file by name</legend><label class="mt-2 flex gap-2"><input type="radio" name="source-snapshot" value="move" checked={draft.snapshot !== 'keep'} disabled={draft.read_only || !!source?.builtin} on:change={() => setTop('snapshot', 'move')}><span>Remove it from the source <span class="block text-[12px] text-muted">It runs once.</span></span></label><label class="mt-2 flex gap-2"><input type="radio" name="source-snapshot" value="keep" checked={draft.snapshot === 'keep'} disabled={!!source?.builtin} on:change={() => setTop('snapshot', 'keep')}><span>Keep it there <span class="block text-[12px] text-muted">It runs again at every start.</span></span></label></fieldset>{/if}
      <label class="flex items-center justify-between gap-3"><span><span class="block">Read only</span><span class="help">Never edits or removes prompts there.</span></span><button type="button" role="switch" aria-label="Read only" aria-checked={draft.read_only} class="group inline-grid h-9 w-11 flex-none place-items-center rounded-ctl" disabled={!!source?.builtin} on:click={toggleReadOnly}><span class="flex h-[18px] w-8 items-center rounded-full border border-line-strong bg-ink-700 p-[2px] group-aria-checked:border-accent/50 group-aria-checked:bg-accent/25"><span class="size-3 rounded-full bg-faint transition-transform group-aria-checked:translate-x-[14px] group-aria-checked:bg-accent"></span></span></button></label>
    </div><p class="mt-4 rounded-panel border border-warn/40 bg-warn/10 p-3 text-[12px] text-warn">Anyone who can write prompts here can make the configured harness run commands on this machine.</p></section>
    {#if source && !source.builtin}<button type="button" class="btn-quiet mt-7 text-bad" on:click={() => onremove(source!)}><Icon name="trash" />Remove this source</button>{/if}
  </div>
  <footer class="flex flex-none items-center gap-2 border-t border-line px-4 pb-[max(12px,env(safe-area-inset-bottom))] pt-3"><span class="min-w-0 flex-1 truncate text-[12px] text-muted">{needsTest ? result?.ok ? 'Test passed' : 'Test the connection to save' : dirty ? 'Unsaved changes' : 'No changes'}</span><button type="button" class="btn-quiet" on:click={requestClose}>{isNew ? 'Cancel' : 'Close'}</button><button type="button" class="btn-primary" disabled={!canSave} on:click={save}>{saving ? 'Saving…' : isNew ? 'Add source' : 'Save'}</button></footer>
</div>

{#if leaveOpen}<div class="fixed inset-0 z-[60] grid place-items-center bg-black/60 p-4"><div class="float w-full max-w-[420px] p-4" role="alertdialog" aria-modal="true" aria-label="Discard unsaved source changes?"><h2 class="font-semibold">Discard unsaved source changes?</h2><p class="mt-2 text-muted">The source has changes that have not been saved.</p><div class="mt-4 flex justify-end gap-2"><button type="button" class="btn" on:click={() => leaveOpen = false}>Keep editing</button><button type="button" class="btn-primary" on:click={discardAndClose}>Discard and close</button></div></div></div>{/if}
