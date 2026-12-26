<script lang="ts">
  import Empty from './Empty.svelte';

  export let label: string;
  export let columns: string[] = [];
  export let rows: Array<Array<string | number>> = [];
  // keys: what each row is, such as a run's ID, in the order of rows. The selection holds keys, so it stays on
  // the same rows when the list changes. Without keys a row is its place.
  export let keys: Array<string | number> = [];
  export let selected: Array<string | number> = [];
  export let onselect: ((selected: Array<string | number>) => void) | undefined = undefined;
  export let onrowclick: ((index: number) => void) | undefined = undefined;
  export let loading = false;
  export let error = '';

  $: keyOf = (index: number) => keys[index] ?? index;
  $: all = rows.length > 0 && rows.every((_, index) => selected.includes(keyOf(index)));
  $: partial = !all && rows.some((_, index) => selected.includes(keyOf(index)));

  function toggle(key: string | number) {
    onselect?.(selected.includes(key) ? selected.filter(value => value !== key) : [...selected, key]);
  }

  function clickRow(event: MouseEvent, index: number) {
    if (!(event.target instanceof Element) || !event.target.closest('a,button,input,select,textarea,label')) onrowclick?.(index);
  }
</script>

{#if loading}
  <slot name="loading"><Empty title="Loading…" state="loading" /></slot>
{:else if error}
  <slot name="error"><Empty title={error} state="error" /></slot>
{:else if !rows.length}
  <slot name="empty"><Empty title="No items" /></slot>
{:else}
  <div class="overflow-auto tab:max-h-[70vh]">
    <!-- svelte-ignore a11y_no_redundant_roles (CSS cards need explicit table semantics.) -->
    <table class="tbl card-table" aria-label={label} role="table">
      <!-- svelte-ignore a11y_no_redundant_roles -->
      <thead role="rowgroup">
        <!-- svelte-ignore a11y_no_redundant_roles -->
        <tr role="row">
        {#if onselect}<!-- svelte-ignore a11y_no_redundant_roles --><th scope="col" role="columnheader"><label class="inline-flex min-h-7 min-w-7 items-center justify-center max-[800px]:min-h-11 max-[800px]:min-w-11"><input type="checkbox" aria-label="Select all" checked={all} indeterminate={partial} on:change={() => onselect?.(all ? [] : rows.map((_, index) => keyOf(index)))}></label></th>{/if}
        {#each columns as column}<!-- svelte-ignore a11y_no_redundant_roles --><th scope="col" role="columnheader">{column}</th>{/each}
        </tr>
      </thead>
      <!-- svelte-ignore a11y_no_redundant_roles -->
      <tbody role="rowgroup">
        {#each rows as row, index (keyOf(index))}
          <!-- svelte-ignore a11y_no_redundant_roles a11y_click_events_have_key_events a11y_no_noninteractive_element_interactions (The first cell has the keyboard action.) -->
          <tr role="row" aria-selected={onselect ? selected.includes(keyOf(index)) : undefined} class:cursor-pointer={onrowclick} on:click={(event) => clickRow(event, index)}>
            {#if onselect}<!-- svelte-ignore a11y_no_redundant_roles --><td role="cell"><label class="inline-flex min-h-7 min-w-7 items-center justify-center max-[800px]:min-h-11 max-[800px]:min-w-11"><input type="checkbox" aria-label={`Select ${row[0]}`} checked={selected.includes(keyOf(index))} on:change={() => toggle(keyOf(index))}></label></td>{/if}
            {#each row as cell, column}
              <!-- svelte-ignore a11y_no_redundant_roles -->
              <td role="cell" data-column={columns[column]}>
                <!-- The first cell opens the row from the keyboard, whoever draws it. -->
                {#if column === 0 && onrowclick}<button type="button" class="min-h-7 w-full text-left text-link hover:underline max-[800px]:min-h-11" on:click={() => onrowclick?.(index)}><slot name="cell" {cell} {row} {column} {index}>{cell}</slot></button>
                {:else}<slot name="cell" {cell} {row} {column} {index}>{cell}</slot>{/if}
              </td>
            {/each}
          </tr>
        {/each}
      </tbody>
    </table>
  </div>
{/if}
