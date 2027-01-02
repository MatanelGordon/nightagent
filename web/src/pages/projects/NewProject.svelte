<script lang="ts">
  import { onMount, tick } from 'svelte';
  import Button from '../../lib/ui/Button.svelte';
  import Dialog from '../../lib/ui/Dialog.svelte';
  import Drawer from '../../lib/ui/Drawer.svelte';
  import Icon from '../../lib/ui/Icon.svelte';
  import IconButton from '../../lib/ui/IconButton.svelte';
  import Notice from '../../lib/ui/Notice.svelte';
  import FolderPicker from '../settings/folders/FolderPicker.svelte';
  import { guardLeave } from '../../lib/ui/leave-guard';
  import { createProject, ProjectError, type CreatedProject } from './api';
  import { idFromName, idWords, problemsOf, sentence, type Problems } from './project-form';
  import ProjectField from './ProjectField.svelte';

  // onadded gets the answer of the service. The sheet stays open, and busy, until it is done.
  export let onadded: (created: CreatedProject) => void | Promise<void>;

  // The fields in the order they stand in the sheet, and the id of the input of each.
  const order: Array<keyof Problems> = ['path', 'name', 'id', 'description'];
  const inputs: Record<keyof Problems, string> = { path: 'project-path', name: 'project-name', id: 'project-id', description: 'project-description' };

  let shown = false;
  let path = '';
  let name = '';
  let id = '';
  let description = '';
  // The ID follows the name until it is typed in.
  let idTyped = false;
  let problems: Problems = {};
  let alert = '';
  let saving = false;
  let picking = false;
  let leaveOpen = false;
  let pendingNavigation: (() => void) | null = null;
  let sheet: HTMLElement | null = null;
  let content: HTMLElement | null = null;

  $: dirty = !!(path || name || description || idTyped);

  function open() {
    path = ''; name = ''; id = ''; description = '';
    idTyped = false; problems = {}; alert = '';
    shown = true;
  }
  function edit(key: keyof Problems, value: string) {
    alert = '';
    problems = { ...problems, [key]: '' };
    if (key === 'path') path = value;
    else if (key === 'name') { name = value; if (!idTyped) setId(idFromName(value)); }
    else if (key === 'description') description = value;
  }
  function choose(picked: string) {
    picking = false;
    edit('path', picked);
    sheet?.querySelector<HTMLElement>(`#${inputs.path}`)?.focus();
  }
  function setId(value: string) {
    id = value;
    // A name that starts with a digit gives an ID that is refused; the field says so at once.
    problems = { ...problems, id: /^[0-9]/.test(value) ? idWords : '' };
  }
  function typeId(value: string) {
    idTyped = value !== '';
    setId(value);
  }

  async function show(found: Problems) {
    problems = found;
    await tick();
    const first = order.find((key) => found[key]);
    if (first) sheet?.querySelector<HTMLElement>(`#${inputs[first]}`)?.focus();
  }
  // What the service says about one property stands under its field, in our words where we have them.
  function refusedFields(reason: ProjectError): Problems {
    const fields: Record<string, string> = { ...reason.fields };
    if (fields.from && !fields.path) fields.path = fields.from;
    const found: Problems = {};
    for (const key of order) if (fields[key]) found[key] = fields[key];
    if (reason.code === 'id_exists') found.id = 'This ID is or was in use. Old runs still name it.';
    if (reason.code === 'folder_taken') found.path = 'Another project already has this folder.';
    return found;
  }
  async function refused(reason: unknown) {
    const found = reason instanceof ProjectError ? refusedFields(reason) : {};
    if (Object.keys(found).length) { await show(found); return; }
    alert = `Not created: ${sentence(reason instanceof Error ? reason.message : String(reason))}`;
    if (content) content.scrollTop = 0;
  }

  async function create() {
    if (saving) return;
    alert = '';
    const found = problemsOf({ name, id, path });
    if (Object.keys(found).length) { await show(found); return; }
    saving = true;
    try {
      const text = description.trim();
      const created = await createProject({ name: name.trim(), id, from: { kind: 'folder', path: path.trim() }, ...(text ? { description: text } : {}) });
      await onadded(created);
      shown = false;
    } catch (reason) {
      // The fields must be enabled again before the focus can go to one of them.
      saving = false;
      await refused(reason);
    } finally { saving = false; }
  }
  function enter(event: KeyboardEvent) {
    if (event.key === 'Enter' && event.target instanceof HTMLInputElement) { event.preventDefault(); void create(); }
  }

  // While the project is being made nothing closes the sheet: its answer is still to be shown.
  function requestClose() {
    if (saving) return;
    pendingNavigation = null;
    if (dirty) leaveOpen = true; else shown = false;
  }
  function beforeUnload(event: BeforeUnloadEvent) { if (dirty && shown) event.preventDefault(); }
  function navigate(event: MouseEvent) {
    if (!shown || !dirty) return;
    const target = (event.target as Element | null)?.closest<HTMLElement>('a[href^="#"], button[role="tab"]');
    if (!target || sheet?.contains(target)) return;
    event.preventDefault(); event.stopPropagation();
    askToLeave(() => target.click());
  }
  function askToLeave(go: () => void) {
    if (saving) return;
    pendingNavigation = go;
    leaveOpen = true;
  }
  function discard() {
    const go = pendingNavigation;
    leaveOpen = false;
    shown = false;
    if (go) queueMicrotask(go);
  }
  onMount(() => guardLeave({ blocks: () => shown && dirty, ask: askToLeave }));
