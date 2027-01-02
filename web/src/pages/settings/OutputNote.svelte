<script lang="ts">
  import { onMount, tick } from 'svelte';
  import Button from '../../lib/ui/Button.svelte';
  import Dialog from '../../lib/ui/Dialog.svelte';
  import Drawer from '../../lib/ui/Drawer.svelte';
  import IconButton from '../../lib/ui/IconButton.svelte';
  import Notice from '../../lib/ui/Notice.svelte';
  import { guardLeave } from '../../lib/ui/leave-guard';
  import { NOTE_LIMIT, NoteError, bytesOf, fillIn, ownFolder, getNote, problemOf, resetNote, saveNote, textProblem, type NoteAnswer, type OutputNote } from './output-note';

  // folder is harness.output_dir in the form, savedFolder the saved one. revision changes when the saved folder or
  // the saved path of the note changed, so that the note is read again.
  export let folder = '';
  export let savedFolder = '';
  export let revision = '';
  // perStep is harness.output_per_step in the form: each prompt gets a folder of its own inside the output folder.
  export let perStep = false;
  // busy: the settings are being saved. A refusal can move the focus or change the section, so the editor waits.
  export let busy = false;

  const OWN_HELP = 'The last part is an example. Each prompt gets its own generated name.';
  const limit = NOTE_LIMIT.toLocaleString('en-US');
  let note: OutputNote | null = null;
  let etag = '';
  // The revision that the answer was read for: until the next answer, its folder is the one before.
  let noteFor = '';
  let readError = '';
  let reads = 0;
  let answered = 0;
  let status = '';
  let editButton: HTMLButtonElement | undefined;
  let part: HTMLElement | undefined;

  let editing = false;
  let text = '';
  let baseText = '';
  let typed = false;
  let saving = false;
  let alert = '';
  let latest: NoteAnswer | null = null;
  let resetAsk = false;
  let leaveOpen = false;
  let pendingNavigation: (() => void) | null = null;
  let sheet: HTMLElement | null = null;
  let content: HTMLElement | null = null;
  // The tag of the version that the typed text is based on. The note can be read again meanwhile.
  let baseTag = '';

  $: { status = ''; void load(revision); }
  $: dirty = editing && text !== baseText;
  $: bytes = bytesOf(text);
  $: problem = textProblem(text);
  $: canSave = dirty && !problem && !saving;
  $: preview = previewFor(note, folder, savedFolder, note?.text ?? '', noteFor === revision, perStep);
  $: draftPreview = previewFor(note, folder, savedFolder, text, noteFor === revision, perStep);
  $: unsavedFolder = folder !== savedFolder;

  // The saved folder comes from the answer as a full path; a folder typed into the form is shown as typed.
  function previewFor(current: OutputNote | null, typedFolder: string, saved: string, shown: string, fresh: boolean, own: boolean) {
    if (!typedFolder) return shown;
    const base = fresh && typedFolder === saved && current?.output_dir ? current.output_dir : typedFolder;
    return fillIn(shown, own ? ownFolder(base) : base);
  }

  async function load(wanted: string) {
    const read = ++reads;
    try {
      const answer = await getNote();
      if (read < answered) return;
      take(answer, wanted, read);
    } catch (reason) {
      if (read < answered) return;
      answered = read;
      readError = problemOf(reason);
    }
  }
  // Reads that were sent before this one are older than its answer, and are dropped. The answer of a save counts
  // as a read that was sent just now.
  function take(answer: NoteAnswer, wanted = revision, read = ++reads) {
    answered = read;
    readError = '';
    noteFor = wanted;
    note = answer.note;
    etag = answer.etag;
  }

  function openEditor() {
    if (!note) return;
    status = '';
    text = baseText = note.text;
    baseTag = etag;
    typed = false; alert = ''; latest = null;
    editing = true;
  }
  function setText(value: string) {
    text = value;
    typed = true;
    alert = '';
  }
  async function closeEditor() {
    editing = false; resetAsk = false; leaveOpen = false; latest = null; alert = '';
    await tick();
    (editButton ?? part)?.focus();
  }

  async function finish(answer: NoteAnswer, said: string) {
    take(answer);
    status = said;
    await closeEditor();
  }
  async function conflict() {
    try {
      const answer = await getNote();
      take(answer);
      latest = answer.note.editable ? answer : null;
      alert = latest ? '' : `The note was changed elsewhere and cannot be edited here now. ${answer.note.problem} What you typed is still here.`;
    }
    catch (reason) { alert = `The note was changed elsewhere, and the new version could not be read: ${problemOf(reason)}. What you typed is still here.`; }
  }
  async function refused(reason: unknown, verb: string) {
    resetAsk = false;
    if (reason instanceof NoteError && reason.code === 'revision_changed') await conflict();
    else alert = `${reason instanceof NoteError ? verb : 'It is not known whether the note changed'}: ${problemOf(reason)}. What you typed is still here.`;
    await tick();
    if (content) content.scrollTop = 0;
  }
  async function save() {
    if (!canSave) return;
    saving = true; alert = '';
    try { await finish(await saveNote(text, baseTag), savedFolder ? 'The note is saved. New sessions use it.' : 'The note is saved. A prompt with an output folder gets it.'); }
    catch (reason) { await refused(reason, 'Not saved'); }
    finally { saving = false; }
  }
  async function reset() {
    saving = true; alert = '';
    try { await finish(await resetNote(baseTag), 'The built-in text is used again.'); }
    catch (reason) { await refused(reason, 'Not reset'); }
    finally { saving = false; }
  }
  async function focusText() {
    await tick();
    sheet?.querySelector<HTMLElement>('#output-note-text')?.focus();
  }
  // The version that is saved now replaces the typed text, or only its tag is taken and the typed text stays.
  function useSaved() {
    if (!latest) return;
    baseTag = latest.etag;
    text = baseText = latest.note.text;
    latest = null;
    void focusText();
  }
  function keepMine() {
    if (!latest) return;
    baseTag = latest.etag;
    baseText = latest.note.text;
    latest = null;
    void focusText();
  }

  // While a save is under way nothing closes the drawer: its result is still to be shown.
  function requestClose() {
    if (saving) return;
    pendingNavigation = null;
    if (dirty) leaveOpen = true; else void closeEditor();
  }
  function askToLeave(go: () => void) {
    if (saving) return;
    pendingNavigation = go;
    leaveOpen = true;
  }
  function discardAndClose() {
    const go = pendingNavigation;
    void closeEditor();
    if (go) queueMicrotask(go);
  }
  function navigate(event: MouseEvent) {
    if (!dirty) return;
    const target = (event.target as Element | null)?.closest<HTMLElement>('a[href^="#"], button[role="tab"]');
    if (!target || sheet?.contains(target)) return;
    event.preventDefault(); event.stopPropagation();
    askToLeave(() => target.click());
  }
  function beforeUnload(event: BeforeUnloadEvent) { if (dirty) event.preventDefault(); }
  onMount(() => guardLeave({ blocks: () => dirty, ask: askToLeave }));
