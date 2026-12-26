<script lang="ts">
  // The rows of Advanced working hours. A row is the parts of Simple: the weekday buttons, a Start and a Stop after.
  import { tick } from 'svelte';
  import Icon from '../../lib/ui/Icon.svelte';
  import ClockField from './ClockField.svelte';
  import { maxRows, nextRow, type Row } from './hours-windows';
  import { pickedDays } from './schedule-window';
  import WeekdayPicker from './WeekdayPicker.svelte';

  export let rows: Row[];
  export let locked = false;
  /** What Save said: about the row at `row`, or about all of them when that is -1. */
  export let problem: { row: number; text: string } | null = null;
  export let onchange: (rows: Row[]) => void;

  let list: HTMLElement;

  const change = (index: number, part: Partial<Row>) => onchange(rows.map((row, at) => at === index ? { ...row, ...part } : row));
  // The focus follows what was done: to the new row, or to Add hours when the row it was in is gone.
  async function changeAndFocus(next: Row[], selector: string) {
    onchange(next);
    await tick();
    list.querySelector<HTMLElement>(selector)?.focus();
  }
  const add = () => changeAndFocus([...rows, nextRow(rows)], `[data-row="${rows.length}"]`);
  const remove = (index: number) => changeAndFocus(rows.filter((_, at) => at !== index), '[data-add-hours]');
</script>

<div bind:this={list}>
  {#each rows as row, i}
    {@const said = problem?.row === i ? problem.text : ''}
    <!-- svelte-ignore a11y_role_supports_aria_props (The group is one row of schedule.windows. Its error is linked for readers that ignore aria-invalid on groups.) -->
    <div role="group" aria-labelledby={`hours-row-${i}-title`} aria-describedby={said ? `hours-row-${i}-error` : undefined} aria-invalid={said ? 'true' : undefined} data-row={i} tabindex="-1" class="border-t border-line pb-5 pt-2">
      <div class="flex min-h-8 items-center justify-between gap-2 max-tab:min-h-11">
        <span class="label text-[13px] text-fg" id={`hours-row-${i}-title`}>Hours {i + 1}</span>
        {#if rows.length > 1 && !locked}<button type="button" class="btn-quiet max-tab:min-h-11" aria-label={`Remove hours ${i + 1}`} on:click={() => remove(i)}>Remove</button>{/if}
      </div>
      <span class="label mt-1 block" id={`hours-row-${i}-days-label`}>Runs on</span>
      <WeekdayPicker id={`hours-row-${i}-days`} labelledby={`hours-row-${i}-days-label`} key={`schedule.windows.${i}.days`} summary={false} none="Pick at least one day." value={row.days} disabled={locked} onchange={(next) => change(i, { days: pickedDays(next) })} />
      <div class="mt-4 flex flex-wrap gap-x-6 gap-y-3">
        <div><label class="label" for={`hours-row-${i}-start`}>Start</label><ClockField id={`hours-row-${i}-start`} key={`schedule.windows.${i}.start`} value={row.start} {locked} oninput={(start) => change(i, { start })} /></div>
        <div class="min-w-[180px] flex-1"><label class="label" for={`hours-row-${i}-stop`}>Stop after</label><ClockField id={`hours-row-${i}-stop`} key={`schedule.windows.${i}.stop`} label="Stop after" value={row.stop} start={row.start} {locked} oninput={(stop) => change(i, { stop })} /></div>
      </div>
      {#if said}<p id={`hours-row-${i}-error`} class="mt-2 break-words text-[12px] text-bad" role="alert">{said}</p>{/if}
    </div>
  {/each}
  {#if problem?.row === -1}<p class="mb-3 break-words text-[12px] text-bad" role="alert">{problem.text}</p>{/if}
  {#if !locked}
    <div class="flex flex-wrap items-center gap-3 border-t border-line pt-4">
      <button type="button" class="btn max-tab:min-h-11" data-add-hours disabled={rows.length >= maxRows} on:click={add}><Icon name="plus" />Add hours</button>
      {#if rows.length >= maxRows}<span class="help">{maxRows} is the most.</span>{/if}
    </div>
  {/if}
</div>
