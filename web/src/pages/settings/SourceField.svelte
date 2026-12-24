<script lang="ts">
  import { tick } from 'svelte';
  import { SOURCE_SECRET_MASK, type SourceField } from '../../lib/sources';

  export let field: SourceField;
  export let value: string | number | boolean = '';
  // saved: the service keeps a value of this key that it does not show.
  export let saved = false;
  export let cleared = false;
  export let variable = '';
  export let error = '';
  export let onchange: (value: string | number | boolean, clear?: boolean) => void;

  let root: HTMLElement;
  $: id = `source-field-${field.key}`;
  $: locked = variable !== '';
  $: help = locked ? '' : field.help;
  $: described = [error && `${id}-error`, (help || locked) && `${id}-help`].filter(Boolean).join(' ') || undefined;

  // The control that was pressed goes away, so the one in its place gets the focus.
  async function setKey(next: string, clear = false) {
    onchange(next, clear);
    await tick();
    root.querySelector<HTMLElement>('input, button')?.focus();
  }
</script>

<div bind:this={root} class={`min-w-0 ${field.secret || field.key === 'path' || field.key === 'endpoint' ? 'tab:col-span-2' : ''}`}>
  <label class="label" for={id}>{field.label}{#if !field.required && !field.secret}{' '}<span class="font-normal text-faint">optional</span>{/if}</label>
  {#if field.secret && (locked || value === SOURCE_SECRET_MASK)}
    <div class="mt-1 flex min-h-8 min-w-0 flex-wrap items-center gap-2"><span class="font-mono text-muted">{SOURCE_SECRET_MASK}</span><span class="text-[11px] text-faint">Set</span>
      {#if !locked}<button {id} type="button" class="btn ml-auto" aria-label={`Replace ${field.label}`} aria-describedby={described} data-problem={!!error} on:click={() => setKey('')}>Replace</button><button type="button" class="btn-quiet" aria-label={`Clear ${field.label}`} on:click={() => setKey('', true)}>Clear</button>{/if}
    </div>
  {:else if field.secret && cleared}
    <div class="mt-1 flex min-h-8 items-center gap-2"><span class="flex-1 text-warn">Cleared when you save</span><button {id} type="button" class="btn-quiet" aria-label={`Undo clearing ${field.label}`} on:click={() => setKey(SOURCE_SECRET_MASK)}>Undo</button></div>
  {:else if field.choices}
    <select {id} class="input mt-1" aria-label={field.label} aria-invalid={!!error} aria-describedby={described} data-problem={!!error} value={String(value)} disabled={locked} on:change={(event) => onchange(event.currentTarget.value)}>{#each field.choices as choice}<option value={choice}>{choice}</option>{/each}</select>
  {:else if field.type === 'boolean'}
    <input {id} class="mt-2 size-5" aria-label={field.label} aria-invalid={!!error} aria-describedby={described} data-problem={!!error} type="checkbox" checked={value === true} disabled={locked} on:change={(event) => onchange(event.currentTarget.checked)}>
  {:else}
    <div class="mt-1 flex items-center gap-2">
      <input {id} class="input min-w-0 flex-1 font-mono" aria-label={field.label} type={field.secret ? 'password' : field.type === 'number' ? 'number' : 'text'} autocomplete={field.secret ? 'new-password' : 'off'} placeholder={field.secret && saved ? 'New value' : undefined} value={String(value)} disabled={locked} aria-invalid={!!error} aria-describedby={described} data-problem={!!error} on:input={(event) => onchange(field.type === 'number' ? Number(event.currentTarget.value) : event.currentTarget.value)}>
      {#if field.secret && saved}<button type="button" class="btn-quiet flex-none" on:click={() => setKey(SOURCE_SECRET_MASK)}>Keep the old one</button>{/if}
    </div>
  {/if}
  {#if error}<p id={`${id}-error`} class="help mt-1 text-bad">{error}</p>{/if}
  {#if locked}<p id={`${id}-help`} class="help mt-1">Locked · Environment · <span class="break-all font-mono">{variable}</span></p>{:else if help}<p id={`${id}-help`} class="help mt-1">{help}</p>{/if}
</div>
