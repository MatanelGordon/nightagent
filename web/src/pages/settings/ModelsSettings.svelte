<script lang="ts">
  import { onMount, tick } from 'svelte';
  import { getModels, ModelClientError, updateModel, type Model, type ModelDraft, type ModelList, type ModelMutation } from '../../lib/models';
  import { actionErrorDetail, notify, resolve, resolveLoadsOnDestroy } from '../../lib/notices';
  import type { ModelsView } from '../../lib/router';
  import Button from '../../lib/ui/Button.svelte';
  import Empty from '../../lib/ui/Empty.svelte';
  import Icon from '../../lib/ui/Icon.svelte';
  import Tabs from '../../lib/ui/Tabs.svelte';
  import ModelSheet from './ModelSheet.svelte';
  import type { UseChange } from './model-canvas';
  import { missingUse, modelDraft, modelHost, modelProblem, movedSentence, submittedModel, usedFor } from './model-utils';

  export let onready: () => void = () => undefined;
  export let view: ModelsView = 'list';
  export let onview: (view: ModelsView) => void = () => undefined;
  const pageActive = resolveLoadsOnDestroy();
  let list: ModelList | null = null;
  let loading = true;
  let error = '';
  let sheet: { model: Model | null } | null = null;
  let pending: UseChange | null = null;
  let ModelCanvas: typeof import('./ModelCanvas.svelte').default | null = null;
  let canvasError = '';
  let root: HTMLElement;

  async function load() {
    loading = true; error = '';
    try { const next = await getModels(); if (pageActive()) list = next; }
    catch (reason) { if (pageActive()) error = modelProblem(reason); }
    finally { if (pageActive()) loading = false; }
  }
  async function reload(): Promise<ModelList> {
    const latest = await getModels();
    if (pageActive()) list = latest;
    return latest;
  }
  function open(model: Model | null) { sheet = { model }; }
  async function loadCanvas() {
    if (ModelCanvas) return;
    canvasError = '';
    try { ModelCanvas = (await import('./ModelCanvas.svelte')).default; }
    catch { canvasError = 'The model canvas could not load. Try again.'; }
  }
  function chooseView(next: string) {
    const chosen: ModelsView = next === 'canvas' ? 'canvas' : 'list';
    if (chosen === 'canvas') void loadCanvas();
    onview(chosen);
  }
  async function close() {
    sheet = null;
    await tick();
    if (document.activeElement === document.body) root.querySelector<HTMLElement>('[data-add-model]')?.focus();
  }
  function applySaved(result: ModelMutation, text: string) {
    if (!list) return;
    list = { ...list, etag: result.etag, items: result.items };
    notify({ tone: 'success', text });
  }
  async function saved(result: ModelMutation, draft: ModelDraft, before: ModelList) {
    const action = before.items.some((item) => item.id === draft.id) ? 'saved' : 'added';
    const moved = movedSentence(result.moved, before);
    applySaved(result, `${draft.name} was ${action}.${moved ? ` ${moved}` : ''}`);
    await close();
  }
  async function removed(result: ModelMutation | null, model: Model, note: string) {
    if (!list) return;
    if (result) applySaved(result, note); else notify({ tone: 'success', text: note });
    await close();
  }
  async function saveUses(change: UseChange) {
    if (!list || pending) return;
    const before = list;
    pending = change;
    try {
      const draft = submittedModel({ ...modelDraft(change.model), uses: change.uses }, before);
      const result = await updateModel(draft, before.etag);
      if (!pageActive()) return;
      resolve('action:model-canvas');
      const moved = movedSentence(result.moved, before);
      const text = change.uses.includes(change.use.name)
        ? `${change.use.label} now goes to ${change.model.name}.${moved ? ` ${moved}` : ''}`
        : missingUse(change.use).warning;
      applySaved(result, text);
    } catch (reason) {
      if (reason instanceof ModelClientError && reason.code === 'revision_changed') {
        await load();
        notify({ tone: 'error', text: 'The models were changed elsewhere. Draw the connection again.', key: 'action:model-canvas' });
      } else notify({ tone: 'error', text: 'The model connection was not saved. Draw it again.', detail: actionErrorDetail(reason), key: 'action:model-canvas' });
    } finally { if (pageActive()) pending = null; }
  }
  function locked(variable: string) { notify({ tone: 'info', text: `Set by ${variable}.`, key: 'action:model-canvas-lock' }); }
  onMount(() => {
    if (view === 'canvas') void loadCanvas();
    void load().then(tick).then(() => { if (pageActive()) onready(); });
  });
  $: items = list?.items ?? [];
  $: missing = (list?.uses ?? []).filter((use) => !items.some((item) => item.uses.includes(use.name)));
