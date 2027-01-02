<script lang="ts">
  import { onMount, tick } from 'svelte';
  import Drawer from '../../lib/ui/Drawer.svelte';
  import IconButton from '../../lib/ui/IconButton.svelte';
  import Notice from '../../lib/ui/Notice.svelte';
  import { guardLeave } from '../../lib/ui/leave-guard';
  import FolderPicker from '../settings/folders/FolderPicker.svelte';
  import { ProjectError, readProject, updateProject, type Project, type SavedProject } from './api';
  import DiscardDialog from './DiscardDialog.svelte';
  import EditFields from './EditFields.svelte';
  import { changedKeys, draftOf, fieldsOf, keys, listOf, merge, problems as checks, putBody, type Draft, type Key, type Problems } from './edit-form';
  import { leaveSheet } from './leave-sheet';
  import { sentence } from './project-form';

  // onsaved gets the answer of the service and closes the sheet, which stays busy until then.
  export let project: Project;
  export let tag: string;
  // 'path' opens the sheet with the focus on Folder.
  export let focus: 'path' | undefined = undefined;
  export let onsaved: (saved: SavedProject) => void | Promise<void>;
  export let onclose: () => void;

  const inputs: Record<Key, string> = {
    path: 'edit-project-path', name: 'edit-project-name', description: 'edit-project-description', decisions: 'edit-project-decisions', context: 'edit-project-context',
    model: 'edit-project-model', timeout: 'edit-project-timeout', retries: 'edit-project-retries', flags: 'edit-project-flags', one: 'edit-project-one'
  };

  // stored is the project as it was read last, and base the draft of it: what "changed" is measured against.
  let stored = project;
  let etag = tag;
  let base = draftOf(stored);
  let draft: Draft = draftOf(stored);
  let problems: Problems = {};
  let alert = '';
  let note = '';
  let saving = false;
  let reading = false;
  let conflict = false;
  let readFailed = '';
  let gone = false;
  let saved = false;
  let picking = false;
  let leaveOpen = false;
  let alive = true;
  let sheet: HTMLElement | null = null;
  let content: HTMLElement | null = null;

  $: changed = changedKeys(base, draft);
  $: dirty = !saved && changed.length > 0;
  $: canSave = changed.length > 0 && !saving && !reading && !conflict && !gone;

  function edit(patch: Partial<Draft>, key: Key) {
    alert = ''; note = '';
    problems = { ...problems, [key]: '' };
    draft = { ...draft, ...patch };
  }
  function pick(path: string) {
    picking = false;
    edit({ path }, 'path');
    sheet?.querySelector<HTMLElement>(`#${inputs.path}`)?.focus();
  }

  async function show(found: Problems) {
    problems = found;
    await tick();
    const first = keys.find((key) => found[key]);
    const field = first && (sheet?.querySelector<HTMLElement>(`#${inputs[first]}`) ?? sheet?.querySelector<HTMLElement>('input[name="project-context"]'));
    field?.focus();
  }
  function toTop() { if (content) content.scrollTop = 0; }

  // The answer of the service for one property stands under its field; what has no field of the sheet is an alert.
  async function refused(reason: unknown) {
    if (reason instanceof ProjectError) {
      if (reason.status === 412 || reason.status === 428) { await conflictNow(); return; }
      if (reason.status === 404) { gone = true; toTop(); return; }
      const found = fieldsOf(reason.fields);
      if (reason.code === 'folder_taken') found.path = 'Another project already has this folder.';
      if (Object.keys(found).length) { await show(found); return; }
    }
    alert = `Not saved: ${sentence(reason instanceof Error ? reason.message : String(reason))}`;
    toTop();
  }
  async function conflictNow() {
    conflict = true; readFailed = '';
    toTop();
    await tick();
    sheet?.querySelector<HTMLElement>('[data-read-again]')?.focus();
  }

  async function save() {
    if (saving || !canSave) return;
    alert = ''; note = '';
    const found = checks(base, draft);
    if (Object.keys(found).length) { await show(found); return; }
    saving = true; problems = {};
    try {
      const answer = await updateProject(stored.id, etag, putBody(stored, base, draft));
      saved = true;
      await onsaved(answer);
    } catch (reason) {
      saving = false;
      await refused(reason);
    } finally { saving = false; }
  }

  function gotAnswer(latest: Project, latestTag: string) {
    const now = draftOf(latest);
    const { draft: next, theirs, both } = merge(base, draft, now);
    stored = latest; etag = latestTag; base = now; draft = next;
    conflict = false; readFailed = ''; problems = {};
    note = `Read again. ${theirs.length ? `Changed somewhere else: ${listOf(theirs)}.` : 'Nothing else was changed.'} What you typed is kept.${both.length ? ` You both changed ${listOf(both)}: Save replaces that with yours.` : ''}`;
  }
  async function readAgain() {
    if (reading) return;
    reading = true; alert = '';
    try {
      const latest = await readProject(stored.id);
      if (!alive) return;
      if (latest.project.state === 'removed') { gone = true; conflict = false; } else gotAnswer(latest.project, latest.tag);
      sheet?.focus();
    } catch (reason) {
      if (!alive) return;
      if (reason instanceof ProjectError && reason.status === 404) { gone = true; conflict = false; return; }
      readFailed = `The project could not be read again: ${sentence(reason instanceof Error ? reason.message : String(reason))} What you typed is still here.`;
    } finally { reading = false; }
  }

  function enter(event: KeyboardEvent) {
    // Enter that ends the writing of a Japanese or Chinese word is not meant for the sheet.
    const target = event.target;
    if (event.key === 'Enter' && !event.isComposing && target instanceof HTMLInputElement && target.type === 'text') { event.preventDefault(); void save(); }
  }

  // While the change is being saved nothing closes the sheet: its answer is still to be shown.
  const leave = leaveSheet({ dirty: () => dirty, busy: () => saving, sheet: () => sheet, close: () => onclose(), question: (open) => leaveOpen = open });
  onMount(() => {
    if (focus === 'path') sheet?.querySelector<HTMLElement>(`#${inputs.path}`)?.focus();
    const release = guardLeave({ blocks: () => dirty, ask: leave.ask });
    return () => { alive = false; release(); };
  });
