<script lang="ts">
  import { onMount, tick } from 'svelte';
  import { notify } from '../../lib/notices';
  import { parseHash } from '../../lib/router';
  import Empty from '../../lib/ui/Empty.svelte';
  import Icon from '../../lib/ui/Icon.svelte';
  import Notice from '../../lib/ui/Notice.svelte';
  import { ProjectError, badge, readProject, type Project, type SavedProject } from './api';
  import EditProject from './EditProject.svelte';
  import ProjectPanels from './ProjectPanels.svelte';

  export let title = 'Project';
  const id = parseHash(window.location.hash).params.project ?? '';
  let project: Project | null = null;
  let tag = '';
  let loading = true;
  let error = '';
  let missing = false;
  let looking = false;
  let lookError = '';
  let editing: { focus?: 'path' } | null = null;
  let editButton: HTMLButtonElement | null = null;
  let alive = true;

  $: folder = project ? badge(project.status.folder) : null;

  async function load() {
    loading = true; error = ''; missing = false;
    try {
      const read = await readProject(id);
      if (!alive) return;
      project = read.project; tag = read.tag;
    } catch (reason) {
      if (!alive) return;
      missing = reason instanceof ProjectError && reason.status === 404;
      error = reason instanceof Error ? reason.message : String(reason);
    } finally { if (alive) loading = false; }
  }

  // Which project is the newest: a slow read must not bring back what a save has replaced.
  let version = 0;

  // The page stays as it is while the project is read again; a failed read says so.
  async function lookAgain() {
    if (looking) return;
    looking = true; lookError = '';
    const turn = ++version;
    try {
      const read = await readProject(id);
      if (!alive || turn !== version) return;
      project = read.project; tag = read.tag;
    } catch (reason) {
      if (alive && turn === version) lookError = `The project could not be read again: ${reason instanceof Error ? reason.message : String(reason)}`;
    } finally { if (alive) looking = false; }
  }

  async function saved(answer: SavedProject) {
    version++; lookError = '';
    project = answer.project; tag = answer.tag;
    notify({ tone: answer.warnings.length ? 'warning' : 'success', text: [`${answer.project.name} was saved.`, ...answer.warnings].join(' '), key: 'success:projects' });
    await closeEdit();
  }
  async function closeEdit() {
    editing = null;
    await tick();
    editButton?.focus();
  }

  onMount(() => { void load(); return () => { alive = false; }; });
</script>

<section data-route="project" aria-label={title} class="min-w-0 overflow-x-hidden">
  {#if loading}<Empty title="Loading the project…" state="loading" />
  {:else if missing}<Notice><p>There is no project {id}.</p><a slot="actions" class="btn" href="#settings/projects">Back to projects</a></Notice>
  {:else if error}<Notice action="Try again" onclick={() => load()}><p>{error}</p><a slot="actions" class="btn" href="#settings/projects">Back to projects</a></Notice>
  {:else if project?.state === 'removed'}
    <h1 class="page-title [overflow-wrap:anywhere]">{project.name}</h1>
    <p class="mt-2 text-muted">This project was removed. Its folder was left as it is.</p>
    <p class="mt-4"><a class="btn" href="#settings/projects">Back to projects</a></p>
  {:else if project && folder}
    <a class="link inline-flex items-center gap-1 max-tab:min-h-11" href="#settings/projects"><Icon name="back" />Projects</a>
    <header class="mt-3 flex flex-wrap items-start gap-3"><div class="min-w-0 flex-1">
      <h1 class="page-title [overflow-wrap:anywhere]">{project.name}</h1>
      <p class="mt-1 inline-flex items-center gap-2"><i class={`dot ${folder.tone}`}></i>{folder.label}</p>
      <p class="mt-1 break-all font-mono text-sm text-muted">{project.path}</p>
      {#if project.state !== 'active'}<p class="mt-1 text-muted">State: {project.state}</p>{/if}
    </div>{#if project.state === 'active'}<button type="button" class="btn" bind:this={editButton} on:click={() => editing = {}}>Edit</button>{/if}</header>
    {#if project.status.folder === 'missing' || project.status.folder === 'unreadable'}
      <Notice class="mt-4"><p>{project.status.folder === 'missing' ? 'The folder is not there.' : 'NightAgent cannot open the folder.'}</p>{#if lookError}<p class="mt-1 break-words">{lookError}</p>{/if}
        <svelte:fragment slot="actions"><button type="button" class="btn" disabled={looking} on:click={lookAgain}>Look again</button>{#if project.state === 'active' && !project.managed}<button type="button" class="btn" on:click={() => editing = { focus: 'path' }}>Change the folder</button>{/if}</svelte:fragment></Notice>
    {/if}
    <ProjectPanels {project} />
    <p class="mt-5 text-sm text-muted">A project does not yet change where a prompt runs. Its defaults are kept and not used yet.</p>
  {/if}
</section>
{#if editing && project}<EditProject {project} {tag} focus={editing.focus} onsaved={saved} onclose={closeEdit} />{/if}
