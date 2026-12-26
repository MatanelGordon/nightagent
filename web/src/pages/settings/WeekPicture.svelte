<script lang="ts">
  // The week of the working hours as seven bars. It is made from the rows that are saved and nobody draws on it.
  // A screen reader gets the stretches that are open instead.
  import { dayBars, stretchesText, type Row } from './hours-windows';
  import { shortDay, weekdays } from './schedule-window';

  export let rows: Row[];

  $: bars = dayBars(rows);
  // A day has 1440 minutes.
  const percent = (minutes: number) => `${minutes / 14.4}%`;
</script>

<div role="img" data-week aria-label={stretchesText(rows)} class="mt-2 grid grid-cols-[2rem_minmax(0,1fr)] items-center gap-x-2 gap-y-1.5 font-mono text-[11px] leading-none text-faint">
  <span></span>
  <div data-axis class="flex h-4 items-center justify-between">{#each ['00', '06', '12', '18', '24'] as hour}<span>{hour}</span>{/each}</div>
  {#each weekdays as day, index}
    <span>{shortDay(day)}</span>
    <div data-line={shortDay(day)} class="track relative h-3 overflow-hidden rounded-[3px] bg-ink-700">
      {#each bars[index] as [from, to]}<span data-open class="absolute inset-y-0 bg-accent" style={`left: ${percent(from)}; width: ${percent(to - from)}`}></span>{/each}
    </div>
  {/each}
</div>

<style>
  /* A fine line every six hours, under the open parts. */
  .track { background-image: linear-gradient(to right, var(--color-line-strong) 1px, transparent 1px); background-size: 25% 100%; }
</style>
