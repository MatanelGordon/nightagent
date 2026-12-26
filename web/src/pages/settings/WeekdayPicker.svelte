<script lang="ts">
  import { dayPresets, daysSummary, daysValue, otherEntries, pickedDays, samePicks, weekdays, type Weekday } from './schedule-window';

  export let id: string;
  export let invalid = false;
  export let labelledby: string;
  export let value: unknown;
  export let disabled = false;
  /** The setting the days belong to: schedule.days, or the days of a row of schedule.windows. */
  export let key = 'schedule.days';
  /** Whether the line that says the days in words follows. */
  export let summary = true;
  /** The warning while no day is picked. */
  export let none = 'Without a weekday there are no working hours. You can still start a run by hand.';
  export let onchange: (value: unknown[]) => void = () => undefined;

  $: picked = pickedDays(value);
  $: others = otherEntries(value);

  function emit(next: readonly Weekday[], keepOthers = true) {
    if (!disabled) onchange(daysValue(next, keepOthers ? others : []));
  }
  function toggle(day: Weekday) { emit(picked.includes(day) ? picked.filter((item) => item !== day) : [...picked, day]); }
  function move(event: KeyboardEvent, index: number) {
    const to = ({ ArrowRight: index + 1, ArrowDown: index + 1, ArrowLeft: index - 1, ArrowUp: index - 1, Home: 0, End: 6 } as Record<string, number>)[event.key];
    if (to === undefined) return;
    event.preventDefault();
    const chips = (event.currentTarget as HTMLElement).parentElement?.querySelectorAll<HTMLElement>('[data-day]');
    chips?.[Math.max(0, Math.min(6, to))]?.focus();
  }
</script>

<!-- svelte-ignore a11y_role_supports_aria_props (The group is the single schedule.days field. Link its error for readers that ignore aria-invalid on groups.) -->
<div role="group" aria-describedby={invalid ? `${id}-error` : undefined} {id} aria-invalid={invalid ? 'true' : undefined} data-key={key} tabindex="-1" aria-labelledby={labelledby} aria-disabled={disabled} class="mt-1 rounded-ctl">
  <div class="days">
    {#each weekdays as day, index}
      <button type="button" data-day={day} aria-label={day} title={day} aria-pressed={picked.includes(day)} aria-disabled={disabled}
        class="day grid select-none place-items-center rounded-full border border-line-strong bg-ink-950 text-[13px] font-medium text-muted hover:border-accent/50 hover:text-fg aria-pressed:border-accent aria-pressed:bg-accent aria-pressed:text-accent-ink aria-disabled:cursor-not-allowed aria-disabled:opacity-60"
        on:click={() => toggle(day)} on:keydown={(event) => move(event, index)}>{day[0]}</button>
    {/each}
  </div>
  <div class="mt-2 flex flex-wrap gap-1.5" role="group" aria-label="Quick choices">
    {#each dayPresets as preset}
      <button type="button" class="chip h-8 max-tab:min-h-11 aria-disabled:cursor-not-allowed aria-disabled:opacity-60" aria-pressed={samePicks(picked, preset.days) && !others.length} aria-disabled={disabled} on:click={() => emit(preset.days, false)}>{preset.label}</button>
    {/each}
  </div>
  {#if summary}<p class="mt-2 text-[13px] text-fg" data-summary aria-live="polite">{daysSummary(picked)}</p>{/if}
  {#if !picked.length}<p class="help mt-1 text-warn" data-none>{none}</p>{/if}
  {#if others.length}<p class="help mt-1 text-warn" data-others>Not a weekday: {others.map(String).join(', ')}. Saving is refused until a quick choice replaces it.</p>{/if}
</div>

<style>
  /* About 36px on a screen with a mouse; 44px under a finger, shrinking only when the row would not fit. */
  .days { --chip: 36px; display: grid; grid-template-columns: repeat(7, minmax(0, 1fr)); gap: 6px; max-width: calc(7 * var(--chip) + 6 * 6px); }
  .day { width: 100%; aspect-ratio: 1; }
  @media (pointer: coarse) { .days { --chip: 44px; } }
</style>