</script>

<svelte:window on:beforeunload={beforeUnload} on:click|capture={navigate} />
<section class="mt-4 min-w-0 outline-none" aria-label="Output note" tabindex="-1" bind:this={part}>
  {#if readError}<Notice class="mb-3 break-words" action="Try again" onclick={() => load(revision)}><p>The output note could not be read: {readError}</p></Notice>{/if}
  {#if note}
    <p class="text-sm text-muted">{#if !folder}{unsavedFolder ? 'The output folder is empty, so after you save no note is sent.' : 'No output folder is set, so no note is sent.'} Only a prompt that names its own output_dir gets it.{:else}{unsavedFolder ? 'After you save, a prompt' : 'A prompt'} without a project and without a working folder of its own starts with this note:{/if}</p>
    <pre data-testid="note-preview" class="mt-2 max-h-64 overflow-y-auto whitespace-pre-wrap rounded-panel border border-line bg-ink-800 p-3 font-mono text-xs text-muted [overflow-wrap:anywhere]">{preview}</pre>
    {#if !folder}<p class="help mt-1">The folder takes the place of {'{output_dir}'}.</p>{:else if perStep}<p class="help mt-1">{OWN_HELP}</p>{/if}
    <p class="help mt-2"><span>{note.is_default ? 'The built-in text' : 'Your own text'}</span>{#if note.path}{' · '}<span class="font-mono [overflow-wrap:anywhere]">{note.path}</span>{/if}</p>
    {#if note.problem}<p class="mt-1 text-xs text-warn [overflow-wrap:anywhere]">{note.problem}</p>{/if}
    {#if note.editable}<div class="mt-3"><button type="button" class="btn" bind:this={editButton} disabled={busy} on:click={openEditor}>Edit the note</button></div>{/if}
  {:else if !readError}<p class="text-sm text-muted">Loading the note…</p>{/if}
  {#if status}<p class="mt-3 text-muted" role="status">{status}</p>{/if}
</section>

{#if editing}
<Drawer open framed bind:node={sheet} bind:body={content} label="Output note" {requestClose} onclose={closeEditor}>
  <header slot="header" class="flex min-h-14 flex-none items-center gap-2 border-b border-line px-4">
    <h2 class="heading min-w-0 flex-1 truncate">Output note</h2>
    <IconButton label="Close output note editor" icon="x" onclick={requestClose} />
  </header>
  <fieldset class="min-w-0" disabled={saving}>
    {#if latest}<Notice class="mb-4"><p class="font-semibold text-fg">The note was changed elsewhere.</p><p class="mt-1 text-muted">What you typed is still here and nothing was saved. Take the version that is saved now, or keep your text and press Save to replace that one.</p><svelte:fragment slot="actions"><Button label="Use the saved version" onclick={useSaved} /><Button label="Keep my text" onclick={keepMine} /></svelte:fragment></Notice>{/if}
    {#if alert}<Notice class="mb-4 break-words">{alert}</Notice>{/if}
    <label class="label" for="output-note-text">Output note</label>
    <textarea id="output-note-text" data-autofocus class="input mt-1 h-auto min-h-48 py-2 font-mono" rows="10" spellcheck="false" value={text} aria-invalid={typed && !!problem} aria-describedby="output-note-help output-note-count" on:input={(event) => setText(event.currentTarget.value)}></textarea>
    <p id="output-note-help" class="help mt-1">{'{output_dir}'} stands for the folder and must stay in the text.</p>
    <p id="output-note-count" class="mt-1 text-xs tabular-nums {bytes > NOTE_LIMIT ? 'text-bad' : 'text-muted'}">{bytes.toLocaleString('en-US')} of {limit} bytes</p>
    {#if typed && problem}<p class="mt-1 break-words text-xs text-bad" role="alert">{problem}</p>{/if}
    <h3 class="subheading mt-6">Preview</h3>
    <pre data-testid="editor-preview" class="mt-2 whitespace-pre-wrap rounded-panel border border-line bg-ink-800 p-3 font-mono text-xs text-muted [overflow-wrap:anywhere]">{draftPreview}</pre>
    {#if !folder}<p class="help mt-1">No folder is set, so the preview shows {'{output_dir}'} as it is.</p>{:else if perStep}<p class="help mt-1">{OWN_HELP}</p>{/if}
  </fieldset>
  <footer slot="footer" class="flex flex-none flex-wrap items-center gap-2 border-t border-line px-4 pb-[max(12px,env(safe-area-inset-bottom))] pt-3">
    <button type="button" class="btn-quiet mr-auto" disabled={saving || !note || note.is_default} on:click={() => resetAsk = true}>Reset to default</button>
    <button type="button" class="btn-quiet" disabled={saving} on:click={requestClose}>Cancel</button>
    <button type="button" class="btn-primary" disabled={!canSave} on:click={save}>{saving ? 'Saving…' : 'Save'}</button>
  </footer>
</Drawer>
{/if}

{#if resetAsk}<Dialog title="Reset the output note?" cancel="Keep my text" confirm="Reset to default" danger busy={saving} onclose={() => resetAsk = false} onconfirm={reset}><p class="mt-2 text-muted">Your text is deleted and the built-in text is used again.</p></Dialog>{/if}
{#if leaveOpen}<Dialog title="Discard what you typed?" onclose={() => leaveOpen = false}><p class="mt-2 text-muted">Your changes to the output note have not been saved.</p><svelte:fragment slot="actions"><button type="button" class="btn" data-autofocus on:click={() => leaveOpen = false}>Keep editing</button><button type="button" class="btn-danger" on:click={discardAndClose}>Discard</button></svelte:fragment></Dialog>{/if}
