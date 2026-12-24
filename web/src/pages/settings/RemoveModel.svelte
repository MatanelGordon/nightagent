<script lang="ts">
  import { ModelClientError, removeModel, type Model, type ModelList, type ModelMutation } from '../../lib/models';
  import Dialog from '../../lib/ui/Dialog.svelte';
  import { modelChangeNote, modelProblem } from './model-utils';

  export let list: ModelList;
  export let model: Model;
  export let onclose: () => void;
  export let onreload: () => Promise<ModelList>;
  export let onremoved: (result: ModelMutation | null, note: string) => void | Promise<void>;

  let busy = false;
  let error = '';
  let etag = list.etag;

  async function reread() {
    try {
      const before = model;
      const latest = await onreload();
      const live = latest.items.find((item) => item.id === before.id);
      etag = latest.etag;
      if (!live) { await onremoved(null, `${before.name} was already removed.`); return; }
      model = live;
      error = `Not removed: the models changed elsewhere. ${modelChangeNote(before, live, latest)} Look again, then confirm.`;
    } catch (reason) { error = `Not removed: the models changed elsewhere, and they could not be read again: ${modelProblem(reason)}.`; }
  }

  async function remove() {
    if (busy) return;
    busy = true; error = '';
    try { await onremoved(await removeModel(model.id, etag), `${model.name} was removed.`); }
    catch (reason) {
      const code = reason instanceof ModelClientError ? reason.code : '';
      if (code === 'revision_changed' || code === 'precondition_required' || code === 'not_found') await reread();
      else error = `Not removed: ${modelProblem(reason)}.`;
    }
    finally { busy = false; }
  }
</script>

<Dialog title={`Remove ${model.name}?`} onclose={() => !busy && onclose()}>
  <p class="mt-2 text-muted">NightAgent forgets this connection and its saved secret. Nothing is deleted from the model server.</p>
  {#if model.uses.length}<p class="mt-3 text-warn">{model.uses.length === 2 ? 'Reports stop and Ask turns off' : model.uses[0] === 'report' ? 'Reports stop' : 'Ask turns off'} until another model has {model.uses.length === 2 ? 'these uses' : 'this use'}.</p>{/if}
  {#if error}<p class="mt-3 rounded-panel border border-bad/40 bg-bad/10 p-3 text-bad" role="alert">{error}</p>{/if}
  <svelte:fragment slot="actions"><button type="button" class="btn" data-autofocus disabled={busy} on:click={onclose}>Keep the model</button><button type="button" class="btn-primary" disabled={busy} on:click={remove}>{busy ? 'Removing…' : 'Remove model'}</button></svelte:fragment>
</Dialog>
