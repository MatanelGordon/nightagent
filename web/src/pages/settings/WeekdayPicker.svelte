<script lang="ts">
  // The seven days of one line of hours. A press on a day gives it the other state, and the days that the
  // pointer is dragged over get the same one.
  import { weekdays, type Weekday } from './schedule-window';

  /** The setting the days belong to: schedule.days, or the days of a row of schedule.windows. */
  export let key: string;
  export let value: readonly Weekday[];
  export let disabled = false;
  export let invalid = false;
  /** The id of the words that say what Save refused. */
  export let note: string | undefined = undefined;
  export let onpick: (days: Weekday[], on: boolean) => void;

  // While the pointer is down: the state it gives, and the day it pressed until that day has it. A finger that
  // scrolls the page is taken away before it gave anything.
  let drag: { on: boolean; from: Weekday | null } | null = null;

  function give(days: Weekday[], on: boolean) {
    const change = days.filter((day) => value.includes(day) !== on);
    if (!disabled && change.length) onpick(change, on);
  }
  function down(event: PointerEvent & { currentTarget: HTMLElement }, day: Weekday) {
    if (disabled || event.button !== 0) return;
    // A finger holds the button it touched. Let go, so that the days it moves over hear of it.
    if (event.currentTarget.hasPointerCapture?.(event.pointerId)) event.currentTarget.releasePointerCapture(event.pointerId);
    drag = { on: !value.includes(day), from: day };
  }
  function over(day: Weekday) {
    if (!drag || drag.from === day) return;
    give(drag.from ? [drag.from, day] : [day], drag.on);
    drag.from = null;
  }
  function up() {
    if (drag?.from) give([drag.from], drag.on);
    drag = null;
  }
  // A click that no pointer made comes from a key or a screen reader.
  function click(event: MouseEvent, day: Weekday) { if (event.detail === 0) give([day], !value.includes(day)); }
  function move(event: KeyboardEvent, index: number) {
    const to = ({ ArrowRight: index + 1, ArrowDown: index + 1, ArrowLeft: index - 1, ArrowUp: index - 1, Home: 0, End: 6 } as Record<string, number>)[event.key];
    if (to === undefined) return;
    event.preventDefault();
    const days = (event.currentTarget as HTMLElement).parentElement?.querySelectorAll<HTMLElement>('[data-day]');
    days?.[Math.max(0, Math.min(6, to))]?.focus();
  }
</script>

<svelte:window on:pointerup={up} on:pointercancel={() => drag = null} />

<!-- svelte-ignore a11y_role_supports_aria_props (The group is the days of one line. Its error is linked for readers that ignore aria-invalid on groups.) -->
<div role="group" aria-label="Days" data-key={key} tabindex="-1" aria-invalid={invalid ? 'true' : undefined} aria-describedby={invalid ? note : undefined} aria-disabled={disabled}
  class="flex touch-pan-y select-none gap-0.5 rounded-ctl @max-[520px]:w-full @max-[520px]:gap-1">
  {#each weekdays as day, index}
    <button type="button" data-day={day} aria-label={day} title={day} aria-pressed={value.includes(day)} aria-disabled={disabled}
      class="grid size-[30px] place-items-center rounded-ctl text-[13px] font-medium text-muted hover:bg-ink-700 hover:text-fg aria-pressed:bg-accent/16 aria-pressed:font-semibold aria-pressed:text-accent aria-pressed:hover:bg-accent/24 aria-disabled:cursor-not-allowed aria-disabled:opacity-60 max-tab:h-11 @max-[520px]:w-auto @max-[520px]:flex-1"
      on:pointerdown={(event) => down(event, day)} on:pointerover={() => over(day)} on:click={(event) => click(event, day)} on:keydown={(event) => move(event, index)}>{day[0]}</button>
  {/each}
</div>
