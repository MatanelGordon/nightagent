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
  /** A name typed in full that the browser does not list can be chosen: the server decides whether it is a zone. */
  export let free = false;
  let open = false;
  let query = '';

  // A refused zone shows its list, so the form can put the focus in it.
  $: if (invalid) open = true;
  $: listed = !value || zones.includes(value) ? zones : [value, ...zones];

  $: wanted = query.trim().toLowerCase().replace(/\s+/g, '_');
  $: found = wanted ? listed.filter((zone) => zone.toLowerCase().includes(wanted)) : listed;
  // The chosen zone stays in the list, so the list never shows a zone that is not the chosen one.
  $: shown = !value || found.includes(value) ? found : [value, ...found];
  $: typed = free && wanted && !found.length ? query.trim() : '';

  function pick(zone: string) {
    query = '';
    if (zone !== value) onchange(zone);
  }

  // Enter takes the zone that was typed in full, else the first that matches.
  function enter(event: KeyboardEvent) {
    if (event.key !== 'Enter') return;
    event.preventDefault();
    const exact = found.find((zone) => zone.toLowerCase() === wanted);
    const zone = exact ?? found[0] ?? typed;
    if (zone) pick(zone);
  }

  $: same = value === deviceZone;
  $: explanation = mode === 'display'
    ? (same ? `Times show in your device's zone, ${deviceZone}.` : `Times show in ${value}, instead of your device's zone, ${deviceZone}.`)
    : `${time ? `Runs at ${time}` : 'The hours are'} in ${value}${same ? ', the same as your device.' : '.'}`;

  // In a rule the name of the control is its label and the zone it shows: "Time zone Europe/Berlin".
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
    id={`${id}-zone`}
    aria-label="Time zone"
    aria-labelledby={mode === 'rule' ? `${id}-zone ${id}-zone-name` : undefined}
    aria-expanded={open}
    title="Time zone"
    on:click|preventDefault={() => open = !open}
  ><Icon name="globe" size="size-4" />{#if mode === 'rule'}<span class="truncate" id={`${id}-zone-name`} data-tz-name>{value}</span>{/if}</summary>
  {#if open}<span hidden use:overlay={{ onescape: close }}></span>{/if}
  <!-- A closed panel takes no room: the box of closed details still counts, beyond the edge of a phone. -->
  <div hidden={!open} class="float absolute right-0 top-9 z-30 w-[264px] p-3 text-xs leading-relaxed text-muted">
    <p>{explanation}</p>
    {#if !same}<span data-tz-diff class="font-mono text-xs text-faint">{value}</span>{/if}
    {#if !hideLabel}<label class="label mt-2.5 block" for={id}>Time zone</label>{/if}
    <input type="search" class="input mt-2.5" aria-label="Search time zones" placeholder="Search time zones" autocomplete="off" spellcheck="false" data-tz-search {disabled} bind:value={query} on:keydown={enter} />
    {#if wanted && !found.length}
      <p class="mt-1" role="status" data-tz-none>No time zone matches.{#if typed} <button type="button" class="link" data-tz-typed on:click={() => pick(typed)}>Use {typed}</button>{/if}</p>
    {/if}
    <select id={id} class={`input ${hideLabel ? 'mt-2.5' : 'mt-1'}`} data-key={key} aria-label={hideLabel ? 'Time zone' : undefined} {disabled} aria-invalid={invalid ? 'true' : undefined} aria-describedby={describedby} value={value} on:change={(event) => onchange(event.currentTarget.value)}>
      {#each shown as zone}<option value={zone}>{zone}</option>{/each}
    </select>
  </div>
</details>
