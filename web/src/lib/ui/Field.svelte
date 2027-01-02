<script lang="ts">
  export let id: string;
  export let label: string;
  export let value = '';
  export let help = '';
  export let error = '';
  export let unit = '';
  export let maxlength: number | undefined = undefined;
  export let size: 'compact' | 'default' = 'default';
  export let type: 'text' | 'password' | 'number' | 'time' = 'text';
  export let disabled = false;
  export let readonly = false;
  export let mono = false;
  export let required = false;
  export let onchange: ((value: string) => void) | undefined = undefined;
</script>

<div class="field">
  <label class="label block" for={id}>{label}</label>
  <div class="mt-1 flex items-center gap-2">
    <input
      class="input min-w-0" class:font-mono={mono} class:control-compact={size === 'compact'}
      {id}
      {type}
      {value}
      {disabled}
      {readonly}
      {required}
      {maxlength}
      aria-invalid={error || $$slots.error ? true : undefined}
      aria-describedby={[unit || $$slots.unit ? `${id}-unit` : '', help || $$slots.help ? `${id}-help` : '', error || $$slots.error ? `${id}-error` : ''].filter(Boolean).join(' ') || undefined}
      on:input={(event) => onchange?.(event.currentTarget.value)}
      on:blur
    >
    {#if unit || $$slots.unit}<span id={`${id}-unit`} class="shrink-0 text-muted whitespace-nowrap"><slot name="unit">{unit}</slot></span>{/if}
  </div>
  {#if help || $$slots.help}<div class="help mt-1" id={`${id}-help`}><slot name="help">{help}</slot></div>{/if}
  {#if error || $$slots.error}<div class="mt-1 text-xs text-bad" id={`${id}-error`} role="alert"><slot name="error">{error}</slot></div>{/if}
</div>
