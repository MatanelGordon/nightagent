<script lang="ts">
  // The 24 hours of a day as a bar: a mark for each time, or stripes when the times are too many to tell apart.
  // The sentence beside it says the times, or the first one when there are many, so the drawing is hidden from a
  // screen reader.
  export let marks: number[] = [];
  export let dense = false;

  const labels = [0, 6, 12, 18, 24];
  const place = (minute: number) => `${(minute / 1440) * 100}%`;
</script>

<div class="w-full max-w-[180px]" aria-hidden="true" data-strip>
  <div class="relative h-3 rounded-ctl border border-line bg-ink-800" class:stripes={dense}>
    {#if !dense}{#each marks as minute}<span class="absolute inset-y-0 w-0.5 -translate-x-1/2 rounded-full bg-accent" style:left={place(minute)}></span>{/each}{/if}
  </div>
  <div class="relative mt-0.5 h-4 text-xs text-faint">
    {#each labels as hour}<span class="absolute -translate-x-1/2 font-mono first:translate-x-0 last:-translate-x-full" style:left={place(hour * 60)}>{String(hour).padStart(2, '0')}</span>{/each}
  </div>
</div>

<style>
  .stripes { background-image: repeating-linear-gradient(90deg, var(--color-accent) 0 2px, transparent 2px 6px); }
</style>
