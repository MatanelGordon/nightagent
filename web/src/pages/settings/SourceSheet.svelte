<script lang="ts">
  import { duration, relative } from '../../lib/format';
  import { onMount, tick } from 'svelte';
  import { keepsAnswers } from '../../lib/queue';
  import {
    SOURCE_SECRET_MASK, SourceClientError, createSource, getSources, testSource, updateSource,
    type Source, type SourceDraft, type SourceField, type SourceList, type SourceMutation, type SourceTest
  } from '../../lib/sources';
  import Button from '../../lib/ui/Button.svelte';
  import Notice from '../../lib/ui/Notice.svelte';
  import Dialog from '../../lib/ui/Dialog.svelte';
  import Icon from '../../lib/ui/Icon.svelte';
  import IconButton from '../../lib/ui/IconButton.svelte';
  import Switch from '../../lib/ui/Switch.svelte';
  import { guardLeave } from '../../lib/ui/leave-guard';
  import Drawer from '../../lib/ui/Drawer.svelte';
  import ConnectionTestResult from './ConnectionTestResult.svelte';
  import FieldInput from './FieldInput.svelte';
  import SftpHostKey from './SftpHostKey.svelte';
  import SourcePool from './SourcePool.svelte';
  import {
    changeNote, clone, connectionKey, draftFrom, draftProblems, formFields, healthDot, healthLabel, healthOf, idFromName, mergeDraft, newDraft,
    plural, problemText, refusedField, seconds, signInOf, snapshotAfterReadOnly, startsReadOnly, submittedSource
  } from './source-utils';

  export let list: SourceList;
  export let source: Source | null = null;
  export let onclose: () => void;
  export let onlist: (next: SourceList) => void;
  export let onsaved: (result: SourceMutation, draft: SourceDraft) => void | Promise<void>;
  export let onremove: (source: Source) => void;

  // What most sources leave as it is stands under More options.
  const rare = ['inbox', 'outputs', 'session_token', 'addressing', 'refresh_interval', 'ca_file', 'claim_mode', 'read_connections', 'write_connections'];
  const kindNotes: Record<string, string> = {
    folder: 'A folder on this machine, such as a mounted network share.',
    s3: 'AWS S3, MinIO, R2 and other stores that speak S3.',
    sftp: 'A folder on a server you reach over SSH, with a private key or a password.'
  };
  // The service writes one minute as 1m0s, so durations are compared by their length.
  const usual = (field: SourceField, value: unknown) => field.type === 'duration'
    ? seconds(String(value ?? '')) === seconds(String(field.default ?? '')) : String(value ?? '') === String(field.default ?? '');
  const unusual = (saved: SourceDraft) => seconds(saved.timeout) !== 30 || (list.kinds.find((item) => item.name === saved.kind)?.fields ?? [])
    .some((field) => rare.includes(field.key) && !usual(field, saved.fields[field.key]));

  const isNew = source === null;
  const builtin = source?.builtin ?? false;
  // The version the draft is based on. The list may be read again meanwhile; saving with its newer version
  // would silently undo what changed in between.
  let etag = list.etag;
  let baseline = source ? draftFrom(source) : newDraft(list.kinds[0]);
  // before is the source that baseline was made from.
  let before = source;
  let draft = clone(baseline);
  let cleared: Record<string, boolean> = {};
  let idTyped = false;
  let snapshotBefore = snapshotAfterReadOnly(baseline);
  let result: SourceTest | null = null;
  let testing = false;
  let saving = false;
  let conflict = false;
  let reloading = false;
  let note = '';
  let alert = '';
  let testError = '';
  let testNote = '';
  let fieldErrors: Record<string, string> = {};
  let leaveOpen = false;
  let pendingNavigation: (() => void) | null = null;
  // A new source starts with the choice of its kind, when there is one.
  let choosing = isNew && list.kinds.length > 1;
  let moreOpen = !isNew && unusual(baseline);
  let sheet: HTMLElement | null = null;
  let content: HTMLElement | null = null;

  $: shown = source ? list.items.find((item) => item.id === source?.id) ?? source : null;
  $: locks = shown?.environment ?? {};
  $: health = shown ? healthOf(shown) : 'unknown';
  $: kind = list.kinds.find((item) => item.name === draft.kind) ?? list.kinds[0];
  $: fields = formFields(draft, kind);
  $: mainFields = fields.filter((field) => !rare.includes(field.key));
  $: moreFields = fields.filter((field) => rare.includes(field.key));
  $: dirty = JSON.stringify(draft) !== JSON.stringify(baseline);
  $: needsTest = !builtin && (isNew || connectionKey(draft) !== connectionKey(baseline));
  // A source without a value of its own does what Settings › Folders & history says; the inbox carries that value.
  // Only move takes a file away: copy leaves it there, as keep does.
  // Switching Read only off can change what a start does with a taken file, so an SFTP source that may write shows that choice also without By name.
  $: choosesSnapshot = draft.kind === 'sftp' && !draft.read_only;
  $: inheritedSnapshot = list.items.find((item) => item.builtin)?.snapshot || 'move';
  $: canSave = dirty && !saving && !reloading && (!needsTest || !!result?.ok && !!result.test_id);
  $: footer = needsTest ? result?.ok ? 'Test passed' : result ? 'The test must pass before you can save' : 'Test the connection to save' : dirty ? 'Unsaved changes' : 'No changes';

  function change(next: SourceDraft, ...keys: string[]) {
    if (connectionKey(next) !== connectionKey(draft)) { result = null; testError = ''; testNote = ''; }
    draft = next;
    alert = ''; note = '';
    if (keys.some((key) => fieldErrors[key])) fieldErrors = { ...fieldErrors, ...Object.fromEntries(keys.map((key) => [key, ''])) };
  }
  function setName(name: string) {
    const follows = isNew && !idTyped;
    change({ ...draft, name, ...(follows ? { id: idFromName(name) } : {}) }, 'name', ...(follows ? ['id'] : []));
  }
  function setField(key: string, value: unknown, clear = false) {
    cleared = { ...cleared, [key]: clear };
    change({ ...draft, fields: { ...draft.fields, [key]: value } }, key);
  }
  function setKind(name: string) {
    const next = list.kinds.find((item) => item.name === name);
    if (!next) return;
    baseline = newDraft(next);
    snapshotBefore = snapshotAfterReadOnly(baseline);
    cleared = {}; fieldErrors = {};
    change({ ...newDraft(next), id: draft.id, name: draft.name });
  }
  async function choose(name: string) {
    if (name !== draft.kind) setKind(name);
    choosing = false;
    await tick();
    sheet?.querySelector<HTMLElement>('#source-name')?.focus();
  }
  async function chooseAgain() {
    choosing = true;
    await tick();
    sheet?.querySelector<HTMLElement>('[data-kind]')?.focus();
  }
  function setReadOnly(readOnly: boolean) {
    if (readOnly) snapshotBefore = draft.snapshot;
    change({ ...draft, read_only: readOnly, snapshot: locks.snapshot ? draft.snapshot : readOnly ? 'keep' : snapshotBefore }, 'read_only', 'outputs');
  }

  async function showProblems(problems: Record<string, string>) {
    fieldErrors = { ...fieldErrors, ...problems };
    if (Object.keys(problems).some((key) => key === 'timeout' || rare.includes(key))) moreOpen = true;
    await tick();
    sheet?.querySelector<HTMLElement>('[data-problem="true"]')?.focus();
  }
  function valid() {
    fieldErrors = {};
    const problems = draftProblems(draft, baseline, list, isNew, cleared);
    if (!Object.keys(problems).length) return true;
    void showProblems(problems);
    return false;
  }
  function refused(reason: unknown, area: 'test' | 'save') {
    const message = problemText(reason);
    if (reason instanceof SourceClientError) {
      if (reason.code === 'revision_changed' || reason.code === 'precondition_required') {
        conflict = true;
        if (content) content.scrollTop = 0;
        return;
      }
      if (reason.code === 'source_test_required') { result = null; testError = 'Test this connection again before saving it.'; return; }
      if (reason.code === 'credentials_required') {
        result = null;
        testError = `${message}. Replace the masked credentials, or restore the saved endpoint and CA file.`;
        const masked = kind.fields.filter((field) => field.secret && draft.fields[field.key] === SOURCE_SECRET_MASK && !locks[field.key]);
        void showProblems(Object.fromEntries(masked.map((field) => [field.key, 'Enter it again: the place it is sent to has changed.'])));
        return;
      }
      const problems = { ...reason.fields, ...(reason.code === 'id_exists' ? { id: `${message}.` } : {}), ...refusedField(reason.message, draft, kind) };
      const known = ['id', 'name', 'timeout', 'read_only', ...kind.fields.map((field) => field.key)];
      if (Object.keys(problems).length && Object.keys(problems).every((key) => known.includes(key))) { void showProblems(problems); return; }
    }
    if (area === 'test') testError = `The test could not run: ${message}.`;
    else { alert = `Not saved: ${message}. What you typed is still here.`; if (content) content.scrollTop = 0; }
  }

  async function runTest() {
    if (testing || !valid()) return;
    const tested = connectionKey(draft);
    testing = true; result = null; testError = ''; testNote = '';
    try {
      const answer = await testSource(submittedSource(draft, list));
      if (connectionKey(draft) === tested) result = answer;
      else testNote = 'The connection changed during the test. Test it again.';
    } catch (reason) {
      if (connectionKey(draft) === tested) refused(reason, 'test');
      else testNote = 'The connection changed during the test. Test it again.';
    } finally { testing = false; }
  }
  async function save() {
    if (!canSave || !valid()) return;
    saving = true; alert = ''; testError = ''; conflict = false; note = '';
    const submitted = submittedSource({ ...draft, name: draft.name.trim(), ...(needsTest && result?.test_id ? { test_id: result.test_id } : {}) }, list);
    try {
      const { priority: _priority, ...withoutPriority } = submitted;
      await onsaved(isNew ? await createSource(withoutPriority, etag) : await updateSource(submitted, etag), draft);
    } catch (reason) { refused(reason, 'save'); }
    finally { saving = false; }
  }
  async function rebase() {
    if (reloading) return;
    reloading = true; alert = '';
    try {
      const latest = await getSources();
      const live = latest.items.find((item) => item.id === source?.id);
      if (!isNew && !live) {
        onlist(latest);
        alert = 'This source was removed elsewhere, so it can no longer be saved. What you typed is still here.';
        return;
      }
      // The fields of one kind say nothing about another, so nothing typed is carried over.
      if (live && live.kind !== baseline.kind) {
        alert = `${changeNote(before ?? live, live, latest)} It is another kind of source now, so what you typed cannot be saved to it. Close this and open it again.`;
        onlist(latest);
        return;
      }
      const changes = before && live ? ` ${changeNote(before, live, latest)}` : '';
      if (live) {
        before = live;
        const next = mergeDraft(baseline, draft, live);
        const base = draftFrom(live);
        change(next);
        baseline = base;
      }
      etag = latest.etag;
      onlist(latest);
      conflict = false;
      note = `Read again.${changes} Your changes are kept on top; save when ready.`;
      sheet?.focus();
    } catch (reason) { alert = `The sources could not be read: ${problemText(reason)}. What you typed is still here.`; }
    finally { reloading = false; }
  }

  // While a save is under way nothing closes the sheet: its result is still to be shown.
  function requestClose() {
    if (saving) return;
    pendingNavigation = null;
    if (dirty) leaveOpen = true; else onclose();
  }
  function beforeUnload(event: BeforeUnloadEvent) { if (dirty) event.preventDefault(); }
  function navigate(event: MouseEvent) {
    if (!dirty) return;
    const target = (event.target as Element | null)?.closest<HTMLElement>('a[href^="#"], button[role="tab"]');
    if (!target || target.hasAttribute('data-overlay') || sheet?.contains(target)) return;
    event.preventDefault(); event.stopPropagation();
    askToLeave(() => target.click());
  }
  function askToLeave(go: () => void) {
    if (saving) return;
    pendingNavigation = go;
    leaveOpen = true;
  }
  function discardAndClose() {
    const go = pendingNavigation;
    onclose();
    if (go) queueMicrotask(go);
  }
  onMount(() => guardLeave({ blocks: () => dirty, ask: askToLeave }));
