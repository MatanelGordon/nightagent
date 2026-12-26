<script lang="ts">
  // The name of a step: a link to its page, a button that opens it on this page, or plain text.
  import type { ChainNode } from './types';

  export let node: ChainNode;
  // name is the accessible name where the label alone says too little.
  export let name: string | undefined = undefined;
  export let onopen: (id: string) => void = () => undefined;
  let classes = '';
  export { classes as class };
</script>

{#if node.href}<a href={node.href} class={`${classes} text-fg hover:text-accent`} aria-label={name}>{node.label}</a>
{:else if node.opens}<button type="button" class={`${classes} text-left text-fg hover:text-accent`} aria-label={`Details ${node.label}`} on:click={() => onopen(node.id)}>{node.label}</button>
{:else}<span class={classes} aria-label={name}>{node.label}</span>{/if}