</script>

<svelte:window on:beforeunload={beforeUnload} on:click|capture={navigate} />
<button type="button" class="btn" data-new-project on:click={open}><Icon name="plus" />New project</button>

{#if shown}
  <Drawer open framed bind:node={sheet} bind:body={content} label="New project" {requestClose} onclose={() => shown = false}>
    <header slot="header" class="flex min-h-14 flex-none items-center gap-2 border-b border-line px-4">
      <h2 class="heading min-w-0 flex-1 truncate">New project</h2>
      <IconButton label="Close new project" icon="x" onclick={requestClose} />
    </header>
    <div role="presentation" on:keydown={enter}><fieldset class="min-w-0 space-y-4" disabled={saving}>
      {#if alert}<Notice class="break-words">{alert}</Notice>{/if}
      <div><p class="label">The folder</p><p class="mt-1">An existing folder</p><p class="help">Any folder. NightAgent never deletes it.</p></div>
      <ProjectField id={inputs.path} label="Folder" mono placeholder="/srv/work/shop" help="The full path. It must exist." value={path} error={problems.path ?? ''} onchange={(value) => edit('path', value)}><button type="button" class="btn shrink-0" on:click={() => picking = true}>Choose…</button></ProjectField>
      <ProjectField id={inputs.name} label="Name" placeholder="Web shop" value={name} error={problems.name ?? ''} onchange={(value) => edit('name', value)} />
      <ProjectField id={inputs.id} label="ID" mono placeholder="web-shop" help="Prompts use this. It cannot change." value={id} error={problems.id ?? ''} onchange={typeId} />
      <ProjectField id={inputs.description} label="Description" optional multiline placeholder="What is this, who uses it, and what must never happen?" help="It is not added to prompts." value={description} error={problems.description ?? ''} onchange={(value) => edit('description', value)} />
    </fieldset></div>
    <footer slot="footer" class="flex flex-none items-center justify-end gap-2 border-t border-line px-4 pb-[max(12px,env(safe-area-inset-bottom))] pt-3">
      <button type="button" class="btn-quiet" disabled={saving} on:click={requestClose}>Cancel</button>
      <button type="button" class="btn-primary" disabled={saving} on:click={create}>{saving ? 'Creating…' : 'Create project'}</button>
    </footer>
  </Drawer>
{/if}

{#if picking}<FolderPicker name="project" path={path.trim().startsWith('/') ? path.trim() : ''} onuse={choose} onclose={() => picking = false} />{/if}
{#if leaveOpen}<Dialog title="Discard what you typed?" onclose={() => leaveOpen = false}><p class="mt-2 text-muted">The new project has not been created.</p><svelte:fragment slot="actions"><button type="button" class="btn" data-autofocus on:click={() => leaveOpen = false}>Keep editing</button><button type="button" class="btn-danger" on:click={discard}>Discard</button></svelte:fragment></Dialog>{/if}