</script>

<svelte:window on:beforeunload={beforeUnload} on:click|capture={navigate} />
<Drawer open framed bind:node={sheet} bind:body={content} label={isNew ? 'Add source' : `Edit ${baseline.name}`} {requestClose} {onclose}>
  <header slot="header" class="flex min-h-14 flex-none items-center gap-2 border-b border-line px-4">
    {#if isNew && !choosing && list.kinds.length > 1}<button type="button" class="btn-icon -ml-2" aria-label="Back to the kinds" disabled={saving} on:click={chooseAgain}><Icon name="back" /></button>{/if}
    <div class="min-w-0 flex-1"><h2 class="heading truncate">{isNew ? 'Add source' : `Edit ${baseline.name}`}</h2>{#if !choosing}<p class="truncate text-xs text-faint">{#if source}<span class="font-mono">{source.id}</span>{' · '}{/if}{kind.label}</p>{/if}</div>
    <IconButton label="Close source editor" icon="x" onclick={requestClose} />
  </header>
    <fieldset class="min-w-0" disabled={saving}>
    {#if choosing}
      <p class="text-muted">What kind of place is it?</p>
      <div class="mt-3 space-y-2">{#each list.kinds as option}<button type="button" data-kind={option.name} class="flex w-full items-center gap-3 rounded-panel border border-line bg-ink-800 p-3 text-left hover:border-line-strong hover:bg-ink-700" on:click={() => choose(option.name)}><Icon name={option.name === 's3' ? 'sources' : 'prompts'} /><span class="min-w-0 flex-1"><span class="block font-semibold">{option.label}</span>{#if kindNotes[option.name]}{' '}<span class="block text-xs text-muted">{kindNotes[option.name]}</span>{/if}</span><Icon name="chevron-right" /></button>{/each}</div>
    {:else}
    {#if conflict}<Notice class="mb-4"><p class="font-semibold text-fg">The sources changed elsewhere.</p><p class="mt-1 text-muted">What you typed is still here and nothing was saved.</p><Button slot="actions" label={reloading ? 'Reading…' : 'Reload and keep my changes'} disabled={reloading} onclick={rebase} /></Notice>{/if}
    {#if alert}<Notice class="mb-4 break-words">{alert}</Notice>{/if}
    {#if note}<p class="mb-4 rounded-panel border border-line bg-ink-800 p-3 text-muted" role="status">{note}</p>{/if}
    {#if shown}<section class="panel mb-5 p-3" aria-label="Source status">
      <div class="flex flex-wrap items-center gap-2"><span class="st"><i class={`dot ${healthDot(health)}`}></i>{healthLabel(health)}</span>{#if shown.status.last_read_at}<span class="text-xs text-muted">Last read {relative(shown.status.last_read_at)}{#if shown.enabled && shown.status.last_read_ms !== undefined}, took {duration(shown.status.last_read_ms)}{/if}</span>{/if}</div>
      {#if health === 'down' && shown.status.last_error}<p class="mt-2 break-words text-xs text-bad">{shown.status.last_error}{#if shown.status.last_error_at}{' '}<span class="text-faint">({relative(shown.status.last_error_at)})</span>{/if}</p>{/if}
      {#if health === 'slow'}<p class="mt-2 text-xs text-warn">It answers, but a read uses more than half of its time limit. Past the limit, it counts as down.</p>{/if}
      <p class="mt-2 text-xs text-muted">{#if shown.status.waiting !== undefined}{plural(shown.status.waiting, 'prompt')} waiting{health === 'down' ? ' when last read' : ''}{:else}Prompts not counted yet{/if}{#if keepsAnswers(shown)}{' · '}{plural(shown.status.copies_waiting, 'answer')} still to copy back{#if shown.status.copies_failed}{' · '}{plural(shown.status.copies_failed, 'answer')} not copied, NightAgent stopped trying{/if}{/if}</p>
      {#if shown.status.publish_error}<p class="mt-2 break-words text-xs text-bad">The last copy failed: {shown.status.publish_error}</p>{/if}
      <SourcePool pool={shown.status.pool} readOnly={shown.read_only} />
    </section>{/if}
    {#if builtin}<p class="mb-5 rounded-panel border border-line bg-ink-800 p-3 text-muted">This is NightAgent’s own inbox. It is always listed first and cannot be removed. Its folder is set in Settings › Folders & history. By name is set in Settings › Working hours.</p>{/if}
    <div class="grid min-w-0 gap-4 tab:grid-cols-2">
      <div class="min-w-0"><label class="label" for="source-name">Name</label><input id="source-name" class="input mt-1" autocomplete="off" value={draft.name} disabled={!!locks.name} aria-invalid={!!fieldErrors.name} aria-describedby="source-name-help" data-problem={!!fieldErrors.name} on:input={(event) => setName(event.currentTarget.value)}><p id="source-name-help" class="help mt-1">{#if fieldErrors.name}<span class="text-bad">{fieldErrors.name}</span>{:else if locks.name}Set by <span class="break-all font-mono">{locks.name}</span>{/if}</p></div>
      {#if isNew}<div class="min-w-0"><label class="label" for="source-id">ID</label><input id="source-id" class="input mt-1 font-mono" autocomplete="off" value={draft.id} aria-invalid={!!fieldErrors.id} aria-describedby="source-id-help" data-problem={!!fieldErrors.id} on:input={(event) => { idTyped = true; change({ ...draft, id: event.currentTarget.value }, 'id'); }}><p id="source-id-help" class="help mt-1">{#if fieldErrors.id}<span class="block text-bad">{fieldErrors.id}</span>{/if}It cannot be changed later.</p></div>{/if}
      {#if !builtin}{#each mainFields as field (`${kind.name}/${field.key}`)}
        {#if kind.name === 'sftp' && field.key === 'auth'}<fieldset class="min-w-0 tab:col-span-2" disabled={!!locks.auth}><legend class="label">Sign in with</legend>
          <label class="choice mt-2"><input type="radio" name="source-auth" checked={signInOf(draft) === 'key'} data-problem={!!fieldErrors.auth} on:change={() => setField('auth', 'key')}><span>A private key</span></label>
          <label class="choice mt-2"><input type="radio" name="source-auth" checked={signInOf(draft) === 'password'} on:change={() => setField('auth', 'password')}><span>A password</span></label>
          {#if fieldErrors.auth}<p class="help mt-1 text-bad">{fieldErrors.auth}</p>{:else if locks.auth}<p class="help mt-1">Set by <span class="break-all font-mono">{locks.auth}</span></p>{/if}
        </fieldset>
        {:else}<FieldInput {field} value={(draft.fields[field.key] ?? '') as string} saved={baseline.fields[field.key] === SOURCE_SECRET_MASK} cleared={!!cleared[field.key]} variable={locks[field.key] ?? ''} error={fieldErrors[field.key] ?? ''} onchange={(value, clear) => setField(field.key, value, clear)} />
          {#if kind.name === 'sftp' && field.key === 'host_key' && !locks.host_key}<SftpHostKey host={String(draft.fields.host ?? '')} port={draft.fields.port} current={String(draft.fields.host_key ?? '')} onuse={(key) => setField('host_key', key)} />{/if}
        {/if}
      {/each}{/if}
      {#if builtin}<div class="min-w-0"><label class="label" for="source-timeout">Time limit</label><input id="source-timeout" class="input mt-1 font-mono" autocomplete="off" value={draft.timeout} disabled={!!locks.timeout} aria-invalid={!!fieldErrors.timeout} aria-describedby="source-timeout-help" data-problem={!!fieldErrors.timeout} on:input={(event) => change({ ...draft, timeout: event.currentTarget.value }, 'timeout')}><p id="source-timeout-help" class="help mt-1">{#if fieldErrors.timeout}<span class="block text-bad">{fieldErrors.timeout}</span>{/if}{#if locks.timeout}Set by <span class="break-all font-mono">{locks.timeout}</span>{:else}For one read or write. 5s to 5m.{/if}</p></div>{/if}
    </div>
    {#if !builtin}<details class="mt-5" bind:open={moreOpen}><summary class="cursor-pointer font-medium text-muted hover:text-fg">More options</summary>
      <div class="mt-4 grid min-w-0 gap-4 tab:grid-cols-2">
        {#each moreFields as field (`${kind.name}/${field.key}`)}<FieldInput {field} value={(draft.fields[field.key] ?? '') as string} saved={baseline.fields[field.key] === SOURCE_SECRET_MASK} cleared={!!cleared[field.key]} variable={locks[field.key] ?? ''} error={fieldErrors[field.key] ?? ''} onchange={(value, clear) => setField(field.key, value, clear)} />{/each}
        <div class="min-w-0"><label class="label" for="source-timeout">Time limit</label><input id="source-timeout" class="input mt-1 font-mono" autocomplete="off" value={draft.timeout} disabled={!!locks.timeout} aria-invalid={!!fieldErrors.timeout} aria-describedby="source-timeout-help" data-problem={!!fieldErrors.timeout} on:input={(event) => change({ ...draft, timeout: event.currentTarget.value }, 'timeout')}><p id="source-timeout-help" class="help mt-1">{#if fieldErrors.timeout}<span class="block text-bad">{fieldErrors.timeout}</span>{/if}{#if locks.timeout}Set by <span class="break-all font-mono">{locks.timeout}</span>{:else}For one read or write. 5s to 5m.{/if}</p></div>
      </div>
    </details>{/if}

    {#if !builtin}
      <section class="mt-7 border-t border-line pt-5" aria-labelledby="source-test-title"><h3 id="source-test-title" class="subheading">Test connection</h3><p class="mt-1 text-xs text-muted">A new or changed connection must pass before you can save it.</p>
        <div class="mt-3"><button type="button" class="btn" aria-disabled={testing} on:click={runTest}>{testing ? 'Testing…' : 'Test connection'}</button></div>
        {#if testError}<Notice class="mt-3 break-words">{testError}</Notice>{/if}
        {#if testNote}<p class="mt-3 text-warn" role="status">{testNote}</p>{/if}
        {#if result}<ConnectionTestResult {result} />{/if}
      </section>

      <section class="mt-7 border-t border-line pt-5" aria-labelledby="source-use-title"><h3 id="source-use-title" class="subheading">How it is used</h3><div class="mt-3 space-y-4">
        <div class="flex items-center justify-between gap-3"><div><p>Run its files by their names at each start</p><p class="help">Off: a file waits until you add it to the queue. On: every start takes all files named like 1a-plan.md.</p></div><Switch label="Run by name" checked={draft.schedule_by_name} disabled={!!locks.schedule_by_name} title={locks.schedule_by_name && `Set by ${locks.schedule_by_name}`} onchange={(on) => change({ ...draft, schedule_by_name: on })} /></div>
        {#if draft.schedule_by_name || choosesSnapshot}<fieldset disabled={draft.read_only || !!locks.snapshot}><legend class="label">After a start takes a file by name</legend>
          <label class="choice mt-2"><input type="radio" name="source-snapshot" checked={draft.snapshot === 'move'} on:change={() => change({ ...draft, snapshot: 'move' })}><span>Remove it from the source <span class="block text-xs text-muted">It runs once.</span></span></label>
          <label class="choice mt-2"><input type="radio" name="source-snapshot" checked={draft.snapshot === 'keep' || draft.snapshot === 'copy'} on:change={() => change({ ...draft, snapshot: 'keep' })}><span>Keep it there <span class="block text-xs text-muted">It runs again each time the working hours open.</span></span></label>
          {#if !baseline.snapshot || !draft.snapshot}<label class="choice mt-2"><input type="radio" name="source-snapshot" checked={!draft.snapshot} on:change={() => change({ ...draft, snapshot: '' })}><span>As set in Settings › Folders & history <span class="block text-xs text-muted">{inheritedSnapshot === 'move' ? 'Now it is removed there and runs once.' : 'Now it stays there and runs again each time the working hours open.'}</span></span></label>{/if}
        </fieldset>{/if}
        <div class="flex items-center justify-between gap-3"><div><p>Read only</p><p class="help">{#if fieldErrors.read_only}<span class="text-bad">{fieldErrors.read_only}</span>{:else if kind.name === 'sftp'}{#if draft.read_only}NightAgent writes nothing to the server: it only reads the prompts. Turn it off to let a start take prompts and copy answers back.{:else}When a start removes a prompt, it first moves it into a .nightagent folder on the server, so no other NightAgent runs it too. Answers can be copied back.{/if}{:else}NightAgent never changes the prompts there: no edits, no deletes.{/if}</p></div><Switch label="Read only" checked={draft.read_only} disabled={!!locks.read_only} data-problem={!!fieldErrors.read_only} title={locks.read_only ? `Set by ${locks.read_only}` : undefined} onchange={setReadOnly} /></div>
      </div><p class="mt-4 rounded-panel border border-warn/40 bg-warn/10 p-3 text-xs text-warn">Anyone who can write prompts here can make the configured harness run commands on this machine.</p></section>
      {#if shown}<button type="button" class="btn-quiet -ml-2.5 mt-7 text-bad" on:click={() => shown && onremove(shown)}><Icon name="trash" />Remove this source…</button>{/if}
    {/if}
    {/if}
    </fieldset>
  <footer slot="footer" class="flex flex-none items-center gap-2 border-t border-line px-4 pb-[max(12px,env(safe-area-inset-bottom))] pt-3"><span class="min-w-0 flex-1 text-xs text-muted">{choosing ? '' : footer}</span><button type="button" class="btn-quiet" disabled={saving} on:click={requestClose}>{isNew ? 'Cancel' : 'Close'}</button>{#if !choosing}<button type="button" class="btn-primary" disabled={!canSave} on:click={save}>{saving ? 'Saving…' : isNew ? 'Add source' : 'Save'}</button>{/if}</footer>
</Drawer>

{#if leaveOpen}<Dialog title="Discard what you typed?" onclose={() => leaveOpen = false}><p class="mt-2 text-muted">Your changes to this source have not been saved.</p><svelte:fragment slot="actions"><button type="button" class="btn" data-autofocus on:click={() => leaveOpen = false}>Keep editing</button><button type="button" class="btn-danger" on:click={discardAndClose}>Discard</button></svelte:fragment></Dialog>{/if}