</script>

<div bind:this={root} class="min-w-0">
  <div class="mt-4"><Tabs label="LLM model view" tabs={[{ value: 'list', label: 'List' }, { value: 'canvas', label: 'Canvas' }]} value={view} onchange={chooseView} /></div>
  {#if loading}<p class="py-12 text-center text-muted" role="status">Loading models…</p>
  {:else if error}<div class="mt-5 rounded-panel border border-bad/40 bg-bad/10 p-4" role="alert"><p class="font-semibold">The models could not be read.</p><p class="mt-1 break-words text-muted">{error}. Nothing was changed.</p><div class="mt-3"><Button label="Try again" onclick={load} /></div></div>
  {:else if list}
    <div class="mt-5 flex justify-end"><button type="button" class="btn-primary" data-add-model on:click={() => open(null)}><Icon name="plus" />Add model</button></div>
    {#if view === 'list'}{#each missing as use}<p class="mt-3 rounded-panel border border-warn/40 bg-warn/10 p-3 text-warn">{missingUse(use).warning}</p>{/each}{/if}
    {#if items.length === 0}<Empty title="No LLM models" description="Add an OpenAI-compatible endpoint, then choose what NightAgent uses it for." />
    {:else if view === 'canvas'}
      <div class="mt-5">{#if canvasError}<p class="rounded-panel border border-bad/40 bg-bad/10 p-4 text-bad" role="alert">{canvasError}</p>{:else if ModelCanvas}<svelte:component this={ModelCanvas} {list} {pending} onopen={open} onchange={saveUses} onlocked={locked} />{:else}<p class="p-4 text-muted" role="status">Loading model canvas…</p>{/if}</div>
    {:else}<ul class="mt-5 divide-y divide-line overflow-hidden rounded-panel border border-line" aria-label="LLM models">{#each items as model (model.id)}
      <li class="grid min-w-0 grid-cols-[minmax(0,1fr)_auto] gap-3 bg-ink-850 p-4">
        <button type="button" class="min-w-0 text-left" aria-label={`Open ${model.name}`} on:click={() => open(model)}><span class="flex min-w-0 flex-wrap items-center gap-x-2"><span class="truncate font-semibold">{model.name}</span><span class="font-mono text-[11px] text-faint">{model.id}</span></span><span class="mt-1 block break-all text-[12px] text-muted"><span class="font-mono">{String(model.fields.model || 'No model ID')}</span>{' · '}{modelHost(model.fields.url)}</span><span class="mt-1 block text-[12px] text-faint">{usedFor(model, list)}</span></button>
        <button type="button" class="btn-quiet self-center" aria-label={`Edit ${model.name}`} on:click={() => open(model)}>Edit</button>
      </li>
    {/each}</ul>{/if}
    <p class="mt-5 break-words text-[12px] text-faint">Saved in <span class="font-mono text-muted">{list.saved_in}</span>. Keep this file on private storage because it contains model secrets.</p>
  {/if}
</div>

{#if list && sheet}<ModelSheet {list} model={sheet.model} onclose={close} onlist={(next) => list = next} onreload={reload} onsaved={saved} onremoved={removed} />{/if}
