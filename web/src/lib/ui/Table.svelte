<script lang="ts">
  export let label: string;
  export let columns: string[] = [];
  export let rows: Array<Array<string | number>> = [];
</script>

<div class="overflow-x-auto">
  <table class="tbl" aria-label={label}>
    <thead><tr>{#each columns as column}<th scope="col">{column}</th>{/each}</tr></thead>
    <tbody>
      {#each rows as row}
        <tr>{#each row as cell}<td>{cell}</td>{/each}</tr>
      {/each}
      <slot />
    </tbody>
  </table>
</div>
