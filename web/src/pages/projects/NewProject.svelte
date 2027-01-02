<script lang="ts">
  import { onMount, tick } from 'svelte';
  import Button from '../../lib/ui/Button.svelte';
  import DiscardDialog from './DiscardDialog.svelte';
  import { leaveSheet } from './leave-sheet';
  import Drawer from '../../lib/ui/Drawer.svelte';
  import IconButton from '../../lib/ui/IconButton.svelte';
  import Notice from '../../lib/ui/Notice.svelte';
  import FolderPicker from '../settings/folders/FolderPicker.svelte';
  import { guardLeave } from '../../lib/ui/leave-guard';
  import { createProject, ProjectError, temporarySuggestion, TEMPORARY_DAYS, WARN_DAYS, type CreatedProject } from './api';
  import { idFromName, idIsValid, idWords, problemsOf, sentence, type FolderKind, type Problems } from './project-form';
  import ProjectField from './ProjectField.svelte';
  import TemporaryFields from './TemporaryFields.svelte';

  // onadded gets the answer of the service and closes the sheet, which stays busy until then.
  export let onadded: (created: CreatedProject) => void | Promise<void>;
  export let onclose: () => void;
  // The service made the project as failed: it is in the list as not made. The sheet has nothing more to say.
  export let onfailed: (name: string, message: string, id: string) => void | Promise<void> = () => undefined;
  // The projects folder of the list. It is empty where NightAgent cannot make a folder.
  export let managedRoot = '';

  // The fields in the order they stand in the sheet, and the id of the input of each.
  const order: Array<keyof Problems> = ['from', 'path', 'name', 'id', 'description', 'temporary'];
  const inputs: Record<keyof Problems, string> = { from: 'project-from-empty', path: 'project-path', name: 'project-name', id: 'project-id', description: 'project-description', temporary: 'project-temporary' };

  let kind: FolderKind = 'folder';
  let path = '';
  let name = '';
  let id = '';
  let description = '';
  // The ID follows the name until it is typed in.
  let idTyped = false;
  // Only a new empty folder can be temporary. The days start as the settings say, until they are typed in.
  let temporary = false;
  let daysTyped: string | null = null;
  let suggestion = { days: TEMPORARY_DAYS, warn: WARN_DAYS };
  let asked = false;
  let problems: Problems = {};
  let alert = '';
  let saving = false;
  let picking = false;
  let leaveOpen = false;
  let sheet: HTMLElement | null = null;
  let content: HTMLElement | null = null;

  $: dirty = !!(path || name || description || idTyped || temporary || kind !== 'folder');
  $: days = daysTyped ?? String(suggestion.days);
  $: made = kind === 'empty' && idIsValid(id) ? `${managedRoot.replace(/\/+$/, '')}/${id}/work` : '';

  function pickKind(next: FolderKind) {
    alert = '';
    problems = { ...problems, from: '', path: '' };
    kind = next;
  }

  async function toggle(on: boolean) {
    alert = '';
    problems = { ...problems, temporary: '' };
    temporary = on;
    if (!on || asked) return;
    asked = true;
    suggestion = await temporarySuggestion();
  }
  function typeDays(value: string) {
    alert = '';
    problems = { ...problems, temporary: '' };
    daysTyped = value;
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
    if (first) sheet?.querySelector<HTMLElement>(first === 'temporary' && temporary ? `#${inputs.temporary}-days` : `#${inputs[first]}`)?.focus();
  }
  // What the service says about one property stands under its field, in our words where we have them.
  function refusedFields(reason: ProjectError): Problems {
    const fields: Record<string, string> = { ...reason.fields };
    if (fields.from && kind === 'folder') { fields.path ||= fields.from; delete fields.from; }
    fields.temporary ||= fields['temporary.days'];
    const found: Problems = {};
    for (const key of order) if (fields[key]) found[key] = fields[key];
    if (reason.code === 'id_exists') found.id = 'This ID is or was in use. Old runs still name it.';
    if (reason.code === 'folder_taken' && !fields.id) found.path = 'Another project already has this folder.';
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
    const found = problemsOf({ name, id, path, kind, temporary: { on: temporary, days } });
    if (Object.keys(found).length) { await show(found); return; }
    saving = true; problems = {};
    try {
      const text = description.trim();
      const created = await createProject({ name: name.trim(), id, from: kind === 'empty' ? { kind: 'empty' } : { kind: 'folder', path: path.trim() }, ...(text ? { description: text } : {}), ...(kind === 'empty' && temporary ? { temporary: { days: Number(days.trim()) } } : {}) });
      await onadded(created);
    } catch (reason) {
      // A project that was not made is handled by the list while the sheet stays busy, as for a project that was made.
      if (reason instanceof ProjectError && reason.code === 'create_failed') { await onfailed(name.trim(), reason.message, id); return; }
      // The fields must be enabled again before the focus can go to one of them.
      saving = false;
      await refused(reason);
    } finally { saving = false; }
  }
  function enter(event: KeyboardEvent) {
    // Enter that ends the writing of a Japanese or Chinese word is not meant for the sheet.
    if (event.key === 'Enter' && !event.isComposing && event.target instanceof HTMLInputElement) { event.preventDefault(); void create(); }
  }

  // While the project is being made nothing closes the sheet: its answer is still to be shown.
  const leave = leaveSheet({ dirty: () => dirty, busy: () => saving, sheet: () => sheet, close: () => onclose(), question: (open) => leaveOpen = open });
  const requestClose = leave.requestClose;
  onMount(() => guardLeave({ blocks: () => dirty, ask: leave.ask }));
