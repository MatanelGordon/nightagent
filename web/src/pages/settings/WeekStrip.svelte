<script lang="ts">
  // The week of the working hours as one strip of 7 × 24 hours, Sunday first. It is made from the lines and
  // nobody draws on it. A screen reader gets the stretches that are open instead.
  import { stretchesText, weekBars, type Row } from './hours-windows';
  import { shortDay, weekdays } from './schedule-window';

  export let rows: Row[];

  // A week has 10080 minutes.
  const percent = (minutes: number) => `${minutes / 100.8}%`;
</script>

<div role="img" data-week aria-label={stretchesText(rows)}>
  <div data-bar class="relative h-5 overflow-hidden rounded-ctl bg-ink-800 max-tab:h-6">
    {#each weekdays.slice(1) as _, index}<i data-midnight class="absolute inset-y-0 w-px bg-line" style={`left: ${percent((index + 1) * 1440)}`}></i>{/each}
    {#each weekBars(rows) as [from, to]}<i data-open class="absolute inset-y-0 bg-accent transition-[left,width] duration-150" style={`left: ${percent(from)}; width: ${percent(to - from)}`}></i>{/each}
  </div>
  <div data-day-names class="mt-[7px] grid grid-cols-7 text-[11px] leading-none text-muted">{#each weekdays as day}<span>{shortDay(day)}</span>{/each}</div>
</div>
