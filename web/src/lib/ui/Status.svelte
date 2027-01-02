<script lang="ts">
  import { flowStates as states } from '../flow/states';
  import Icon from './Icon.svelte';
  import type { FlowState } from '../flow/types';

  export let state: FlowState;
  // label: words that say more than the one word of the state, such as where a step stands. They take its place.
  export let label = '';
  // help: hover text that explains the words. Without it the words themselves are shown, as they may be cut off.
  export let help = '';
  export let detail = '';
  // whole: long words go on over more lines instead of being cut off.
  export let whole = false;
  export let live: 'off' | 'polite' | 'assertive' = 'polite';
  let classes = '';
  export { classes as class };
</script>

<span class={`st rounded-full px-2 py-0.5 font-medium ${states[state].pill} ${classes}`} role="status" aria-live={live} title={help || label || undefined}>
  <Icon name={states[state].icon} size="size-3.5" />
  <span class={`min-w-0 ${whole ? 'whitespace-normal [overflow-wrap:anywhere]' : 'truncate'}`}>{label || states[state].word}{#if detail}{' · '}{detail}{/if}</span>
</span>
