<script lang="ts">
  import { onMount } from 'svelte';
  import Dialog from '../../lib/ui/Dialog.svelte';
  import Empty from '../../lib/ui/Empty.svelte';
  import { stepHash } from '../../lib/router';
  import { sentence } from './project-form';
  import { ProjectError, readProject, removeProject, type InUse, type Project, type ProjectList } from './api';

  // project is what the row shows. The dialog reads the project again, so it confirms what is there now.
  export let project: Project;
  export let onclose: () => void;
  export let onremoved: (list: ProjectList, note: string) => void;
  // onstale is told when the list on the page is out of date and must be read again. A warning stays on the screen.
  export let onstale: (note: string, tone: 'info' | 'warning') => void;

  let current: Project | null = null;
  let tag = '';
  let reading = false;
  let busy = false;
  let readError = '';
  let error = '';
  // What uses the project, after a refusal. Each kind says what to do about it, so the error above it is short.
  type Group = { title: string; todo: string; names: Array<{ name: string; href?: string }> };
  let groups: Group[] = [];
  const most = 5;
  const stepOf = ({ run, step }: InUse['runs'][number]) => ({ name: `${step} in ${run}`, href: stepHash(run, step) });
  const groupsOf = (use: InUse): Group[] => [
    { title: 'Runs', todo: 'Wait until they end, or cancel them.', names: use.runs.filter((item) => !item.stopping).map(stepOf) },
    { title: 'Canceled steps that still work', todo: 'Wait until they have stopped. If one does not stop, restart NightAgent.', names: use.runs.filter((item) => item.stopping).map(stepOf) },
    { title: 'Prompts in the chain', todo: 'Remove them, or choose another project for them.', names: use.queue.map(({ name }) => ({ name })) },
    { title: 'Schedules', todo: 'Change their prompts.', names: use.schedules.map(({ name, enabled }) => ({ name: enabled ? name : `${name} (off)` })) }
  ].filter((group) => group.names.length);
  // The dialog can be closed while it reads. A late answer then must not touch what was opened after it.
  let closed = false;

  $: shown = current ?? project;
  // A project that was not made may still have its folder on the disk, for a try can end after its time or at a later stage.
  const nothing = (item: Project) => item.state === 'failed' && item.status.folder === 'missing';
  $: keeps = nothing(shown) ? 'none' : shown.managed ? 'managed' : 'folder';
  const text = (reason: unknown) => reason instanceof Error ? reason.message : String(reason);
  const isMissing = (reason: unknown) => reason instanceof ProjectError && reason.status === 404;

  async function read() {
    reading = true; readError = '';
    try {
      const found = await readProject(project.id);
      if (closed) return;
      if (found.project.state === 'removed') { onstale(`${project.name} was already removed.`, 'info'); return; }
      current = found.project;
      tag = found.tag;
    } catch (reason) {
      if (closed) return;
      if (isMissing(reason)) onstale(`${project.name} was already removed.`, 'info');
      else readError = sentence(text(reason));
    } finally { reading = false; }
  }

  async function remove() {
    if (!current || busy) return;
    busy = true; error = ''; groups = [];
    const { id, name } = current;
    const made = !nothing(current);
    try {
      onremoved(await removeProject(id, tag), made ? `${name} was removed. Its folder is still there.` : `${name} was removed.`);
    } catch (reason) {
      if (isMissing(reason)) onstale(`${name} was already removed.`, 'info');
      else if (reason instanceof ProjectError && reason.status === 412) onstale(`${name} was changed somewhere else, so it was not removed.`, 'warning');
      else {
        const use = reason instanceof ProjectError ? reason.inUse : null;
        groups = use ? groupsOf(use) : [];
        error = `Not removed: ${use && groups.length ? ['something still uses this project.', ...use.unknown].join(' ') : sentence(text(reason))}`;
      }
    } finally { busy = false; }
  }

  // Once asked for, a removal cannot be called off; its result is still to be shown.
  function close() { if (!busy) onclose(); }

  onMount(() => {
    void read();
    return () => { closed = true; };
  });
</script>

<Dialog title={`Remove ${shown.name} from NightAgent?`} {error} onclose={close}>
  <p class="mt-2 text-muted">NightAgent forgets the name, description and defaults. {#if keeps === 'none'}Nothing was made, so there is no folder to keep.{:else}<span class="break-all font-mono">{shown.path}</span> stays {keeps === 'managed' ? 'in the projects folder, ' : ''}exactly as it is.{/if} Old runs keep the name.</p>
  {#if reading}<Empty title="Reading the project…" state="loading" />
  {:else if readError}<div class="mt-3 rounded-panel border border-bad/40 bg-bad/10 p-3" role="alert"><p class="break-words text-bad">{readError}</p><button type="button" class="btn mt-3" on:click={read}>Try again</button></div>{/if}
  <svelte:fragment slot="details">{#each groups as group}
    <p class="mt-3 text-sm font-medium">{group.title}</p><p class="text-sm text-muted">{group.todo}</p>
    <ul class="list-disc pl-5 text-sm">{#each group.names.slice(0, most) as use}<li class="break-words">{#if use.href}<a class="link" href={use.href}>{use.name}</a>{:else}{use.name}{/if}</li>{/each}{#if group.names.length > most}<li>and {group.names.length - most} more</li>{/if}</ul>
  {/each}</svelte:fragment>
  <svelte:fragment slot="actions"><button type="button" class="btn" data-autofocus disabled={busy} on:click={close}>Keep the project</button><button type="button" class="btn-danger" disabled={busy || reading || !current} on:click={remove}>{busy ? 'Removing…' : 'Remove'}</button></svelte:fragment>
</Dialog>
