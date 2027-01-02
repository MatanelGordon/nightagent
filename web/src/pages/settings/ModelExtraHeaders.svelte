<script lang="ts">
  import { tick } from 'svelte';
  import { MODEL_SECRET_MASK } from '../../lib/models';
  import { headerRows, type HeaderRow } from './model-extras';

  type Field = { key: string; label: string; help: string };

  export let field: Field;
  // value: the rows that are typed, or the object of the service before the first change.
  export let value: unknown = {};
  export let variable = '';
  export let error = '';
  export let onchange: (rows: HeaderRow[]) => void;

  let root: HTMLElement;
  let shown: Record<number, boolean> = {};
  $: id = `model-field-${field.key}`;
  $: rows = headerRows(value);
  $: described = [error && `${id}-error`, `${id}-help`].join(' ');
  const label = (row: HeaderRow, index: number) => row.name.trim() || `header ${index + 1}`;

  const put = (next: HeaderRow[]) => onchange(next);
  const edit = (index: number, part: Partial<HeaderRow>) => put(rows.map((row, at) => (at === index ? { ...row, ...part } : row)));
  async function add() {
    const next = Math.max(-1, ...rows.map((row) => row.id)) + 1;
    put([...rows, { id: next, name: '', value: '', old: false }]);
    await tick();
    root.querySelector<HTMLElement>(`[data-row="${next}"] [data-name]`)?.focus();
  }
  async function remove(index: number) {
    const left = rows.filter((_, at) => at !== index);
    put(left);
    await tick();
    const target = left[Math.min(index, left.length - 1)];
    (target ? root.querySelector<HTMLElement>(`[data-row="${target.id}"] [data-remove]`) : root.querySelector<HTMLElement>('[data-add]'))?.focus();
  }
  async function replace(index: number, text: string) {
    edit(index, { value: text });
    await tick();
    root.querySelector<HTMLElement>(`[data-row="${rows[index].id}"] ${text === MODEL_SECRET_MASK ? '[data-replace]' : '[data-value]'}`)?.focus();
  }
</script>

<div bind:this={root} data-field={field.key} class="min-w-0 tab:col-span-2">
  <p class="label" id={`${id}-title`}>{field.label}</p>
  {#if variable}
    <ul class="mt-1 min-w-0 space-y-1" aria-labelledby={`${id}-title`}>{#each rows as row (row.id)}<li class="flex min-w-0 flex-wrap items-center gap-2"><span class="break-all font-mono">{row.name}</span><span class="text-xs text-faint">Set</span></li>{/each}</ul>
    <p id={`${id}-help`} class="help mt-1">Set by <span class="break-all font-mono">{variable}</span></p>
  {:else}
    <ul class="mt-1 min-w-0 space-y-3" aria-labelledby={`${id}-title`}>
      {#each rows as row, index (row.id)}
        <li data-row={row.id} class="min-w-0 space-y-2 rounded-ctl border border-line p-2">
          {#if row.old}
            <div class="flex min-w-0 flex-wrap items-center gap-2"><span class="min-w-0 break-all font-mono">{row.name}</span>{#if row.value === MODEL_SECRET_MASK}<span class="font-mono text-muted">{MODEL_SECRET_MASK}</span><span class="text-xs text-faint">Set</span><button type="button" data-replace class="btn ml-auto" aria-label={`Replace ${label(row, index)}`} aria-describedby={described} on:click={() => replace(index, '')}>Replace</button>{/if}<button type="button" data-remove class="btn-quiet" aria-label={`Remove ${label(row, index)}`} on:click={() => remove(index)}>Remove</button></div>
          {:else}
            <input data-name class="input font-mono" aria-label={`Name of header ${index + 1}`} aria-invalid={!!error} aria-describedby={described} autocomplete="off" autocapitalize="off" spellcheck="false" value={row.name} on:input={(event) => edit(index, { name: event.currentTarget.value })}>
          {/if}
          {#if !row.old || row.value !== MODEL_SECRET_MASK}
            <div class="flex min-w-0 flex-wrap items-center gap-2">
              <input data-value class="input min-w-0 flex-1 font-mono" aria-label={`Value of ${label(row, index)}`} aria-invalid={!!error} aria-describedby={described} type={shown[row.id] ? 'text' : 'password'} autocomplete="new-password" autocapitalize="off" spellcheck="false" placeholder={row.old ? 'New value' : undefined} value={row.value} on:input={(event) => edit(index, { value: event.currentTarget.value })}>
              <button type="button" class="btn-quiet flex-none" aria-label={`${shown[row.id] ? 'Hide' : 'Show'} the value of ${label(row, index)}`} aria-pressed={!!shown[row.id]} on:click={() => shown = { ...shown, [row.id]: !shown[row.id] }}>{shown[row.id] ? 'Hide' : 'Show'}</button>
              {#if row.old}<button type="button" class="btn-quiet flex-none" aria-label={`Keep the old value of ${label(row, index)}`} on:click={() => replace(index, MODEL_SECRET_MASK)}>Keep the old one</button>{/if}
              <button type="button" data-remove class="btn-quiet flex-none" aria-label={`Remove ${label(row, index)}`} on:click={() => remove(index)}>Remove</button>
            </div>
          {/if}
        </li>
      {/each}
    </ul>
    <div class="mt-2"><button type="button" data-add data-problem={!!error} class="btn" on:click={add}>Add a header</button></div>
    {#if error}<p id={`${id}-error`} class="help mt-1 text-bad">{error}</p>{/if}
    <p id={`${id}-help`} class="help mt-1">{field.help} A header named Authorization replaces the one made from the token. Values are kept secret like the token.</p>
  {/if}
</div>
