<script lang="ts">
  import Icon from './Icon.svelte';

  export let id: string;
  export let mode: 'rule' | 'display';
  export let value: string;
  export let zones: string[];
  export let deviceZone = Intl.DateTimeFormat().resolvedOptions().timeZone;
  export let time = '';
  export let onchange: (value: string) => void = () => undefined;
  let open = false;

  $: same = value === deviceZone;
  $: explanation = mode === 'display'
    ? (same ? `Times show in your device's zone, ${deviceZone}.` : `Times show in ${value}, instead of your device's zone, ${deviceZone}.`)
    : `Runs at ${time} in ${value}${same ? ', the same as your device.' : '.'}`;

  function keydown(event: KeyboardEvent) {
    if (event.key === 'Escape') open = false;
  }
</script>

<svelte:window on:keydown={keydown} />
<details class="relative inline-block align-middle" data-tz bind:open>
  <summary
    class="grid size-7 cursor-pointer list-none place-items-center rounded-ctl text-faint hover:bg-ink-700 hover:text-fg [&::-webkit-details-marker]:hidden"
    aria-label="Time zone"
    aria-expanded={open}
    title="Time zone"
    on:click|preventDefault={() => open = !open}
  ><Icon name="clock" size="size-3.5" /></summary>
  <div class="float absolute right-0 top-8 z-30 w-[264px] p-3 text-[12.5px] leading-relaxed text-muted">
    <p>{explanation}</p>
    {#if !same}<span data-tz-diff class="font-mono text-[11px] text-faint">{value}</span>{/if}
    <label class="label mt-2.5 block" for={id}>Time zone</label>
    <select id={id} class="input mt-1" value={value} on:change={(event) => onchange(event.currentTarget.value)}>
      {#each zones as zone}<option value={zone}>{zone}</option>{/each}
    </select>
  </div>
</details>
