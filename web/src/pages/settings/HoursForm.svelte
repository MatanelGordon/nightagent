<script lang="ts">
  // The working hours in one of two forms: Simple, the same hours on every chosen day, or Advanced, rows of days
  // with their own hours. The form that is shown is the one that counts, and it follows the settings: Advanced
  // while schedule.windows has rows. Nothing here keeps a form or a row of its own.
  import { rowsText } from '../../lib/runs/hours';
  import Segmented from '../../lib/ui/Segmented.svelte';
  import BackToSimple from './BackToSimple.svelte';
  import HoursRows from './HoursRows.svelte';
  import { finished, formatWindow, parseWindow, rowFromSimple, rowProblem, simpleFromRow, windowsOf, type Row } from './hours-windows';
  import WeekPicture from './WeekPicture.svelte';

  /** The draft: days, start, stop_after and windows. */
  export let schedule: Record<string, unknown>;
  /** The environment holds schedule.windows. */
  export let locked = false;
  /** What Save said about schedule.windows. */
  export let error = '';
  export let onset: (key: string, value: unknown) => void;

  let asking = false;

  $: windows = windowsOf(schedule);
  $: rows = windows.map(parseWindow);
  $: advanced = rows.length > 0;

  function toSimple(row: Row) {
    asking = false;
    for (const [key, value] of simpleFromRow(schedule, row)) onset(key, value);
    onset('schedule.windows', []);
  }
  function choose(form: string) {
    if (locked || (form === 'advanced') === advanced) return;
    if (form === 'advanced') onset('schedule.windows', [formatWindow(rowFromSimple(schedule))]);
    else if (rows.length > 1) asking = true;
    else toSimple(rows[0]);
  }
</script>

<div role="group" id="setting-schedule-windows" aria-labelledby="setting-schedule-windows-label" data-key="schedule.windows" tabindex="-1">
  <div class="flex min-h-6 items-center gap-1 desk:h-8"><span class="label" id="setting-schedule-windows-label">Hours</span>{#if locked}<span class="ml-auto text-[11px] text-faint">Locked</span>{/if}</div>
  <div class="mt-1 flex max-tab:[&_.seg-item]:min-h-11 [&_.seg-item:disabled]:cursor-not-allowed [&_.seg-item:disabled]:opacity-60"><Segmented label="Simple or Advanced" value={advanced ? 'advanced' : 'simple'} options={[{ value: 'simple', label: 'Simple', disabled: locked }, { value: 'advanced', label: 'Advanced', disabled: locked }]} onchange={choose} /></div>
  <p class="help mt-1.5" data-form-note>{advanced ? 'Advanced: different hours on different days.' : 'Simple: the same hours on every chosen day.'}</p>
  {#if advanced}
    <div class="mt-4"><HoursRows {rows} {locked} problem={rowProblem(error)} onchange={(next) => onset('schedule.windows', next.map(formatWindow))} /></div>
    <!-- The rows that are finished, as the picture: a row that lacks a day or a time says so itself. -->
    <p class="mt-5 min-h-[1lh] break-words text-[13px] text-fg" data-hours-words aria-live="polite">{rowsText(rows.filter(finished).map(formatWindow))}</p>
    <WeekPicture {rows} />
  {/if}
  {#if asking && rows.length > 1}<BackToSimple rows={windows} onclose={() => asking = false} onchoose={(index) => toSimple(rows[index])} />{/if}
</div>
