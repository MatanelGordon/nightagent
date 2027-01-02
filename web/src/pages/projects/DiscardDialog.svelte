<script lang="ts">
  import Dialog from '../../lib/ui/Dialog.svelte';

  // What was not saved, said in the words of the sheet.
  export let text: string;
  export let onkeep: () => void;
  export let ondiscard: () => void;
</script>

<Dialog title="Discard what you typed?" onclose={onkeep}><p class="mt-2 text-muted">{text}</p><svelte:fragment slot="actions"><button type="button" class="btn" data-autofocus on:click={onkeep}>Keep editing</button><button type="button" class="btn-danger" on:click={ondiscard}>Discard</button></svelte:fragment></Dialog>
