<script context="module" lang="ts">
  // The look of a filter button. A control of the same row that is not a select wears it too.
  export const pickLook = 'relative inline-flex h-control max-w-[11rem] flex-none items-center gap-1.5 rounded-ctl border border-line-strong bg-ink-950 pl-2.5 pr-[10px] text-sm font-medium text-muted hover:text-fg max-[800px]:h-11 has-[:focus-visible]:outline-2 has-[:focus-visible]:outline-offset-2 has-[:focus-visible]:outline-focus has-[:disabled]:opacity-50 data-[set]:min-w-[3.5rem] data-[set]:shrink-[20] data-[set]:border-accent/50 data-[set]:bg-accent/10 data-[set]:text-fg max-[800px]:w-full max-[800px]:max-w-none max-[800px]:justify-between';
</script>

<script lang="ts">
  import Icon from './Icon.svelte';

  export let label: string;
  export let all: string;
  export let value = '';
  export let options: { value: string; label: string; count?: number }[] = [];
  export let onchange: (value: string) => void = () => undefined;

  $: chosen = options.find((option) => option.value === value);
</script>

<!-- A button as wide as what it shows. The real select lies over it, unseen, so the phone's picker and the keyboard work as always. -->
<span data-pick data-set={value ? '' : undefined} class={pickLook}>
  <span class="min-w-0 truncate" aria-hidden="true">{chosen?.label ?? label}</span><Icon name="chevron" size="text-muted" />
  <select {...$$restProps} aria-label={label} {value} disabled={!options.length} class="absolute inset-0 size-full cursor-pointer appearance-none opacity-0 disabled:cursor-not-allowed" on:change={(event) => onchange(event.currentTarget.value)}>
    <option value="">{all}</option>
    {#each options as option (option.value)}<option value={option.value}>{option.label}{option.count === undefined ? '' : ` (${option.count.toLocaleString('en-US')})`}</option>{/each}
  </select>
</span>
