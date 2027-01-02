<script lang="ts">
  import { onMount, tick } from 'svelte';
  import {
    MODEL_SECRET_MASK, ModelClientError, createModel, getModels, testModel, updateModel,
    type Model, type ModelDraft, type ModelList, type ModelMutation, type ModelTest
  } from '../../lib/models';
  import Button from '../../lib/ui/Button.svelte';
  import Notice from '../../lib/ui/Notice.svelte';
  import Dialog from '../../lib/ui/Dialog.svelte';
  import IconButton from '../../lib/ui/IconButton.svelte';
  import { guardLeave } from '../../lib/ui/leave-guard';
  import Drawer from '../../lib/ui/Drawer.svelte';
  import ConnectionTestResult from './ConnectionTestResult.svelte';
  import FieldInput from './FieldInput.svelte';
  import ModelExtraBody from './ModelExtraBody.svelte';
  import ModelExtraHeaders from './ModelExtraHeaders.svelte';
  import RemoveModel from './RemoveModel.svelte';
  import { advancedSummary, credentialsAgain, extraTypes, hasMaskedHeader } from './model-extras';
  import {
    cloneModel, mergeModelDraft, modelChanged, modelChangeNote, modelConnectionKey, modelDeleteVariable, modelDraft,
    modelID, modelProblem, modelProblems, modelRefusedFields, modelUseVariable, moveSentence, newModelDraft, plannedMoves, submittedModel
  } from './model-utils';

  export let list: ModelList;
  export let model: Model | null = null;
  export let onclose: () => void;
  export let onlist: (next: ModelList) => void;
  export let onreload: () => Promise<ModelList>;
  export let onsaved: (result: ModelMutation, draft: ModelDraft, before: ModelList) => void | Promise<void>;
  export let onremoved: (result: ModelMutation | null, model: Model, note: string) => void | Promise<void>;

  const isNew = model === null;
  let etag = list.etag;
  let baseline = model ? modelDraft(model) : newModelDraft(list);
  let before = model;
  let draft = cloneModel(baseline);
  let idTyped = false;
  let cleared: Record<string, boolean> = {};
  let result: ModelTest | null = null;
  let testing = false;
  let saving = false;
  let conflict = false;
  let reloading = false;
  let gone = false;
  let note = '';
  let alert = '';
  let testError = '';
  let fieldErrors: Record<string, string> = {};
  let leaveOpen = false;
  let removing = false;
  let sheet: HTMLElement | null = null;
  let advancedOpen = false;

  $: shown = model && !gone ? list.items.find((item) => item.id === model?.id) ?? model : null;
  $: locks = shown?.environment ?? {};
  $: kind = list.kinds.find((item) => item.name === draft.kind) ?? list.kinds[0];
  $: connectionFields = kind?.fields.filter((field) => ['url', 'model', 'token'].includes(field.key)) ?? [];
  $: advancedFields = kind?.fields.filter((field) => extraTypes.includes(field.type)) ?? [];
  $: limitFields = kind?.fields.filter((field) => !['url', 'model', 'token'].includes(field.key) && !extraTypes.includes(field.type)) ?? [];
  $: if (advancedFields.some((field) => fieldErrors[field.key])) advancedOpen = true;
  $: dirty = modelChanged(draft, baseline, list);
  $: needsTest = isNew || modelConnectionKey(draft) !== modelConnectionKey(baseline);
  $: canSave = dirty && !saving && !reloading && !gone && (!needsTest || !!result?.ok && !!result.test_id);
  $: moveNote = moveSentence(plannedMoves(draft, list), list);
  $: footer = needsTest ? result?.ok ? 'Test passed' : 'Test the connection to save' : dirty ? 'Unsaved changes' : 'No changes';
  $: deleteVariable = shown ? modelDeleteVariable(shown) : '';

  function change(next: ModelDraft, ...keys: string[]) {
    if (modelConnectionKey(next) !== modelConnectionKey(draft)) { result = null; testError = ''; }
    draft = next; alert = ''; note = '';
    if (keys.some((key) => fieldErrors[key])) fieldErrors = { ...fieldErrors, ...Object.fromEntries(keys.map((key) => [key, ''])) };
  }
  function setName(name: string) {
    const follows = isNew && !idTyped;
    change({ ...draft, name, ...(follows ? { id: modelID(name) } : {}) }, 'name', ...(follows ? ['id'] : []));
  }
  function setField(key: string, value: unknown, clear = false) {
    cleared = { ...cleared, [key]: clear };
    change({ ...draft, fields: { ...draft.fields, [key]: value } }, key);
  }
  function setKind(name: string) {
    const next = list.kinds.find((item) => item.name === name);
    if (!next) return;
    change({ ...draft, kind: name, fields: Object.fromEntries(next.fields.map((field) => [field.key, cloneModel(field.default)])) });
    cleared = {}; fieldErrors = {}; result = null;
  }
  function setUse(name: string, checked: boolean) {
    const uses = checked ? [...draft.uses, name] : draft.uses.filter((use) => use !== name);
    change({ ...draft, uses });
  }
  function useVariable(name: string) {
    return modelUseVariable(draft.id, name, list);
  }
  async function showProblems(problems: Record<string, string>) {
    fieldErrors = { ...fieldErrors, ...problems };
    await tick();
    sheet?.querySelector<HTMLElement>('[data-problem="true"]')?.focus();
  }
  function valid() {
    fieldErrors = {};
    const problems = modelProblems(draft, baseline, list, isNew, cleared);
    if (!Object.keys(problems).length) return true;
    void showProblems(problems);
    return false;
  }
  function refused(reason: unknown, area: 'test' | 'save') {
    const message = modelProblem(reason);
    if (reason instanceof ModelClientError) {
      if (reason.code === 'revision_changed' || reason.code === 'precondition_required') {
        conflict = true;
        return;
      }
      if (reason.code === 'model_test_required') { result = null; testError = 'Test this connection again before saving it.'; return; }
      if (reason.code === 'credentials_required') {
        result = null; testError = `${message}. Replace the masked secret or restore the saved URL.`;
        const again = {
          ...(draft.fields.token === MODEL_SECRET_MASK && !locks.token ? { token: credentialsAgain } : {}),
          ...(hasMaskedHeader(draft.fields.extra_headers) && !locks.extra_headers ? { extra_headers: credentialsAgain } : {})
        };
        if (Object.keys(again).length) void showProblems(again);
        return;
      }
      const problems = { ...reason.fields, ...(reason.code === 'id_exists' ? { id: `${message}.` } : {}), ...modelRefusedFields(reason.message, draft, kind?.fields ?? []) };
      const known = ['id', 'name', ...(kind?.fields.map((field) => field.key) ?? [])];
      if (Object.keys(problems).length && Object.keys(problems).every((key) => known.includes(key))) { void showProblems(problems); return; }
    }
    if (area === 'test') testError = `The test could not run: ${message}.`;
    else alert = `Not saved: ${message}. What you typed is still here.`;
  }
  async function runTest() {
    if (testing || !valid()) return;
    const tested = modelConnectionKey(draft);
    testing = true; result = null; testError = '';
    try {
      const answer = await testModel(submittedModel(draft, list));
      if (tested === modelConnectionKey(draft)) result = answer;
    } catch (reason) { if (tested === modelConnectionKey(draft)) refused(reason, 'test'); }
    finally { testing = false; }
  }
  async function save() {
    if (!canSave || !valid()) return;
    saving = true; alert = ''; testError = ''; conflict = false; note = '';
    const submitted = submittedModel({ ...draft, name: draft.name.trim(), ...(needsTest && result?.test_id ? { test_id: result.test_id } : {}) }, list);
    try { await onsaved(isNew ? await createModel(submitted, etag) : await updateModel(submitted, etag), submitted, list); }
    catch (reason) { refused(reason, 'save'); }
    finally { saving = false; }
  }
  async function rebase() {
    if (reloading) return;
    reloading = true; alert = '';
    try {
      const latest = await getModels();
      const live = latest.items.find((item) => item.id === model?.id);
      onlist(latest);
      etag = latest.etag;
      if (!isNew && !live) {
        gone = true;
        conflict = false;
        alert = 'This model was removed elsewhere, so it can no longer be saved. What you typed is still here.';
        return;
      }
      if (live && live.kind !== baseline.kind) {
        conflict = false;
        alert = `${modelChangeNote(before ?? live, live, latest)} It is another kind of model now, so what you typed cannot be saved to it. Close this and open it again.`;
        return;
      }
      const changes = before && live ? ` ${modelChangeNote(before, live, latest)}` : '';
      if (live) {
        const next = mergeModelDraft(baseline, draft, live, latest);
        before = live;
        change(next);
        baseline = modelDraft(live);
      }
      conflict = false;
      note = `Read again.${changes} Your changes are kept on top; save when ready.`;
      sheet?.focus();
    } catch (reason) { alert = `The models could not be read: ${modelProblem(reason)}. What you typed is still here.`; }
    finally { reloading = false; }
  }
  function requestClose() { if (!saving) { if (dirty) leaveOpen = true; else onclose(); } }
  function beforeUnload(event: BeforeUnloadEvent) { if (dirty) event.preventDefault(); }
  onMount(() => guardLeave({ blocks: () => dirty, ask: () => { leaveOpen = true; } }));
