<script lang="ts">
  import Switch from '../../lib/ui/Switch.svelte';
  import type { Project } from './api';
  import { TIERS, decisionsNote, type Draft, type Key, type Problems } from './edit-form';
  import ProjectField from './ProjectField.svelte';
  import TemporaryFields from './TemporaryFields.svelte';

  // The fields of the sheet that edits a project, in the order they are read. The sheet keeps the state.
  export let project: Project;
  export let draft: Draft;
  export let problems: Problems;
  export let onchange: (patch: Partial<Draft>, key: Key) => void;
  export let onpick: () => void;
  // The number of days before the end that the warning starts, from the settings.
  export let warn: number;
  export let ontemporary: (on: boolean) => void;

  // Each line is an argument, so an argument that is empty or has a line break does not survive a change here.
  $: splits = project.defaults.extra_args.some((flag) => flag === '' || /[\r\n]/.test(flag));
  const text = (key: keyof Draft, name: Key) => (value: string) => onchange({ [key]: value }, name);
  $: contexts = [
    { kind: 'none', label: 'None', help: 'Only the shared context folder.' },
    { kind: 'folder', label: 'A folder you choose', help: 'In the project, such as docs/agent, or a full path.' },
    ...(project.managed ? [{ kind: 'managed', label: 'One that NightAgent makes', help: '' }] : [])
  ] as Array<{ kind: Draft['contextKind']; label: string; help: string }>;
</script>

{#if project.managed}<div><p class="label">Folder</p><p class="mt-1 break-all font-mono">{project.path}</p><p class="help">NightAgent made this folder, so it cannot be changed.</p>{#if problems.path}<p class="mt-1 text-xs text-bad" role="alert">{problems.path}</p>{/if}</div>
{:else}<ProjectField id="edit-project-path" label="Folder" mono placeholder="/srv/work/shop" help="The full path. It must exist." value={draft.path} error={problems.path ?? ''} onchange={text('path', 'path')}><button type="button" class="btn shrink-0" on:click={onpick}>Choose…</button></ProjectField>{/if}
<ProjectField id="edit-project-name" label="Name" placeholder="Web shop" value={draft.name} error={problems.name ?? ''} onchange={text('name', 'name')} />
<div><p class="label">ID</p><p class="mt-1 font-mono">{project.id}</p><p class="help">It cannot change.</p></div>
<ProjectField id="edit-project-description" label="Description, optional" multiline placeholder="What is this, who uses it, and what must never happen?" help="It is not added to prompts." value={draft.description} error={problems.description ?? ''} onchange={text('description', 'description')} />

<fieldset class="min-w-0"><legend class="label">Decisions</legend>
  <p class="mt-1 font-semibold">When you are asked about a prompt</p>
  {#each TIERS as tier}<label class="choice mt-2"><input type="radio" name="project-decisions" checked={draft.decisions === tier.id} data-problem={!!problems.decisions} on:change={() => onchange({ decisions: tier.id }, 'decisions')}><span>{tier.label} <span class="block text-xs text-muted">{tier.text}</span></span></label>{/each}
  <p class="help mt-2">For the questions step that comes later. {decisionsNote}</p>
  {#if problems.decisions}<p class="mt-1 text-xs text-bad" role="alert">{problems.decisions}</p>{/if}
</fieldset>

<fieldset class="min-w-0"><legend class="label">Context folder</legend>
  <p class="help">Reference files for prompts in this project. The shared context folder stays beside it.</p>
  {#each contexts as option}<label class="choice mt-2"><input type="radio" name="project-context" checked={draft.contextKind === option.kind} data-problem={!!problems.context && draft.contextKind !== 'folder'} on:change={() => onchange({ contextKind: option.kind }, 'context')}><span>{option.label}{#if option.help} <span class="block text-xs text-muted">{option.help}</span>{/if}</span></label>{/each}
  {#if draft.contextKind === 'folder'}<div class="mt-3"><ProjectField id="edit-project-context" label="Context folder path" mono placeholder="docs/agent" value={draft.contextPath} error={problems.context ?? ''} onchange={text('contextPath', 'context')} /></div>
  {:else if problems.context}<p class="mt-1 text-xs text-bad" role="alert">{problems.context}</p>{/if}
</fieldset>

<fieldset class="min-w-0 space-y-4"><legend class="label">Defaults for prompts here</legend>
  <p class="help">A prompt's own model, time limit and retries win. Empty uses Settings.</p>
  <ProjectField id="edit-project-model" label="Model" placeholder="As in Settings" value={draft.model} error={problems.model ?? ''} onchange={text('model', 'model')} />
  <ProjectField id="edit-project-timeout" label="Time limit" mono placeholder="As in Settings" help="For example 45m or 1h30m." value={draft.timeout} error={problems.timeout ?? ''} onchange={text('timeout', 'timeout')} />
  <ProjectField id="edit-project-retries" label="Retries" mono inputmode="numeric" placeholder="As in Settings" value={draft.retries} error={problems.retries ?? ''} onchange={text('retries', 'retries')} />
  <ProjectField id="edit-project-flags" label="Extra flags" mono multiline help={splits ? 'One per line. Added after those of Settings and before those of a prompt. A stored flag here is empty or has a line break: a change of this field makes each line a flag of its own.' : 'One per line. Added after those of Settings and before those of a prompt.'} value={draft.flags} error={problems.flags ?? ''} onchange={text('flags', 'flags')} />
</fieldset>

<div class="flex items-center justify-between gap-3"><div><p>One prompt at a time in this folder</p><p class="help">A second prompt waits until the first one has ended, also in a folder inside or around this one.</p></div><Switch label="One prompt at a time in this folder" checked={draft.one} onchange={(on) => onchange({ one: on }, 'one')} /></div>
{#if project.managed}<TemporaryFields id="edit-project-temporary" on={draft.temporary} days={draft.days} {warn} error={problems.temporary ?? ''} ontoggle={ontemporary} ondays={text('days', 'temporary')} />{/if}
