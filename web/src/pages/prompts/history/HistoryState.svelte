<script lang="ts">
  import { flowStates } from '../../../lib/flow/states';
  import { stepState } from '../../../lib/timeline/run-data';
  import { words } from '../../../lib/words';
  import Status from '../../../lib/ui/Status.svelte';

  // A step of the history also says why it waits and that it never started.
  const own: Record<string, string> = { waiting_for_budget: words.usageLimitWait, not_started: 'Not started' };

  export let state: string;
</script>

<Status live="off" state={stepState(state)} label={own[state] ?? (state in flowStates ? '' : state || 'Unknown')} />
