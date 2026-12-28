<script lang="ts">
  // The working hours: the week as a strip, then one line per set of hours, then the line that adds one and
  // has the time zone. Nothing here keeps a line of its own: one line is schedule.days, start and stop_after,
  // and several are the rows of schedule.windows.
  import { tick } from 'svelte';
  import Icon from '../../lib/ui/Icon.svelte';
  import HoursLine from './HoursLine.svelte';
  import { zones } from '../schedules/api';
  import { formatWindow, maxRows, nextRow, parseWindow, rowFromSimple, rowProblem, simpleFromRow, windowsOf, type Row } from './hours-windows';
  import { minutesOf, otherEntries, pickedDays, type Weekday } from './schedule-window';
  import { hoursKeys } from './settings-save';
  import WeekStrip from './WeekStrip.svelte';

  /** The draft: days, start, stop_after, windows and timezone. */
  export let schedule: Record<string, unknown>;
  /** The variables that hold a setting, by setting. */
  export let environment: Record<string, string> = {};
  /** What Save said about one of the settings here. */
  export let error: { key: string; text: string } | null = null;
  export let onset: (key: string, value: unknown) => void;

  const [rowsKey, ...simpleKeys] = hoursKeys;
  const zoneKey = 'schedule.timezone';
  let form: HTMLElement;

  $: inRows = windowsOf(schedule).length > 0;
  $: rows = inRows ? windowsOf(schedule).map(parseWindow) : [rowFromSimple(schedule)];
  $: locked = !!environment[rowsKey];
  $: others = inRows ? [] : otherEntries(schedule.days);
  $: problem = error?.key === rowsKey ? rowProblem(error.text) : null;
  $: errorOf = (index: number) => problem?.row === index ? { key: 'row', text: problem.text } : !inRows && error && simpleKeys.includes(error.key) ? error : null;
  $: canAdd = !locked && rows.length < maxRows && rows.every((row) => row.days.length);

  // One line with both times is the three settings. A line that lacks a time waits as a row, which Save
  // refuses by name: an empty stop_after would be 24 hours.
  function write(next: Row[]) {
    const [row] = next;
    if (next.length > 1 || !row.start || !row.stop) return onset(rowsKey, next.map(formatWindow));
    for (const [key, value] of simpleFromRow(schedule, row)) onset(key, value);
    if (inRows) onset(rowsKey, []);
  }
  const change = (index: number, part: Partial<Row>) => write(rows.map((row, at) => at === index ? { ...row, ...part } : row));
  // A day belongs to one line: the line that gets it takes it from the others.
  function pick(index: number, days: Weekday[], on: boolean) {
    const without = (row: Row) => row.days.filter((day) => !days.includes(day));
    write(rows.map((row, at) => ({ ...row, days: at !== index ? (on ? without(row) : row.days) : on ? pickedDays([...row.days, ...days]) : without(row) })));
  }
  // An empty end is 24 hours, which a row says as the start again. Such a line stays 24 hours with a new start.
  function time(index: number, part: 'start' | 'stop', text: string, whole: boolean) {
    const row = rows[index], valid = minutesOf(text) !== null;
    if (part === 'stop') change(index, { stop: text === '' ? row.start : valid ? text : '' });
    else change(index, { start: valid ? text : '', stop: valid && whole ? text : row.stop });
  }
  // The focus follows what was done: to the new line, or to the add line when the line it was in is gone.
  async function focus(selector: string) {
    await tick();
    (form.querySelector<HTMLElement>(selector) ?? form).focus();
  }
  function add() {
    const at = rows.length;
    write([...rows, nextRow(rows)]);
    void focus(`[data-row="${at}"]`);
  }
  function remove(index: number) {
    write(rows.filter((_, at) => at !== index));
    void focus('[data-add]');
  }
</script>

<div bind:this={form} role="group" aria-label="Working hours" data-key={problem && rows[problem.row] ? undefined : rowsKey} tabindex="-1" class="@container rounded-tight">
  <WeekStrip {rows} />
  <div class="mt-5">
    {#each rows as row, index}
      <HoursLine {row} {index} only={rows.length === 1} {locked} error={errorOf(index)}
        keys={inRows ? { days: `${rowsKey}.${index}.days`, start: `${rowsKey}.${index}.start`, stop: `${rowsKey}.${index}.stop` } : { days: simpleKeys[0], start: simpleKeys[1], stop: simpleKeys[2] }}
        onpick={(days, on) => pick(index, days, on)} ontime={(part, text, whole) => time(index, part, text, whole)} onremove={() => remove(index)} />
    {/each}
    {#if problem?.row === -1}<p class="break-words pb-3 text-xs text-bad" role="alert">{problem.text}</p>{/if}
    {#if others.length}<p class="pb-3 text-xs text-warn" data-others>Not a weekday: {others.map(String).join(', ')}. A change of the days removes it.</p>{/if}
    <div class="flex min-h-12 items-center justify-between gap-x-4 border-t border-line text-sm text-muted max-tab:flex-col max-tab:items-start max-tab:py-1">
      {#if canAdd}<button type="button" data-add class="-ml-2 inline-flex h-control items-center gap-2 rounded-ctl px-2 hover:bg-ink-700 hover:text-fg max-tab:min-h-11" on:click={add}><Icon name="plus" />Other days, other hours</button>{/if}
      <label class="ml-auto inline-flex items-center gap-0.5 max-tab:ml-0"><Icon name="globe" />
        <input id="setting-schedule-timezone" data-key={zoneKey} aria-label="Time zone" type="text" list="setting-schedule-timezone-zones" autocomplete="off" spellcheck="false" size={Math.max(String(schedule.timezone ?? '').length, 3)} style="field-sizing: content"
          class="-mr-1.5 h-control min-w-[4ch] rounded-ctl border border-transparent bg-transparent px-1.5 text-sm text-muted hover:border-line-strong focus:border-focus focus:bg-ink-950 focus:text-fg focus:outline-none aria-invalid:border-bad max-tab:mr-0 max-tab:h-11"
          value={String(schedule.timezone ?? '')} readonly={!!environment[zoneKey]} aria-readonly={!!environment[zoneKey]} aria-invalid={error?.key === zoneKey ? 'true' : undefined} aria-describedby={error?.key === zoneKey ? 'setting-schedule-timezone-error' : undefined}
          on:input={(event) => onset(zoneKey, event.currentTarget.value)}>
        <datalist id="setting-schedule-timezone-zones">{#each zones() as zone}<option value={zone}></option>{/each}</datalist>
      </label>
    </div>
    {#if error?.key === zoneKey}<p id="setting-schedule-timezone-error" class="break-words pb-2 text-xs text-bad" role="alert">{error.text}</p>{/if}
    {#each [...new Set([...hoursKeys, zoneKey].map((key) => environment[key]).filter(Boolean))] as variable}<p class="help mt-1">Set by <span class="break-all font-mono">{variable}</span></p>{/each}
  </div>
</div>
