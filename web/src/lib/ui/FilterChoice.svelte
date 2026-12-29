<script lang="ts" context="module">
  /** More choices than this are a list: a row of chips that breaks into lines no longer reads as one filter. */
  export const chipLimit = 5;
</script>

<script lang="ts">
  // One filter with one choice at a time: chips up to five choices, a list beyond.
  type Value = string | null;

  /** What the filter is, for the group of chips and for the list. */
  export let label: string;
  export let options: { value: Value; label: string }[];
  export let value: Value;
  export let onchange: (value: Value) => void;
  let className = '';
  export { className as class };

  $: chosen = options.findIndex((option) => option.value === value);
</script>

{#if options.length > chipLimit}
  <select class={`input w-auto max-w-full ${className}`} aria-label={label} value={chosen} on:change={(event) => onchange(options[Number(event.currentTarget.value)].value)}>
    <!-- A value that is not among the choices is still shown: a list with nothing chosen reads as no filter. -->
    {#if chosen < 0}<option value={-1} disabled>{value ?? ''}</option>{/if}
    {#each options as option, index}<option value={index}>{option.label}</option>{/each}
  </select>
{:else}
  <div class={`flex flex-wrap gap-1.5 ${className}`} role="group" aria-label={label}>
    {#if chosen < 0 && value !== null}<button type="button" class="chip max-w-full" aria-pressed="true" data-unlisted><span class="truncate">{value}</span></button>{/if}
    {#each options as option (option.value)}<button type="button" class="chip max-w-full" aria-pressed={option.value === value} on:click={() => onchange(option.value)}><span class="truncate">{option.label}</span></button>{/each}
  </div>
{/if}
