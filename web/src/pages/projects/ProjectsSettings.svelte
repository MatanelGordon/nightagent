<script lang="ts">
  import { onMount } from 'svelte';
  import Empty from '../../lib/ui/Empty.svelte';
  import Notice from '../../lib/ui/Notice.svelte';
  import Table from '../../lib/ui/Table.svelte';
  import { words } from '../../lib/words';
  import { badge, listProjects, type ProjectList } from './api';

  // The harness folder of the settings, named in the words of an empty list when it is a full path. A relative one,
  // such as the default ".", is joined to the configuration folder only when a step runs, so it says nothing here.
  export let workdir = '';
  let data: ProjectList | null = null;
  let loading = true;
  let error = '';
  let open = true;

  // The list is read once when the section opens. It does not change by itself, so the section does not ask again.
  async function load() {
    loading = true;
    error = '';
    try {
      const next = await listProjects();
      if (open) data = next;
    } catch (reason) {
      if (open) error = reason instanceof Error ? reason.message : String(reason);
    } finally { if (open) loading = false; }
  }

  onMount(() => {
    load();
    return () => { open = false; };
  });

  $: items = data?.items ?? [];
  $: rows = items.map((item) => [item.name, badge(item.status.folder).label]);
</script>

<div data-projects class="mt-4 min-w-0">
  {#if loading}<Empty title="Loading projects…" state="loading" />
  {:else if error}<Notice action="Try again" onclick={() => load()}><p>{error}</p></Notice>
  {:else}
    {#if !items.length}
      <Empty title="No projects yet"><p class="mt-1 text-muted">Prompts work in the harness folder{#if workdir.startsWith('/')}, <span class="font-mono break-all">{workdir}</span>,{/if} or in the folder they name. That goes on as before. Make a project to pick a folder by name and to give it a description and defaults.</p></Empty>
    {:else}
      <Table label={words.projects} columns={['Project', 'State']} {rows} keys={items.map((item) => item.id)}>
        <svelte:fragment slot="cell" let:cell let:column let:index>
          {#if column === 0}<span class="block">{cell}</span><span class="block font-mono text-xs text-faint">{items[index].id}</span><span class="block font-mono text-xs text-muted break-all">{items[index].path}</span>
          {:else}<span class="inline-flex items-center gap-2"><i class={`dot ${badge(items[index].status.folder).tone}`}></i>{cell}</span>{/if}
        </svelte:fragment>
      </Table>
    {/if}
    <!-- Both sentences are true until a project can be made on this page and until a prompt runs in one. -->
    <p class="mt-3 text-sm text-muted">Add one with the API: POST /api/projects. A project does not yet change where a prompt runs.</p>
  {/if}
</div>
