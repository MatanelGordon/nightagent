<script lang="ts">
  // For the tests: a page that draws the cells of the table itself.
  import Table from './Table.svelte';

  export let rows: string[][] = [];
  export let onrowclick: (index: number) => void = () => undefined;
</script>

<Table label="Runs" columns={['Run', 'State']} {rows} {onrowclick}>
  <svelte:fragment slot="empty"><p role="status">Nothing here</p></svelte:fragment>
  <svelte:fragment slot="cell" let:cell>Cell {cell}</svelte:fragment>
</Table>
