<script lang="ts">
  // Where a prompt works: no project, what its text says, or a project. Add a prompt and the schedule editor show it.
  import { onMount } from 'svelte';
  import { resolveLoadsOnDestroy, notify } from '../../../lib/notices';
  import type { ProjectChoice } from '../../../lib/queue';
  import { listProjects, type CreatedProject, type Project } from '../../projects/api';
  import { defaultsWords, folderProblem, ownWords, usable, worksIn, type Own } from './choice';

  export let id = 'prompt-project';
  // value: what was picked. Without it own decides: what the text names, or what the step of an old run had.
  export let value: ProjectChoice | undefined = undefined;
  export let own: Own = { id: '', from: 'prompt' };
  export let onpick: (choice: ProjectChoice | undefined) => void = () => undefined;
  // warnings: what NightAgent said of this prompt and its project. They are said in place of the picker's own.
  export let warnings: string[] = [];
  // outputDir: the text has an output_dir, which a project makes useless.
  export let outputDir = false;
  // locked says why nothing can be picked here, or ''.
  export let locked = '';
  // project is the one the prompt works in, as the list has it.
  export let project: Project | undefined = undefined;

  const pageActive = resolveLoadsOnDestroy();
  let projects: Project[] | null = null;
  let managedRoot = '';
  let failed = false;
  let adding = false;
  let opener: HTMLButtonElement;

  $: listed = projects ?? [];
  $: works = worksIn(value, own);
  $: project = listed.find((item) => item.id === works);
  $: options = usable(listed);
  // No project of the text is the same as None, so there is one line for both.
  $: ownLine = own.id !== '';
  $: picked = !value ? ownLine ? 'own' : 'none' : value.use === 'project' ? `id:${value.id}` : value.use === 'none' ? 'none' : 'own';
  // One that is picked and not in the list any more stays, so that the list shows what is set.
  $: gone = value?.use === 'project' && !options.some((item) => item.id === works) ? value.id : '';
  $: unknown = !!works && projects !== null && !options.some((item) => item.id === works);
  $: trouble = project && !unknown ? folderProblem(project) : '';

  // reload reads the list again, for example after NightAgent refused a project.
  export async function reload(): Promise<void> {
    try {
      const list = await listProjects();
      if (!pageActive()) return;
      projects = list.items ?? [];
      managedRoot = list.managed_root ?? '';
      failed = false;
    } catch { if (pageActive()) failed = true; }
  }

  function pick(next: string) {
    if (next === 'own') onpick(undefined);
    else if (next === 'none') onpick(ownLine ? { use: 'none' } : undefined);
    else onpick({ use: 'project', id: next.slice(3) });
  }

  async function added(created: CreatedProject) {
    const { warnings: said = [], ...made } = created;
    await reload();
    if (!pageActive()) return;
    if (!projects?.some((item) => item.id === made.id)) projects = [...listed, made as Project];
    notify({ tone: said.length ? 'warning' : 'success', text: [`${made.name} was added.`, ...said].join(' '), key: 'success:projects' });
    close();
    onpick({ use: 'project', id: made.id });
  }
  async function notMade(name: string, message: string, made: string) {
    notify({ tone: 'error', text: `${name} was not made: ${message}`, key: `error:project:${made}`, link: { href: '#settings/projects', label: 'Open Settings › Projects' } });
    await reload();
    close();
  }
  function close() {
    adding = false;
    opener?.focus();
  }

  onMount(() => { void reload(); });
</script>

<div class="min-w-0">
  <div class="flex flex-wrap items-end gap-2">
    <div class="min-w-0 flex-1 basis-60">
      <label class="label block" for={id}>Where it works</label>
      <select {id} class="input mt-1" value={picked} disabled={!!locked} aria-describedby={`${id}-notes`} on:change={(event) => pick(event.currentTarget.value)}>
        {#if ownLine}<option value="own">{ownWords(own, listed)}</option>{/if}
        <option value="none">None: plain folder</option>
        {#if gone}<option value={`id:${gone}`}>{gone}</option>{/if}
        {#each options as item (item.id)}<option value={`id:${item.id}`}>{item.name}{options.some((other) => other !== item && other.name === item.name) ? ` (${item.id})` : ''}{folderProblem(item) ? ': check its folder' : ''}</option>{/each}
      </select>
    </div>
    <button bind:this={opener} type="button" class="btn flex-none max-tab:min-h-11" disabled={!!locked} on:click={() => adding = true}>New project…</button>
  </div>
  <div id={`${id}-notes`} class="mt-2 space-y-1 text-xs text-muted">
    {#if locked}<p>{locked}</p>{/if}
    {#if project && !unknown}
      <p class="break-all font-mono">{project.path}</p>
      {#if defaultsWords(project)}<p>{defaultsWords(project)}</p>{/if}
    {:else if works === '' && !locked}<p>Works in the harness folder, or in the folder that the prompt names.</p>{/if}
    {#if works && outputDir}<p>New files stay in the project. The <span class="font-mono">output_dir</span> line of this prompt has no effect with a project.</p>{/if}
    <slot />
    <div role="status" class="space-y-1 text-warn">
      {#if unknown}<p>{project ? `The project ${project.name} is not ready.` : `There is no project with the ID ${works}.`} A prompt that works there fails.</p>
      {:else if warnings.length}{#each warnings as warning}<p>{warning}</p>{/each}
      {:else if trouble}<p>{trouble} If that is still so at the start, the prompt fails.</p>{/if}
    </div>
  </div>
  {#if failed}<p class="mt-2 text-xs text-bad" role="alert">The projects could not be read. <button type="button" class="link" on:click={() => reload()}>Try again</button></p>{/if}
</div>

<!-- The picker can stand in a form, and the sheet has one too, for a new folder: its submit must not reach the outer one. -->
{#if adding}<div class="contents" role="presentation" on:submit|stopPropagation>{#await import('../../projects/NewProject.svelte') then { default: NewProject }}<NewProject {managedRoot} onadded={added} onfailed={notMade} onclose={close} />{/await}</div>{/if}
