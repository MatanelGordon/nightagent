<script lang="ts">
  // The state of a step: its dot with the words where it stands, or with the one word of its state.
  import { flowStates } from './states';
  import type { ChainNode } from './types';

  export let node: ChainNode;
  let classes = 'st';
  export { classes as class };
</script>

<span class={classes} title={node.standing}><i class={`dot ${flowStates[node.state].dot}`} aria-hidden="true"></i><span class="min-w-0 truncate">{node.standing ?? flowStates[node.state].word}</span></span>
