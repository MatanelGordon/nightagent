<script lang="ts">
  import type { StepProject } from '../../lib/timeline/run-data';
  import { projectLabel } from './project-chip';

  export let projects: StepProject[] = [];

  $: label = projectLabel(projects);
</script>

<!-- A long name is cut, never the count after it. The name has a width of its own, because a table cell grows with it:
     a smaller one below 360 px, where the first column of the Runs list has no limit. -->
{#if label}
  <span class="mt-1 flex w-fit max-w-full min-w-0 items-center rounded-full border border-line px-2 py-px text-xs text-faint" title={label.title} data-project-chip><span class="sr-only">{'Project '}</span><span class="max-w-56 truncate max-[359px]:max-w-[35vw]">{label.name}</span>{#if label.others}<span class="flex-none whitespace-pre">{label.others}</span>{/if}</span>
{/if}
