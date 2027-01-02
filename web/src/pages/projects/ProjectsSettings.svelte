<script lang="ts">
  import { onMount, tick } from 'svelte';
  import { notify, resolve } from '../../lib/notices';
  import { projectHash } from '../../lib/router';
  import Empty from '../../lib/ui/Empty.svelte';
  import Icon from '../../lib/ui/Icon.svelte';
  import Notice from '../../lib/ui/Notice.svelte';
  import Table from '../../lib/ui/Table.svelte';
  import { words } from '../../lib/words';
  import { daysLeft, standing } from './days-left';
  import { sentence } from './project-form';
  import NewProject from './NewProject.svelte';
  import RemoveProject from './RemoveProject.svelte';
  import { listProjects, makeAgain, projectBadge, type CreatedProject, type Project, type ProjectList } from './api';

  // The harness folder of the settings, named in the words of an empty list when it is a full path. A relative one,
  // such as the default ".", is joined to the configuration folder only when a step runs, so it says nothing here.
  export let workdir = '';
  let data: ProjectList | null = null;
  let loading = true;
  let error = '';
  let open = true;
  let adding = false;
  let removing: Project | null = null;
  let root: HTMLElement;

  // Which list is the newest: each read and each list that is shown counts. So a slow answer does not bring back
  // what a newer list no longer has.
  let asked = 0;

  // A list that is up to date answers the note that it could not be read.
  function show(next: ProjectList) {
    asked++;
    if (open) data = next;
    resolve('action:projects');
  }
  async function read() {
    const turn = ++asked;
    try {
      const next = await listProjects();
      if (turn === asked) show(next);
    } catch (reason) { if (turn === asked) throw reason; }
  }

  // The list is read once when the section opens. A project that is being made changes by itself, but a reload of the section is enough to see it.
  async function load() {
    loading = true;
    error = '';
    try {
      await read();
    } catch (reason) {
      if (open) error = errorText(reason);
    } finally { if (open) loading = false; }
  }

  const errorText = (reason: unknown) => reason instanceof Error ? reason.message : String(reason);

  // What opened a sheet or a dialog may be gone with its row or with the empty list, so the focus then goes to New project.
  async function settle() {
    await tick(); await tick();
    if (open && document.activeElement === document.body) root.querySelector<HTMLElement>('[data-new-project]')?.focus();
  }

  // A project was made. The list is read again; if that fails, the project of the answer is still shown.
  async function added(created: CreatedProject) {
    const { warnings = [], ...item } = created;
    try {
      await read();
    } catch {
      asked++;
      if (open && data) data = { ...data, items: [...data.items.filter((entry) => entry.id !== item.id), item as Project] };
    }
    notify({ tone: warnings.length ? 'warning' : 'success', text: [`${item.name} was added.`, ...warnings].join(' '), key: 'success:projects' });
    await closeNew();
  }
  // The service kept the project as not made. It is in the list with Try again, so the list is read again.
  async function notMade(name: string, message: string, id: string) {
    await readAgain();
    notify({ tone: 'error', text: `${name} was not made: ${sentence(message)}`, key: notMadeKey(id) });
    await closeNew();
  }
  // One key for each project: its note is answered by a later try, or by its removal, and no other project replaces it.
  const notMadeKey = (id: string) => `error:project:${id}`;

  async function closeNew() {
    adding = false;
    await settle();
  }

  async function removed(next: ProjectList, note: string) {
    if (removing) resolve(notMadeKey(removing.id));
    removing = null;
    show(next);
    notify({ tone: 'success', text: note, key: 'success:projects' });
    await settle();
  }

  // Reads the list again and keeps what is on the page meanwhile, also a sheet with something typed in it. outcome is
  // what happened before; it is said again when the list cannot be read.
  async function readAgain(outcome = ''): Promise<boolean> {
    try {
      await read();
      return true;
    } catch (reason) {
      notify({ tone: 'error', text: `${outcome} The list could not be read again.`.trim(), detail: errorText(reason), key: 'action:projects', action: { label: 'Read again', run: () => { void readAgain(outcome); } } });
      return false;
    }
  }

  // One Try again at a time. The list is read again whatever came of it, for the project may have changed.
  let retrying = '';
  async function tryAgain(item: Project) {
    if (retrying) return;
    retrying = item.id;
    let note = { tone: 'success' as 'success' | 'error', text: `${item.name} was made.` };
    try {
      await makeAgain(item.id);
    } catch (reason) {
      note = { tone: 'error', text: `${item.name} was not made: ${sentence(errorText(reason))}` };
    }
    await readAgain();
    if (note.tone === 'success') resolve(notMadeKey(item.id));
    notify({ ...note, key: note.tone === 'error' ? notMadeKey(item.id) : 'success:projects' });
    retrying = '';
    await settle();
  }

  // The list on the page is out of date: it is read again, and the note says what became of the removal.
  async function stale(outcome: string, tone: 'info' | 'warning') {
    if (removing && tone === 'info') resolve(notMadeKey(removing.id));
    removing = null;
    if (await readAgain(outcome)) notify({ tone, text: tone === 'warning' ? `${outcome} The list is up to date now.` : outcome, key: 'success:projects' });
    await settle();
  }

  onMount(() => {
    load();
    return () => { open = false; };
  });

  $: items = data?.items ?? [];
  // The column is there only while a project of the list is temporary.
  $: anyTemporary = items.some((item) => item.temporary !== null);
  const clock = (item: Project) => { const left = daysLeft(item, new Date()); return left ? standing(left) : '–'; };
  $: rows = items.map((item) => [item.name, projectBadge(item).label, ...(anyTemporary ? [clock(item)] : []), '']);
  $: actions = anyTemporary ? 3 : 2;
