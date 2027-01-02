<script lang="ts">
  import type { Project } from './api';
  import { KINDS, decisionsNote, tierOf } from './edit-form';

  // What is stored of a project, in four panels.
  export let project: Project;

  // A context that is not a full path is in the project.
  $: context = project.context.startsWith('/') ? project.context : `${project.path.replace(/\/+$/, '')}/${project.context}`;
  $: tier = tierOf(project.decisions);
  $: defaults = project.defaults;
  const orAs = (value: string | number | null) => value === null || value === '' ? 'As in Settings' : String(value);
</script>

<div class="mt-5 grid gap-4 desk:grid-cols-2">
  <section class="panel min-w-0 p-4" aria-labelledby="project-description-title"><h2 id="project-description-title" class="heading">Description</h2>
    {#if project.description}<p class="mt-3 whitespace-pre-wrap [overflow-wrap:anywhere]">{project.description}</p>{:else}<p class="mt-3 text-muted">None yet.</p>{/if}
  </section>
  <section class="panel min-w-0 p-4" aria-labelledby="project-folder-title"><h2 id="project-folder-title" class="heading">Folder</h2>
    <dl class="kv mt-3"><dt>ID</dt><dd class="font-mono">{project.id}</dd>
      <dt>Made by</dt><dd>{KINDS[project.origin.kind] ?? project.origin.kind}</dd>
      {#if project.status.branch}<dt>Git</dt><dd>On branch <span class="font-mono [overflow-wrap:anywhere]">{project.status.branch}</span></dd>{/if}
      <dt>At once</dt><dd>{project.one_at_a_time ? 'One prompt at a time' : 'Several prompts at once'}</dd></dl>
    <p class="help mt-3">This is where the agent will work, not a fence. It can still reach everything that NightAgent’s account can.</p>
  </section>
  <section class="panel min-w-0 p-4" aria-labelledby="project-context-title"><h2 id="project-context-title" class="heading">Context folder</h2>
    <p class="mt-3 [overflow-wrap:anywhere]">{#if project.context === ''}Only the shared context folder.{:else if project.context === 'managed'}One that NightAgent makes{:else}<span class="font-mono break-all">{context}</span>{/if}</p>
  </section>
  <section class="panel min-w-0 p-4" aria-labelledby="project-defaults-title"><h2 id="project-defaults-title" class="heading">Defaults for prompts here</h2>
    <dl class="kv mt-3"><dt>Model</dt><dd class="break-all">{orAs(defaults.model)}</dd>
      <dt>Time limit</dt><dd>{orAs(defaults.timeout)}</dd>
      <dt>Retries</dt><dd>{orAs(defaults.max_retries)}</dd>
      <dt>Extra flags</dt><dd>{#if defaults.extra_args.length}{#each defaults.extra_args as flag}<span class="block whitespace-pre-wrap break-all font-mono">{flag}</span>{/each}{:else}None{/if}</dd>
      <dt>Decisions</dt><dd>{tier?.label ?? project.decisions}{#if tier}<span class="block text-sm text-muted">{tier.text}</span>{/if}<span class="block text-sm text-muted">{decisionsNote}</span></dd></dl>
  </section>
</div>
