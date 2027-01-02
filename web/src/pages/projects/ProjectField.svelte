<script lang="ts">
  // A labelled field of the sheet for a new project: its help and its error stand under it.
  export let id: string;
  export let label: string;
  export let value = '';
  export let placeholder = '';
  export let help = '';
  export let error = '';
  export let mono = false;
  export let multiline = false;
  export let inputmode: 'numeric' | undefined = undefined;
  export let onchange: (value: string) => void;

  $: describedby = [help ? `${id}-help` : '', error ? `${id}-error` : ''].filter(Boolean).join(' ') || undefined;
</script>

<div class="min-w-0">
  <label class="label block" for={id}>{label}</label>
  <div class="mt-1 flex min-w-0 items-center gap-2">
    {#if multiline}<textarea {id} class="input h-auto min-h-24 py-2" class:font-mono={mono} rows="3" {placeholder} {value} aria-invalid={error ? true : undefined} aria-describedby={describedby} data-problem={!!error} on:input={(event) => onchange(event.currentTarget.value)}></textarea>
    {:else}<input {id} class="input min-w-0" class:font-mono={mono} autocomplete="off" {inputmode} {placeholder} {value} aria-invalid={error ? true : undefined} aria-describedby={describedby} data-problem={!!error} on:input={(event) => onchange(event.currentTarget.value)}>{/if}
    <slot />
  </div>
  {#if help}<p class="help mt-1" id={`${id}-help`}>{help}</p>{/if}
  {#if error}<p class="mt-1 text-xs text-bad" id={`${id}-error`} role="alert">{error}</p>{/if}
</div>