</script>

<div bind:this={root} data-projects class="mt-4 min-w-0">
  {#if loading}<Empty title="Loading projects…" state="loading" />
  {:else if error}<Notice action="Try again" onclick={() => load()}><p>{error}</p></Notice>
  {:else}
    {#if !items.length}
      <Empty title="No projects yet"><p class="mt-1 text-muted">Prompts work in the harness folder{#if workdir.startsWith('/')}, <span class="font-mono break-all">{workdir}</span>,{/if} or in the folder they name. That goes on as before. Make a project to pick a folder by name and to give it a description and defaults.</p><div class="mt-4"><button type="button" class="btn" data-new-project on:click={() => adding = true}><Icon name="plus" />New project</button></div></Empty>
    {:else}
      <div class="mb-3 flex justify-end"><button type="button" class="btn" data-new-project on:click={() => adding = true}><Icon name="plus" />New project</button></div>
      <Table label={words.projects} columns={['Project', 'State', ...(anyTemporary ? ['Temporary'] : []), 'Actions']} {rows} keys={items.map((item) => item.id)}>
        <svelte:fragment slot="cell" let:cell let:column let:index>
          {#if column === 0}<a class="link block max-tab:flex max-tab:min-h-11 max-tab:items-center" href={projectHash(items[index].id)}>{cell}</a><span class="block font-mono text-xs text-faint">{items[index].id}</span><span class="block font-mono text-xs text-muted break-all">{items[index].path}</span>
          {:else if column === 1}<span class="inline-flex items-center gap-2"><i class={`dot ${projectBadge(items[index]).tone}`}></i>{cell}</span>
          {:else if column !== actions}{cell}
          {:else}{#if items[index].state === 'failed'}<button type="button" class="btn-quiet" aria-label={`Try again to make ${items[index].name}`} aria-disabled={!!retrying} on:click={() => tryAgain(items[index])}>{retrying === items[index].id ? 'Trying…' : 'Try again'}</button>{/if}<button type="button" class="btn-quiet text-bad" aria-label={`Remove ${items[index].name}`} on:click={() => removing = items[index]}>Remove</button>{/if}
        </svelte:fragment>
      </Table>
    {/if}
    <p class="mt-3 text-sm text-muted">A prompt works in a project when its front matter names the ID, such as <span class="font-mono">project: shop</span>, or when you choose the project in Add a prompt.</p>
  {/if}
</div>

{#if adding}<NewProject onadded={added} onfailed={notMade} onclose={closeNew} managedRoot={data?.managed_root ?? ''} />{/if}
{#if removing}<RemoveProject project={removing} onclose={() => removing = null} onremoved={removed} onstale={stale} />{/if}
