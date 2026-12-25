<script lang="ts">
  import type { QueryResult } from '../engine';

  export let result: QueryResult;
  export let sql = '';
  export let onopenrow: (id: number) => void = () => undefined;

  $: idColumn = /^\s*explain\b/i.test(sql.replace(/^(\s*(--[^\n]*(\n|$)|\/\*[\s\S]*?(\*\/|$)))*\s*/, '')) ? -1 : result.columns.indexOf('id');

  function text(value: unknown): string {
    if (value === null || value === undefined) return 'NULL';
    if (value instanceof Uint8Array) {
      const shown = [...value.subarray(0, 64)].map(byte => byte.toString(16).padStart(2, '0')).join('');
      return `x'${shown}${value.length > 64 ? '…' : ''}'`;
    }
    return String(value);
  }

  function rowID(values: unknown[]): number | null {
    const value = values[idColumn];
    return idColumn >= 0 && Number.isInteger(value) ? Number(value) : null;
  }

  function move(event: KeyboardEvent, index: number, id: number | null) {
    if (id === null || event.altKey || event.ctrlKey || event.metaKey) return;
    const rows = (event.currentTarget as HTMLElement).parentElement?.querySelectorAll<HTMLTableRowElement>('tr[data-id]');
    if (!rows?.length) return;
    let target = index;
    if (event.key === 'ArrowDown') target = Math.min(rows.length - 1, index + 1);
    else if (event.key === 'ArrowUp') target = Math.max(0, index - 1);
    else if (event.key === 'Home') target = 0;
    else if (event.key === 'End') target = rows.length - 1;
    else if (event.key === 'Enter' || event.key === ' ') { event.preventDefault(); onopenrow(id); return; }
    else return;
    event.preventDefault();
    rows.forEach(row => { row.tabIndex = -1; });
    rows[target].tabIndex = 0;
    rows[target].focus();
  }
</script>

{#if result.columns.length}
  <div class="logs-sql-table -mx-4 max-h-[60vh] overflow-auto tab:mx-0 tab:rounded-panel tab:border tab:border-line" role="region" aria-label="Query result">
    <table class="tbl min-w-full font-mono text-[12px]" aria-label={idColumn >= 0 ? 'Result. Enter opens a row in the list' : 'Result of the query'}>
      <thead class="sticky top-0 bg-ink-800 [&_th]:font-mono [&_th]:normal-case [&_th]:tracking-normal">
        <tr>{#each result.columns as column}<th scope="col">{column}</th>{/each}</tr>
      </thead>
      <tbody>
        {#each result.rows as values, index}
          {@const id = rowID(values)}
          <tr data-id={id ?? undefined} tabindex={id !== null ? (index === 0 ? 0 : -1) : undefined} on:click={() => id !== null && onopenrow(id)} on:keydown={(event) => move(event, index, id)}>
            {#each values as value}<td class:text-right={typeof value === 'number'} class:text-faint={value === null || value === undefined} class:italic={value === null || value === undefined}>{text(value)}</td>{/each}
          </tr>
        {/each}
      </tbody>
    </table>
  </div>
{:else}
  <p class="py-8 text-center text-muted">The query returned no columns.</p>
{/if}
