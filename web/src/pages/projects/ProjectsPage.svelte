<script lang="ts">
  import { onMount } from 'svelte';
  import Empty from '../../lib/ui/Empty.svelte';
  import Notice from '../../lib/ui/Notice.svelte';
  import Table from '../../lib/ui/Table.svelte';
  import { words } from '../../lib/words';
  import { badge, listProjects, type ProjectList } from './api';

  export let title: string = words.projects;
  let data: ProjectList | null = null;
  let loading = true;
  let error = '';
  let open = true;

  // The list is read once when the page opens. It does not change by itself, so the page does not ask again.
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
  $: rows = items.map((item) => [item.name, item.path, badge(item.status.folder).label]);
</script>

<section data-route="projects" aria-label={title} class="min-w-0 overflow-x-hidden">
  <h1 class="sr-only">{title}</h1>
  {#if loading}<Empty title="Loading projects…" state="loading" />
  {:else if error}<Notice class="mt-4" action="Try again" onclick={() => load()}><p>{error}</p></Notice>
  {:else if !items.length}<Empty title="No projects yet" description="A project is a named folder. It does not yet change where a prompt runs. Add the first one with the API: POST /api/projects." />
  {:else}
    <p class="text-sm text-muted">{items.length} {items.length === 1 ? 'project' : 'projects'}</p>
    <div class="mt-3">
      <Table label={words.projects} columns={['Name', 'Folder', 'State']} {rows} keys={items.map((item) => item.id)}>
        <svelte:fragment slot="cell" let:cell let:column let:index>
          {#if column === 0}<span class="block">{cell}</span><span class="block font-mono text-xs text-faint">{items[index].id}</span>
          {:else if column === 1}<span class="font-mono break-all">{cell}</span>
          {:else}<span class="inline-flex items-center gap-2"><i class={`dot ${badge(items[index].status.folder).tone}`}></i>{cell}</span>{/if}
        </svelte:fragment>
      </Table>
    </div>
    <p class="mt-3 text-sm text-muted">Saved in <span class="font-mono break-all">{data?.saved_in}</span></p>
  {/if}
</section>
