<script lang="ts">
  import { onMount, tick } from 'svelte';
  import { notify, resolve } from '../../lib/notices';
  import { parseHash } from '../../lib/router';
  import Empty from '../../lib/ui/Empty.svelte';
  import Icon from '../../lib/ui/Icon.svelte';
  import Notice from '../../lib/ui/Notice.svelte';
  import { ProjectError, makeAgain, projectBadge, readProject, type Project, type SavedProject } from './api';
  import { daysLeft, saying } from './days-left';
  import { sentence } from './project-form';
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
  let looked = false;
  let editing: { focus?: 'path' } | null = null;
  let editButton: HTMLButtonElement | null = null;
  let root: HTMLElement;
  let alive = true;

  $: folder = project ? projectBadge(project) : null;
  $: left = project ? daysLeft(project, new Date()) : null;

  // 400 is the answer for an address whose ID no project can have.
  const isMissing = (reason: unknown) => reason instanceof ProjectError && (reason.status === 404 || reason.status === 400);

  async function load() {
    loading = true; error = ''; missing = false;
    try {
      const read = await readProject(id);
      if (!alive) return;
      project = read.project; tag = read.tag;
    } catch (reason) {
      if (!alive) return;
      missing = isMissing(reason);
      error = reason instanceof Error ? reason.message : String(reason);
    } finally { if (alive) loading = false; }
  }

  // Which project is the newest: a slow read must not bring back what a save has replaced.
  let version = 0;

  // What was pressed can go with its notice. The focus then goes to Edit, or to the way back when Edit is gone too.
  async function keepFocus(pressed: Element | null) {
    await tick();
    if (pressed && !pressed.isConnected && document.activeElement === document.body) (editButton ?? root.querySelector<HTMLElement>('a[href="#settings/projects"]'))?.focus();
  }

  // The page stays as it is while the project is read again; a failed read says so.
  async function lookAgain() {
    if (looking) return;
    const pressed = document.activeElement;
    looking = true; looked = false;
    const turn = ++version;
    try {
      const read = await readProject(id);
      if (!alive || turn !== version) return;
      project = read.project; tag = read.tag; looked = true; lookError = '';
      await keepFocus(pressed);
    } catch (reason) {
      if (!alive || turn !== version) return;
      if (isMissing(reason)) { missing = true; await keepFocus(pressed); }
      else lookError = `The project could not be read again: ${reason instanceof Error ? reason.message : String(reason)}`;
    } finally { if (alive) looking = false; }
  }

  // The project is read again whatever came of it: a failed try may have left it in another state.
  let retrying = false;
  async function tryAgain() {
    if (retrying || !project) return;
    retrying = true;
    const name = project.name;
    let note = { tone: 'success' as 'success' | 'error', text: `${name} was made.` };
    try {
      await makeAgain(id);
    } catch (reason) {
      note = { tone: 'error', text: `${name} was not made: ${sentence(reason instanceof Error ? reason.message : String(reason))}` };
    }
    await lookAgain();
    retrying = false;
    if (note.tone === 'success') resolve(`error:project:${id}`);
    notify({ ...note, key: note.tone === 'error' ? `error:project:${id}` : 'success:projects' });
  }

  async function saved(answer: SavedProject) {
    version++; lookError = ''; looked = false;
    project = answer.project; tag = answer.tag;
    notify({ tone: answer.warnings.length ? 'warning' : 'success', text: [`${answer.project.name} was saved.`, ...answer.warnings].join(' '), key: 'success:projects' });
    await closeEdit();
  }
  async function closeEdit(elsewhere = false) {
    editing = null;
    await tick();
    editButton?.focus();
    if (elsewhere) await lookAgain();
  }

  onMount(() => { void load(); return () => { alive = false; }; });
</script>

<section bind:this={root} data-route="project" aria-label={title} class="min-w-0 overflow-x-hidden">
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
      {#if left}<p class={`mt-1 ${left.warned ? 'text-warn' : 'text-muted'}`} data-temporary>Temporary · {saying(left)}</p>{#each left.held as why}<p class="mt-1 text-sm text-muted">{why}</p>{/each}{/if}
      <p class="mt-1 break-all font-mono text-sm text-muted">{project.path}</p>
      {#if !['active', 'creating', 'failed'].includes(project.state)}<p class="mt-1 text-muted">State: {project.state}</p>{/if}
    </div>{#if project.state === 'active'}<button type="button" class="btn" bind:this={editButton} on:click={() => editing = {}}>Edit</button>{/if}</header>
    {#if lookError}<Notice class="mt-4 break-words"><p>{lookError}</p><button slot="actions" type="button" class="btn" aria-disabled={looking} on:click={lookAgain}>{looking ? 'Reading…' : 'Read again'}</button></Notice>{/if}
    {#if project.state === 'failed'}
      <Notice class="mt-4"><p>NightAgent could not make the folder.</p><button slot="actions" type="button" class="btn" aria-disabled={retrying} on:click={tryAgain}>{retrying ? 'Trying…' : 'Try again'}</button></Notice>
    {:else if project.state === 'creating'}
      <Notice class="mt-4" role="status"><p>NightAgent is making the folder.</p>
        <button slot="actions" type="button" class="btn" aria-disabled={looking} on:click={lookAgain}>{looking ? 'Looking…' : 'Look again'}</button></Notice>
    {:else if project.status.folder === 'replaced'}
      <Notice class="mt-4"><p>This is not the folder that NightAgent made. Prompts here fail until the right folder is back.</p>{#if looked}<p class="mt-1">NightAgent looked again just now.</p>{/if}
        <button slot="actions" type="button" class="btn" aria-disabled={looking} on:click={lookAgain}>{looking ? 'Looking…' : 'Look again'}</button></Notice>
    {:else if project.status.folder === 'missing' || project.status.folder === 'unreadable'}
      <Notice class="mt-4"><p>{project.status.folder === 'missing' ? 'The folder is not there.' : 'NightAgent cannot open the folder.'}</p>{#if looked}<p class="mt-1">NightAgent looked again just now.</p>{/if}
        <svelte:fragment slot="actions"><button type="button" class="btn" aria-disabled={looking} on:click={lookAgain}>{looking ? 'Looking…' : 'Look again'}</button>{#if project.state === 'active' && !project.managed}<button type="button" class="btn" on:click={() => editing = { focus: 'path' }}>Change the folder</button>{/if}</svelte:fragment></Notice>
    {/if}
    <ProjectPanels {project} />
    <p class="mt-5 text-sm text-muted">A prompt works in this folder when its front matter names the project: <span class="font-mono">project: {project.id}</span>, or when you choose it in Add a prompt.</p>
  {/if}
</section>
{#if editing && project}<EditProject {project} {tag} focus={editing.focus} onsaved={saved} onclose={closeEdit} />{/if}
