<script lang="ts">
  // The one Pick control of a step, in the graph and in its lists. A step that cannot be picked shows it disabled.
  import Icon from '../ui/Icon.svelte';
  import type { ChainNode } from './types';

  export let node: ChainNode;
  // chosen: the graph marks the step as chosen in its own way too.
  export let chosen = false;
  // mark: only its look, inside a row that is the button itself.
  export let mark = false;
  export let onpick: (id: string) => void = () => undefined;

  $: available = node.selectable === true;
  $: picked = available && (chosen || !!node.selected);
  $: look = `inline-flex h-8 shrink-0 items-center gap-1.5 rounded-ctl border px-3 text-[12.5px] font-medium ${picked
    ? 'border-accent bg-accent/15 text-accent'
    : available ? 'border-line-strong bg-ink-700 text-fg' : 'border-line text-faint'}`;
</script>

{#if mark}
  <span class={look} aria-hidden="true">{#if picked}<Icon name="check" />Picked{:else}Pick{/if}</span>
{:else}
  <button
    type="button"
    disabled={!available}
    class={`nodrag nopan relative z-10 mt-1 self-start max-tab:min-h-11 max-tab:px-4 disabled:cursor-not-allowed ${look} ${picked ? 'hover:bg-accent/25' : available ? 'hover:border-accent/60 hover:bg-ink-600' : ''}`}
    aria-pressed={available ? picked : undefined}
    aria-label={available ? node.pickLabel ?? `Select ${node.label}` : `${node.label} cannot be picked: only the last step of a chain can`}
    on:click={() => onpick(node.id)}
  >{#if picked}<Icon name="check" />Picked{:else}Pick{/if}</button>
{/if}
