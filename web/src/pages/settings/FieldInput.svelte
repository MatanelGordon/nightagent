<script lang="ts">
  import { tick } from 'svelte';

  type Field = {
    key: string; label: string; help: string; type: string; choices?: string[];
    secret?: boolean; required?: boolean; unit?: string;
  };

  export let field: Field;
  export let value: string | number | boolean = '';
  export let secretMask = '••••••••';
  // saved: the service keeps a value of this key that it does not show.
  export let saved = false;
  export let cleared = false;
  export let variable = '';
  export let error = '';
  export let onchange: (value: string | number | boolean, clear?: boolean) => void;

  let root: HTMLElement;
  $: id = `settings-field-${field.key}`;
  $: locked = variable !== '';
  $: help = locked ? '' : field.help;
  $: described = [field.unit && `${id}-unit`, error && `${id}-error`, (help || locked) && `${id}-help`].filter(Boolean).join(' ') || undefined;

  async function setSecret(next: string, clear = false) {
    onchange(next, clear);
    await tick();
    root.querySelector<HTMLElement>('input, button')?.focus();
  }
</script>

<div bind:this={root} data-field={field.key} class={`min-w-0 ${field.secret || field.key === 'path' || field.key === 'endpoint' || field.key === 'url' ? 'tab:col-span-2' : ''}`}>
  <label class="label" for={id}>{field.label}{#if !field.required && !field.secret}{' '}<span class="font-normal text-faint">optional</span>{/if}</label>
  {#if field.secret && (locked || value === secretMask)}
    <div class="mt-1 flex min-h-8 min-w-0 flex-wrap items-center gap-2"><span class="font-mono text-muted">{secretMask}</span><span class="text-xs text-faint">Set</span>
      {#if !locked}<button {id} type="button" class="btn ml-auto" aria-label={`Replace ${field.label}`} aria-describedby={described} data-problem={!!error} on:click={() => setSecret('')}>Replace</button><button type="button" class="btn-quiet" aria-label={`Clear ${field.label}`} on:click={() => setSecret('', true)}>Clear</button>{/if}
    </div>
  {:else if field.secret && cleared}
    <div class="mt-1 flex min-h-8 items-center gap-2"><span class="flex-1 text-warn">Cleared when you save</span><button {id} type="button" class="btn-quiet" aria-label={`Undo clearing ${field.label}`} on:click={() => setSecret(secretMask)}>Undo</button></div>
  {:else if field.choices}
    <select {id} class="input mt-1" aria-label={field.label} aria-invalid={!!error} aria-describedby={described} data-problem={!!error} value={String(value)} disabled={locked} on:change={(event) => onchange(event.currentTarget.value)}>{#each field.choices as choice}<option value={choice}>{choice || 'Provider default'}</option>{/each}</select>
  {:else if field.type === 'boolean'}
    <input {id} class="mt-2 size-5" aria-label={field.label} aria-invalid={!!error} aria-describedby={described} data-problem={!!error} type="checkbox" checked={value === true} disabled={locked} on:change={(event) => onchange(event.currentTarget.checked)}>
  {:else}
    <div class="mt-1 flex items-center gap-2">
      <input {id} class="input min-w-0 flex-1 font-mono" aria-label={field.label} type={field.secret ? 'password' : field.type === 'number' || field.type === 'decimal' ? 'number' : 'text'} step={field.type === 'decimal' ? 'any' : undefined} autocomplete={field.secret ? 'new-password' : 'off'} placeholder={field.secret && saved ? 'New value' : undefined} value={String(value)} disabled={locked} aria-invalid={!!error} aria-describedby={described} data-problem={!!error} on:input={(event) => onchange(event.currentTarget.value)}>
      {#if field.unit}<span id={`${id}-unit`} data-unit class="flex-none text-sm text-muted">{field.unit}</span>{/if}
      {#if field.secret && saved}<button type="button" class="btn-quiet flex-none" on:click={() => setSecret(secretMask)}>Keep the old one</button>{/if}
    </div>
  {/if}
  {#if error}<p id={`${id}-error`} class="help mt-1 text-bad">{error}</p>{/if}
  {#if locked}<p id={`${id}-help`} class="help mt-1">Set by <span class="break-all font-mono">{variable}</span></p>{:else if help}<p id={`${id}-help`} class="help mt-1">{help}</p>{/if}
</div>
