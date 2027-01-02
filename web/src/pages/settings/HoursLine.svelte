<script lang="ts">
  // One line of the working hours: its days, both times in one border, how long that is, and × to take it away.
  import { rowText } from '../../lib/runs/hours';
  import Icon from '../../lib/ui/Icon.svelte';
  import ClockField from './ClockField.svelte';
  import { finished, formatWindow, lengthText, type Row } from './hours-windows';
  import type { Weekday } from './schedule-window';
  import { hoursKeys } from './settings-save';
  import WeekdayPicker from './WeekdayPicker.svelte';

  export let row: Row;
  export let index: number;
  /** There is no other line: it cannot be removed, and without a day nothing starts. */
  export let only = false;
  export let locked = false;
  /** The settings that the days, the start and the end are. */
  export let keys: { days: string; start: string; stop: string };
  /** What Save said: about the setting `key`, or about the whole line when that is 'row'. */
  export let error: { key: string; text: string } | null = null;
  export let onpick: (days: Weekday[], on: boolean) => void;
  /** whole: the line was 24 hours when somebody began to write the start, so the end goes with it. */
  export let ontime: (part: 'start' | 'stop', text: string, whole: boolean) => void;
  export let onremove: () => void;

  let startSaid = '', stopSaid = '', whole = false;
  $: words = finished(row) ? rowText(formatWindow(row)) : '';
  $: said = startSaid || stopSaid || error?.text || '';
  $: note = `hours-${index}-said`;
</script>

<!-- svelte-ignore a11y_role_supports_aria_props (The group is one line of hours. Its error is linked for readers that ignore aria-invalid on groups.) -->
<div role="group" aria-label={words || (row.days.length ? 'Hours without a time' : 'Hours without a day')} aria-describedby={error?.key === 'row' ? note : undefined} aria-invalid={error?.key === 'row' ? 'true' : undefined} data-row={index} data-key={error?.key === 'row' ? hoursKeys[0] : undefined} tabindex="-1" class="border-t border-line">
  <div class="flex h-[52px] items-center gap-5 @max-[520px]:h-auto @max-[520px]:flex-wrap @max-[520px]:gap-x-2.5 @max-[520px]:gap-y-2 @max-[520px]:py-2.5">
    <WeekdayPicker key={keys.days} value={row.days} disabled={locked} invalid={error?.key === keys.days} {note} {onpick} />
    <div class="flex h-control flex-none items-center rounded-ctl border border-line-strong bg-ink-950 px-1 focus-within:border-focus has-[[aria-invalid]]:border-bad max-tab:box-content max-tab:h-11">
      <ClockField bare id={`hours-${index}-start`} key={keys.start} label="Start" {note} value={row.start} {locked} invalid={error?.key === keys.start} bind:problem={startSaid} onfocus={() => whole = !!row.start && row.stop === row.start} oninput={(text) => ontime('start', text, whole)} />
      <span class="text-faint" aria-hidden="true">–</span>
      <ClockField bare optional id={`hours-${index}-stop`} key={keys.stop} label="End" {note} value={row.stop} {locked} invalid={error?.key === keys.stop} bind:problem={stopSaid} oninput={(text) => ontime('stop', text, false)} />
    </div>
    <span data-length class={`min-w-0 flex-1 text-xs ${row.days.length ? 'text-muted' : 'text-warn'}`}>{row.days.length ? lengthText(row) : only ? 'No day picked: nothing starts by itself.' : 'Pick its days'}</span>
    {#if !only && !locked}<button type="button" class="btn-icon -mr-1.5 size-7 flex-none max-tab:-mr-2.5 max-tab:size-11" aria-label={`Remove ${words || 'these hours'}`} on:click={onremove}><Icon name="x" /></button>{/if}
  </div>
  {#if said}<p id={note} class="-mt-1 break-words pb-3 text-xs text-bad" role="alert">{said}</p>{/if}
</div>
