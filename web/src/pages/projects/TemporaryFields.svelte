<script lang="ts">
  import Switch from '../../lib/ui/Switch.svelte';
  import ProjectField from './ProjectField.svelte';
  import { temporaryHelp, warnWords } from './project-form';

  // The switch "Temporary project" and, while it is on, the days without activity. The sheet keeps the state.
  export let id: string;
  export let on: boolean;
  export let days: string;
  export let warn: number;
  export let error = '';
  export let ontoggle: (on: boolean) => void;
  export let ondays: (days: string) => void;
</script>

<div class="min-w-0">
  <div class="flex items-center justify-between gap-3"><div><p>Temporary project</p><p class="help">{temporaryHelp}</p></div><Switch {id} label="Temporary project" checked={on} data-problem={!!error && !on} onchange={ontoggle} /></div>
  {#if on}<div class="mt-3"><ProjectField id={`${id}-days`} label="Days without activity" mono inputmode="numeric" help={warnWords(warn)} value={days} {error} onchange={ondays} /></div>
  {:else if error}<p class="mt-1 text-xs text-bad" role="alert">{error}</p>{/if}
</div>
