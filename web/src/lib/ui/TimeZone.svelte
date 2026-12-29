<script lang="ts">
  import Icon from './Icon.svelte';
  import { overlay } from './modal';

  export let id: string;
  export let mode: 'rule' | 'display';
  export let value: string;
  export let zones: string[];
  export let deviceZone = Intl.DateTimeFormat().resolvedOptions().timeZone;
  export let time = '';
  export let onchange: (value: string) => void = () => undefined;
  /** The setting the list belongs to, for a form that finds its fields by data-key. */
  export let key: string | undefined = undefined;
  /** No visible label above the list: the list is then named by aria-label. */
  export let hideLabel = false;
  export let disabled = false;
  export let invalid = false;
  export let describedby: string | undefined = undefined;
  let open = false;

  // A refused zone shows its list, so the form can put the focus in it.
  $: if (invalid) open = true;
  $: listed = !value || zones.includes(value) ? zones : [value, ...zones];

  $: same = value === deviceZone;
  $: explanation = mode === 'display'
    ? (same ? `Times show in your device's zone, ${deviceZone}.` : `Times show in ${value}, instead of your device's zone, ${deviceZone}.`)
    : `${time ? `Runs at ${time}` : 'The hours are'} in ${value}${same ? ', the same as your device.' : '.'}`;

  let summary: HTMLElement;
  let root: HTMLElement;

  // Escape elsewhere on the page closes a list that was left open; the focus then stays where the person works.
  function close() {
    open = false;
    const active = document.activeElement;
    if (!active || active === document.body || root.contains(active)) summary.focus();
  }
</script>

<details class="relative inline-block min-w-0 align-middle" data-tz bind:open bind:this={root}>
  <summary
    bind:this={summary}
    class={`cursor-pointer list-none rounded-ctl text-muted hover:bg-ink-700 hover:text-fg [&::-webkit-details-marker]:hidden ${mode === 'rule' ? 'flex h-control items-center gap-1.5 px-2 text-sm font-medium' : 'grid size-7 place-items-center'}`}
    aria-label="Time zone"
    aria-expanded={open}
    title="Time zone"
    on:click|preventDefault={() => open = !open}
  ><Icon name="globe" size="size-4" />{#if mode === 'rule'}<span class="truncate" data-tz-name>{value}</span>{/if}</summary>
  {#if open}<span hidden use:overlay={{ onescape: close }}></span>{/if}
  <!-- A closed panel takes no room: the box of closed details still counts, beyond the edge of a phone. -->
  <div hidden={!open} class="float absolute right-0 top-9 z-30 w-[264px] p-3 text-xs leading-relaxed text-muted">
    <p>{explanation}</p>
    {#if !same}<span data-tz-diff class="font-mono text-xs text-faint">{value}</span>{/if}
    {#if !hideLabel}<label class="label mt-2.5 block" for={id}>Time zone</label>{/if}
    <select id={id} class={`input ${hideLabel ? 'mt-2.5' : 'mt-1'}`} data-key={key} aria-label={hideLabel ? 'Time zone' : undefined} {disabled} aria-invalid={invalid ? 'true' : undefined} aria-describedby={describedby} value={value} on:change={(event) => onchange(event.currentTarget.value)}>
      {#each listed as zone}<option value={zone}>{zone}</option>{/each}
    </select>
  </div>
</details>
