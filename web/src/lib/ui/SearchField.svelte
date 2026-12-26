<script lang="ts">
  import Icon from './Icon.svelte';

  export let value = '';
  export let label: string;
  export let placeholder = '';
  let className = '';
  export { className as class };
</script>

<label class={`relative block ${className}`}>
  <span class="sr-only">{label}</span>
  <span class="pointer-events-none absolute inset-y-0 left-2.5 grid place-items-center text-faint"><Icon name="search" /></span>
  <input class="input pl-8" type="search" {placeholder} bind:value on:change />
</label>
