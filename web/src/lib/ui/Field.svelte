<script lang="ts">
  export let id: string;
  export let label: string;
  export let value = '';
  export let help = '';
  export let type: 'text' | 'password' | 'number' | 'time' = 'text';
  export let disabled = false;
  export let required = false;
  export let onchange: ((value: string) => void) | undefined = undefined;
</script>

<div class="field">
  <label class="label block" for={id}>{label}</label>
  <input
    class="input mt-1"
    {id}
    {type}
    {value}
    {disabled}
    {required}
    aria-describedby={help ? `${id}-help` : undefined}
    on:input={(event) => onchange?.(event.currentTarget.value)}
  >
  {#if help}<p class="help mt-1" id={`${id}-help`}>{help}</p>{/if}
</div>
