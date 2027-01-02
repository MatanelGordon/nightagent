<script lang="ts">
  // The project that a schedule works in, as a link. A problem of the project is said in red.
  import type { ScheduleSummary } from './api';

  export let project: ScheduleSummary['project'];
  export let label = false;
</script>

{#if project}
  {@const text = project.name || project.id}
  <a class="link relative z-10 block truncate" class:text-bad={!!project.problem} href={`#project/${encodeURIComponent(project.id)}`} title={project.problem || text}>{#if label}<span class="text-faint">Project: </span>{/if}{text}{#if project.problem}<span class="sr-only"> {project.problem}</span>{/if}</a>
{:else}<span class="text-faint">—</span>{/if}