</script>

<svelte:window on:beforeunload={beforeUnload} />
<Drawer open framed bind:node={sheet} label={isNew ? 'Add model' : `Edit ${baseline.name}`} {requestClose} {onclose}>
  <header slot="header" class="flex min-h-14 flex-none items-center gap-2 border-b border-line px-4"><div class="min-w-0 flex-1"><h2 class="heading truncate">{isNew ? 'Add model' : `Edit ${baseline.name}`}</h2><p class="truncate text-xs text-faint">{#if model}<span class="font-mono">{model.id}</span>{' · '}{/if}{kind?.label}</p></div><IconButton label="Close model editor" icon="x" onclick={requestClose} /></header>
    <fieldset class="min-w-0" disabled={saving}>
      {#if conflict}<Notice class="mb-4"><p class="font-semibold text-fg">The models changed elsewhere.</p><p class="mt-1 text-muted">What you typed is still here and nothing was saved.</p><Button slot="actions" label={reloading ? 'Reading…' : 'Reload and keep my changes'} disabled={reloading} onclick={rebase} /></Notice>{/if}
      {#if alert}<Notice class="mb-4 break-words">{alert}</Notice>{/if}
      {#if note}<p class="mb-4 rounded-panel border border-line bg-ink-800 p-3 text-muted" role="status">{note}</p>{/if}
      <div class="grid min-w-0 gap-4 tab:grid-cols-2">
        <div class="min-w-0"><label class="label" for="model-name">Name</label><input id="model-name" class="input mt-1" value={draft.name} disabled={!!locks.name} aria-invalid={!!fieldErrors.name} aria-describedby={fieldErrors.name || locks.name ? 'model-name-help' : undefined} data-problem={!!fieldErrors.name} on:input={(event) => setName(event.currentTarget.value)}>{#if fieldErrors.name || locks.name}<p id="model-name-help" class="help mt-1">{#if fieldErrors.name}<span class="text-bad">{fieldErrors.name}</span>{:else}Set by <span class="font-mono">{locks.name}</span>{/if}</p>{/if}</div>
        {#if isNew}<div class="min-w-0"><label class="label" for="model-id">ID</label><input id="model-id" class="input mt-1 font-mono" value={draft.id} aria-invalid={!!fieldErrors.id} aria-describedby="model-id-help" data-problem={!!fieldErrors.id} on:input={(event) => { idTyped = true; change({ ...draft, id: event.currentTarget.value }, 'id'); }}><p id="model-id-help" class="help mt-1">{#if fieldErrors.id}<span class="block text-bad">{fieldErrors.id}</span>{/if}It cannot be changed later.</p></div>{/if}
        {#if isNew && list.kinds.length > 1}<div class="min-w-0 tab:col-span-2"><label class="label" for="model-kind">Kind</label><select id="model-kind" class="input mt-1" value={draft.kind} on:change={(event) => setKind(event.currentTarget.value)}>{#each list.kinds as option}<option value={option.name}>{option.label}</option>{/each}</select></div>{/if}
        {#each connectionFields as field (`${kind.name}/${field.key}`)}<FieldInput {field} value={(draft.fields[field.key] ?? '') as string | number} secretMask={MODEL_SECRET_MASK} saved={baseline.fields[field.key] === MODEL_SECRET_MASK} cleared={!!cleared[field.key]} variable={locks[field.key] ?? ''} error={fieldErrors[field.key] ?? ''} onchange={(value, clear) => setField(field.key, value, clear)} />{/each}
      </div>
      <section class="mt-7 border-t border-line pt-5" aria-labelledby="model-test-title"><h3 id="model-test-title" class="subheading">Test connection</h3><p class="mt-1 text-xs text-muted">A new or changed connection must pass before you can save it.</p><div class="mt-3"><button type="button" class="btn" aria-disabled={testing} on:click={runTest}>{testing ? 'Testing…' : 'Test connection'}</button></div>{#if testError}<Notice class="mt-3">{testError}</Notice>{/if}{#if result}<ConnectionTestResult {result} />{/if}</section>
      <section class="mt-7 border-t border-line pt-5" aria-labelledby="model-use-title"><h3 id="model-use-title" class="subheading">Used for</h3><div class="mt-3 space-y-3">{#each list.uses as use}{@const variable = useVariable(use.name)}{@const useID = `model-use-${use.name}`}<div class="choice relative"><input id={useID} class="relative z-10" type="checkbox" checked={draft.uses.includes(use.name)} disabled={!!variable} aria-describedby={variable ? `${useID}-help` : undefined} on:change={(event) => setUse(use.name, event.currentTarget.checked)}><span><label class="cursor-pointer after:absolute after:inset-0" for={useID}>{use.label}</label>{#if variable}<span id={`${useID}-help`} class="block text-xs text-faint">Set by <span class="font-mono">{variable}</span></span>{/if}</span></div>{/each}</div>{#if moveNote}<p class="mt-3 rounded-panel border border-warn/40 bg-warn/10 p-3 text-warn">{moveNote}</p>{/if}</section>
      <details class="mt-7 border-t border-line pt-5"><summary class="cursor-pointer font-semibold text-muted hover:text-fg">Limits</summary><div class="mt-4 grid min-w-0 gap-4 tab:grid-cols-2">{#each limitFields as field (`${kind.name}/${field.key}`)}<FieldInput {field} value={(draft.fields[field.key] ?? '') as string | number} variable={locks[field.key] ?? ''} error={fieldErrors[field.key] ?? ''} onchange={(value) => setField(field.key, value)} />{/each}</div></details>
      {#if advancedFields.length}<details class="mt-7 border-t border-line pt-5" bind:open={advancedOpen} data-advanced><summary class="cursor-pointer font-semibold text-muted hover:text-fg">{advancedSummary(draft.fields.extra_headers, draft.fields.extra_body)}</summary><div class="mt-4 grid min-w-0 gap-4 tab:grid-cols-2">{#each advancedFields as field (`${kind.name}/${field.key}`)}{#if field.type === 'headers'}<ModelExtraHeaders {field} value={draft.fields[field.key]} variable={locks[field.key] ?? ''} error={fieldErrors[field.key] ?? ''} onchange={(rows) => setField(field.key, rows)} />{:else}<ModelExtraBody {field} value={draft.fields[field.key]} variable={locks[field.key] ?? ''} error={fieldErrors[field.key] ?? ''} onchange={(text) => setField(field.key, text)} />{/if}{/each}</div></details>{/if}
      {#if shown}<div class="mt-7 flex flex-wrap items-center gap-2"><button type="button" class="btn-quiet -ml-2.5 text-bad" disabled={!!deleteVariable} on:click={() => removing = true}>Remove this model…</button>{#if deleteVariable}<span class="text-xs text-faint">Set by <span class="break-all font-mono">{deleteVariable}</span></span>{/if}</div>{/if}
    </fieldset>
  <footer slot="footer" class="flex flex-none items-center gap-2 border-t border-line px-4 pb-[max(12px,env(safe-area-inset-bottom))] pt-3"><span class="min-w-0 flex-1 text-xs text-muted">{footer}</span><button type="button" class="btn-quiet" disabled={saving} on:click={requestClose}>{isNew ? 'Cancel' : 'Close'}</button><button type="button" class="btn-primary" disabled={!canSave} on:click={save}>{saving ? 'Saving…' : isNew ? 'Add model' : 'Save'}</button></footer>
</Drawer>

{#if leaveOpen}<Dialog title="Discard what you typed?" onclose={() => leaveOpen = false}><p class="mt-2 text-muted">Your changes to this model have not been saved.</p><svelte:fragment slot="actions"><button type="button" class="btn" data-autofocus on:click={() => leaveOpen = false}>Keep editing</button><button type="button" class="btn-danger" on:click={onclose}>Discard</button></svelte:fragment></Dialog>{/if}
{#if shown && removing}<RemoveModel {list} model={shown} onclose={() => removing = false} {onreload} onremoved={(result, note) => onremoved(result, shown, note)} />{/if}