</script>

<svelte:window on:beforeunload={leave.beforeUnload} on:click|capture={leave.navigate} />
<Drawer open framed bind:node={sheet} bind:body={content} label="New project" {requestClose} {onclose}>
  <header slot="header" class="flex min-h-14 flex-none items-center gap-2 border-b border-line px-4">
    <h2 class="heading min-w-0 flex-1 truncate">New project</h2>
    <IconButton label="Close new project" icon="x" onclick={requestClose} />
  </header>
  <div role="presentation" on:keydown={enter}><fieldset class="min-w-0 space-y-4" disabled={saving}>
    {#if alert}<Notice class="break-words">{alert}</Notice>{/if}
    <fieldset class="min-w-0"><legend class="label">The folder</legend>
      <label class="choice mt-2"><input type="radio" name="project-from" id="project-from-folder" checked={kind === 'folder'} on:change={() => pickKind('folder')}><span>An existing folder <span class="block text-xs text-muted">Any folder. NightAgent never deletes it.</span></span></label>
      <label class="choice mt-2"><input type="radio" name="project-from" id={inputs.from} checked={kind === 'empty'} disabled={!managedRoot} data-problem={!!problems.from} on:change={() => pickKind('empty')}><span>A new empty folder <span class="block text-xs text-muted">{#if managedRoot}Made in <span class="font-mono break-all">{managedRoot}</span>.{:else}Not possible here: prompts run on another machine through nightagent-ssh.{/if}</span></span></label>
      {#if kind === 'empty' && problems.from}<p class="mt-1 text-xs text-bad" role="alert">{problems.from}</p>{/if}
    </fieldset>
    {#if kind === 'folder'}<ProjectField id={inputs.path} label="Folder" mono placeholder="/srv/work/shop" help="The full path. It must exist." value={path} error={problems.path ?? ''} onchange={(value) => edit('path', value)}><button type="button" class="btn shrink-0" on:click={() => picking = true}>Choose…</button></ProjectField>{/if}
    <ProjectField id={inputs.name} label="Name" placeholder="Web shop" value={name} error={problems.name ?? ''} onchange={(value) => edit('name', value)} />
    <ProjectField id={inputs.id} label="ID" mono placeholder="web-shop" help={kind === 'empty' ? 'Prompts use this. It cannot change. It is also the name of the folder.' : 'Prompts use this. It cannot change.'} value={id} error={problems.id ?? ''} onchange={typeId} />
    {#if made}<div><p class="label">The folder that will be made</p><p class="mt-1 break-all font-mono">{made}</p></div>{/if}
    <ProjectField id={inputs.description} label="Description, optional" multiline placeholder="What is this, who uses it, and what must never happen?" help="It is not added to prompts." value={description} error={problems.description ?? ''} onchange={(value) => edit('description', value)} />
    {#if kind === 'empty'}<TemporaryFields id={inputs.temporary} on={temporary} {days} warn={suggestion.warn} error={problems.temporary ?? ''} ontoggle={toggle} ondays={typeDays} />{/if}
  </fieldset></div>
  <footer slot="footer" class="flex flex-none items-center justify-end gap-2 border-t border-line px-4 pb-[max(12px,env(safe-area-inset-bottom))] pt-3">
    <button type="button" class="btn-quiet" disabled={saving} on:click={requestClose}>Cancel</button>
    <button type="button" class="btn-primary" disabled={saving} on:click={create}>{saving ? 'Creating…' : 'Create project'}</button>
  </footer>
</Drawer>
{#if picking}<FolderPicker name="project" path={path.trim().startsWith('/') ? path.trim() : ''} onuse={choose} onclose={() => picking = false} />{/if}
{#if leaveOpen}<DiscardDialog text="The new project has not been created." onkeep={() => leaveOpen = false} ondiscard={leave.discard} />{/if}
