<script lang="ts">
  // Simple has one set of hours. Going back to it from several rows asks which row it keeps, and names the others.
  import { rowText, rowsText } from '../../lib/runs/hours';
  import Dialog from '../../lib/ui/Dialog.svelte';

  /** The rows in the exact form. */
  export let rows: string[];
  export let onclose: () => void;
  export let onchoose: (index: number) => void;

  let kept = 0;
</script>

<Dialog title="Switch to Simple?" {onclose}>
  <p class="mt-2 text-muted">Simple has the same hours on every chosen day. Choose the hours it keeps.</p>
  <div role="radiogroup" aria-label="Hours to keep" class="mt-2">
    {#each rows as row, index}
      <label class="choice cursor-pointer py-1.5 max-tab:min-h-11 max-tab:py-3"><input type="radio" name="hours-to-keep" checked={kept === index} on:change={() => kept = index}><span class="min-w-0 break-words">{rowText(row)}</span></label>
    {/each}
  </div>
  <p class="mt-2 break-words" data-lost aria-live="polite">Removed when you save: {rowsText(rows.filter((_, index) => index !== kept))}.</p>
  <svelte:fragment slot="actions"><button type="button" class="btn-quiet max-tab:min-h-11" data-autofocus on:click={onclose}>Stay in Advanced</button><button type="button" class="btn max-tab:min-h-11" on:click={() => onchoose(kept)}>Switch to Simple</button></svelte:fragment>
</Dialog>
