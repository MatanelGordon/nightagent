<script lang="ts">
  import { flowStates } from '../../../lib/flow/states';

  // A step of the history also says why it waits and that it never started.
  const states: Record<string, { word: string; dot: string }> = {
    ...flowStates,
    waiting_for_budget: { word: 'Waiting for budget', dot: flowStates.waiting.dot },
    not_started: { word: 'Not started', dot: flowStates.skipped.dot }
  };

  export let state: string;
  $: shown = states[state] || { word: state || 'Unknown', dot: 'bg-faint' };
</script>

<span class="st"><i class={`dot ${shown.dot}`} aria-hidden="true"></i>{shown.word}</span>