</script>

<svelte:window on:beforeunload={leave.beforeUnload} on:click|capture={leave.navigate} />
<Drawer open framed bind:node={sheet} bind:body={content} label="Edit project" requestClose={leave.requestClose} {onclose}>
  <header slot="header" class="flex min-h-14 flex-none items-center gap-2 border-b border-line px-4">
    <h2 class="heading min-w-0 flex-1 truncate">Edit {stored.name}</h2>
    <IconButton label="Close edit project" icon="x" onclick={leave.requestClose} />
  </header>
  <div role="presentation" on:keydown={enter}><fieldset class="min-w-0 space-y-4" disabled={saving}>
    {#if conflict}<Notice><p class="font-semibold text-fg">This project was changed somewhere else.</p><p class="mt-1 text-muted">Read it again. What you typed stays here.</p>{#if readFailed}<p class="mt-1 break-words">{readFailed}</p>{/if}<button slot="actions" type="button" class="btn" data-read-again disabled={reading} on:click={readAgain}>{reading ? 'Reading…' : 'Read again'}</button></Notice>{/if}
    {#if gone}<Notice>This project was removed somewhere else, so nothing can be saved. What you typed is still here to copy.</Notice>{/if}
    {#if alert}<Notice class="break-words">{alert}</Notice>{/if}
    {#if note}<p class="rounded-panel border border-line bg-ink-800 p-3 text-muted" role="status">{note}</p>{/if}
    <EditFields project={stored} {draft} {problems} onchange={edit} onpick={() => picking = true} />
  </fieldset></div>
  <footer slot="footer" class="flex flex-none items-center justify-end gap-2 border-t border-line px-4 pb-[max(12px,env(safe-area-inset-bottom))] pt-3">
    <button type="button" class="btn-quiet" disabled={saving} on:click={leave.requestClose}>Cancel</button>
    <button type="button" class="btn-primary" disabled={!canSave} on:click={save}>{saving ? 'Saving…' : 'Save'}</button>
  </footer>
</Drawer>
{#if picking}<FolderPicker name="project" path={draft.path.trim().startsWith('/') ? draft.path.trim() : ''} onuse={pick} onclose={() => picking = false} />{/if}
{#if leaveOpen}<DiscardDialog text="Your changes have not been saved." onkeep={() => leaveOpen = false} ondiscard={leave.discard} />{/if}
