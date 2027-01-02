<script lang="ts">
  import { onMount, tick } from 'svelte';
  import Drawer from '../../lib/ui/Drawer.svelte';
  import IconButton from '../../lib/ui/IconButton.svelte';
  import Notice from '../../lib/ui/Notice.svelte';
  import { guardLeave } from '../../lib/ui/leave-guard';
  import FolderPicker from '../settings/folders/FolderPicker.svelte';
  import { ProjectError, readProject, temporarySuggestion, TEMPORARY_DAYS, WARN_DAYS, updateProject, type Project, type SavedProject } from './api';
  import DiscardDialog from './DiscardDialog.svelte';
  import EditFields from './EditFields.svelte';
  import { changedKeys, draftOf, fieldsOf, keys, listOf, merge, problems as checks, putBody, type Draft, type Key, type Problems } from './edit-form';
  import { leaveSheet } from './leave-sheet';
  import { sentence } from './project-form';

  // onsaved gets the answer of the service and closes the sheet, which stays busy until then. onclose is told
  // whether the project was changed or removed somewhere else meanwhile, so that the page can read it again.
  export let project: Project;
  export let tag: string;
  // 'path' opens the sheet with the focus on Folder.
  export let focus: 'path' | undefined = undefined;
  export let onsaved: (saved: SavedProject) => void | Promise<void>;
  export let onclose: (elsewhere: boolean) => void;

  // stored is the project as it was read last, and base the draft of it: what "changed" is measured against.
  let stored = project;
  let etag = tag;
  let base = draftOf(stored);
  let draft: Draft = draftOf(stored);
  let problems: Problems = {};
  let alert = '';
  let note = '';
  // The fields that both sides changed since the sheet was opened.
  let both: Key[] = [];
  let elsewhere = false;
  let saving = false;
  let reading = false;
  let conflict = false;
  let readFailed = '';
  let gone = false;
  let saved = false;
  let picking = false;
  let leaveOpen = false;
  let sheet: HTMLElement | null = null;
  let content: HTMLElement | null = null;

  $: changed = changedKeys(base, draft);
  // Said until the field is put back or saved: nothing else tells that Save replaces what somebody else wrote.
  $: replaced = gone ? [] : both.filter((key) => changed.includes(key));
  $: dirty = !saved && changed.length > 0;
  $: canSave = changed.length > 0 && !saving && !reading && !conflict && !gone;

  function edit(patch: Partial<Draft>, key: Key) {
    alert = '';
    problems = { ...problems, [key]: '' };
    draft = { ...draft, ...patch };
  }
  // The settings are read when the fields need them: the first time the switch goes on, or at once for a temporary project.
  let suggestion = { days: TEMPORARY_DAYS, warn: WARN_DAYS };
  let asked = false;
  async function suggest() {
    if (asked) return;
    asked = true;
    suggestion = await temporarySuggestion();
    if (draft.temporary && draft.days === '') draft = { ...draft, days: String(suggestion.days) };
  }
  function temporary(on: boolean) {
    edit({ temporary: on, days: on && draft.days === '' && asked ? String(suggestion.days) : draft.days }, 'temporary');
    if (on) void suggest();
  }
  function pick(path: string) {
    picking = false;
    edit({ path }, 'path');
    toFolder();
  }
  function toFolder() { sheet?.querySelector<HTMLElement>('#edit-project-path')?.focus(); }

  async function show(found: Problems) {
    problems = found;
    await tick();
    sheet?.querySelector<HTMLElement>('[data-problem="true"]')?.focus();
  }
  function toTop() { if (content) content.scrollTop = 0; }

  // The answer of the service for one property stands under its field; what has no field of the sheet is an alert.
  async function refused(reason: unknown) {
    if (reason instanceof ProjectError) {
      if (reason.status === 412 || reason.status === 428) { await conflictNow(); return; }
      if (reason.status === 404) { elsewhere = gone = true; toTop(); return; }
      const found = fieldsOf(reason.fields);
      if (reason.code === 'folder_taken') found.path = 'Another project already has this folder.';
      if (Object.keys(found).length) { await show(found); return; }
    }
    const message = sentence(reason instanceof Error ? reason.message : String(reason));
    if (reason instanceof ProjectError && reason.code) alert = `Not saved: ${message}`;
    else {
      // No answer of NightAgent itself: the change can be stored all the same, so the page is to read it again.
      elsewhere = true;
      alert = `NightAgent did not answer, so the change may or may not be saved: ${message}`;
    }
    toTop();
  }
  async function conflictNow() {
    elsewhere = conflict = true; readFailed = '';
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
    const { draft: next, theirs, both: clashes } = merge(base, draft, now);
    both = keys.filter((key) => both.includes(key) || clashes.includes(key));
    stored = latest; etag = latestTag; base = now; draft = next;
    conflict = false; readFailed = ''; problems = {};
    note = `Read again. ${theirs.length ? `Changed somewhere else: ${listOf(theirs)}.` : 'Nothing else was changed.'} What you typed is kept.`;
  }
  // The focus goes to the sheet when its button goes, but not away from what the person has gone on to meanwhile.
  async function leaveButton() {
    if (leaveOpen || picking || !(document.activeElement === document.body || document.activeElement?.matches('[data-read-again]'))) return;
    await tick();
    sheet?.focus();
  }
  async function readAgain() {
    if (reading) return;
    reading = true; alert = ''; readFailed = '';
    try {
      const latest = await readProject(stored.id);
      if (latest.project.state === 'removed') { gone = true; conflict = false; } else gotAnswer(latest.project, latest.tag);
      await leaveButton();
    } catch (reason) {
      if (reason instanceof ProjectError && reason.status === 404) { gone = true; conflict = false; await leaveButton(); return; }
      readFailed = `The project could not be read again: ${sentence(reason instanceof Error ? reason.message : String(reason))} What you typed is still here.`;
    } finally { reading = false; }
  }

  function enter(event: KeyboardEvent) {
    // Enter that ends the writing of a Japanese or Chinese word is not meant for the sheet.
    const target = event.target;
    if (event.key === 'Enter' && !event.isComposing && target instanceof HTMLInputElement && target.type === 'text') { event.preventDefault(); void save(); }
  }

  // While the change is being saved nothing closes the sheet: its answer is still to be shown.
  const leave = leaveSheet({ dirty: () => dirty, busy: () => saving, sheet: () => sheet, close: () => onclose(elsewhere), question: (open) => leaveOpen = open });
  onMount(() => {
    if (focus === 'path') toFolder();
    if (stored.temporary) void suggest();
    return guardLeave({ blocks: () => dirty, ask: leave.ask });
  });
