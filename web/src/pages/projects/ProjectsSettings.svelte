<script lang="ts">
  import { onMount, tick } from 'svelte';
  import { notify } from '../../lib/notices';
  import Empty from '../../lib/ui/Empty.svelte';
  import Notice from '../../lib/ui/Notice.svelte';
  import Table from '../../lib/ui/Table.svelte';
  import { words } from '../../lib/words';
  import NewProject from './NewProject.svelte';
  import RemoveProject from './RemoveProject.svelte';
  import { badge, listProjects, type CreatedProject, type Project, type ProjectList } from './api';

  // The harness folder of the settings, named in the words of an empty list when it is a full path. A relative one,
  // such as the default ".", is joined to the configuration folder only when a step runs, so it says nothing here.
  export let workdir = '';
  let data: ProjectList | null = null;
  let loading = true;
  let error = '';
  let open = true;
  let removing: Project | null = null;
  let root: HTMLElement;

  // The list is read once when the section opens. It does not change by itself, so the section does not ask again.
  async function load() {
    loading = true;
    error = '';
    try {
      const next = await listProjects();
      if (open) data = next;
    } catch (reason) {
      if (open) error = errorText(reason);
    } finally { if (open) loading = false; }
  }

  const errorText = (reason: unknown) => reason instanceof Error ? reason.message : String(reason);

  // Where the focus goes when what had it is gone, such as the row of a removed project.
  async function settle() {
    await tick();
    if (open && !root.contains(document.activeElement)) root.querySelector<HTMLElement>('[data-new-project]')?.focus();
  }

  // A project was made. The list is read again; if that fails, the project of the answer is still shown.
  async function added(created: CreatedProject) {
    const { warnings = [], ...item } = created;
    try {
      if (open) data = await listProjects();
    } catch {
      if (open && data) data = { ...data, items: [...data.items.filter((entry) => entry.id !== item.id), item as Project] };
    }
    notify({ tone: warnings.length ? 'warning' : 'success', text: [`${item.name} was added.`, ...warnings].join(' '), key: 'success:projects' });
    await settle();
  }

  async function removed(next: ProjectList, note: string) {
    removing = null;
    if (open) data = next;
    notify({ tone: 'success', text: note, key: 'success:projects' });
    await settle();
  }

  // The list on the page is out of date, so it is read again before the note is shown.
  async function stale(note: string, tone: 'info' | 'warning') {
    removing = null;
    try {
      const next = await listProjects();
      if (open) data = next;
      notify({ tone, text: note, key: 'success:projects' });
    } catch (reason) {
      notify({ tone: 'error', text: 'The projects could not be read. Try again.', detail: errorText(reason), key: 'success:projects', action: { label: 'Read again', run: () => { void load(); } } });
    }
    await settle();
  }

  onMount(() => {
    load();
    return () => { open = false; };
  });

  $: items = data?.items ?? [];
  $: rows = items.map((item) => [item.name, badge(item.status.folder).label, '']);
</script>

<div bind:this={root} data-projects class="mt-4 min-w-0">
  {#if loading}<Empty title="Loading projects…" state="loading" />
  {:else if error}<Notice action="Try again" onclick={() => load()}><p>{error}</p></Notice>
  {:else}
    {#if !items.length}
      <Empty title="No projects yet"><p class="mt-1 text-muted">Prompts work in the harness folder{#if workdir.startsWith('/')}, <span class="font-mono break-all">{workdir}</span>,{/if} or in the folder they name. That goes on as before. Make a project to pick a folder by name and to give it a description and defaults.</p><div class="mt-4"><NewProject onadded={added} /></div></Empty>
    {:else}
      <div class="flex justify-end"><NewProject onadded={added} /></div>
      <Table label={words.projects} columns={['Project', 'State', 'Actions']} {rows} keys={items.map((item) => item.id)}>
        <svelte:fragment slot="cell" let:cell let:column let:index>
          {#if column === 0}<span class="block">{cell}</span><span class="block font-mono text-xs text-faint">{items[index].id}</span><span class="block font-mono text-xs text-muted break-all">{items[index].path}</span>
          {:else if column === 1}<span class="inline-flex items-center gap-2"><i class={`dot ${badge(items[index].status.folder).tone}`}></i>{cell}</span>
          {:else}<button type="button" class="btn-quiet text-bad" aria-label={`Remove ${items[index].name}`} on:click={() => removing = items[index]}>Remove</button>{/if}
        </svelte:fragment>
      </Table>
    {/if}
    <!-- This stays true until a prompt runs in a project. -->
    <p class="mt-3 text-sm text-muted">A project does not yet change where a prompt runs.</p>
  {/if}
</div>

{#if removing}<RemoveProject project={removing} onclose={() => removing = null} onremoved={removed} onstale={stale} />{/if}