</script>

<svelte:window on:beforeunload={leave.beforeUnload} on:click|capture={leave.navigate} />
<Drawer open framed bind:node={sheet} bind:body={content} label="Edit project" requestClose={leave.requestClose}>
  <header slot="header" class="flex min-h-14 flex-none items-center gap-2 border-b border-line px-4">
    <h2 class="heading min-w-0 flex-1 truncate">Edit {stored.name}</h2>
    <IconButton label="Close edit project" icon="x" onclick={leave.requestClose} />
  </header>
  <div role="presentation" on:keydown={enter}><fieldset class="min-w-0 space-y-4" disabled={saving}>
    {#if conflict}<Notice><p class="font-semibold text-fg">This project was changed somewhere else.</p><p class="mt-1 text-muted">Read it again. What you typed stays here.</p>{#if readFailed}<p class="mt-1 break-words">{readFailed}</p>{/if}<button slot="actions" type="button" class="btn" data-read-again aria-disabled={reading} on:click={readAgain}>{reading ? 'Reading…' : 'Read again'}</button></Notice>{/if}
    {#if gone}<Notice>This project was removed somewhere else, so nothing can be saved. What you typed is still here to copy.</Notice>{/if}
    {#if alert}<Notice class="break-words">{alert}</Notice>{/if}
    {#if note || replaced.length}<p class="rounded-panel border border-line bg-ink-800 p-3 text-muted" role="status">{note}{#if replaced.length}{` You both changed ${listOf(replaced)}: Save replaces that with yours.`}{/if}</p>{/if}
    <EditFields project={stored} {draft} {problems} onchange={edit} onpick={() => picking = true} warn={suggestion.warn} ontemporary={temporary} />
  </fieldset></div>
  <footer slot="footer" class="flex flex-none items-center justify-end gap-2 border-t border-line px-4 pb-[max(12px,env(safe-area-inset-bottom))] pt-3">
    <button type="button" class="btn-quiet" disabled={saving} on:click={leave.requestClose}>Cancel</button>
    <button type="button" class="btn-primary" disabled={!canSave} on:click={save}>{saving ? 'Saving…' : 'Save'}</button>
  </footer>
</Drawer>
{#if picking}<FolderPicker name="project" path={draft.path.trim().startsWith('/') ? draft.path.trim() : ''} onuse={pick} onclose={() => picking = false} />{/if}
{#if leaveOpen}<DiscardDialog text="Your changes have not been saved." onkeep={() => leaveOpen = false} ondiscard={leave.discard} />{/if}
