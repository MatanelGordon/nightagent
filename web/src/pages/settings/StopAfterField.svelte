<script lang="ts">
  import { stopWindow } from './schedule-window';

  export let id: string;
  export let value: string;
  export let start: unknown;
  export let locked = false;
  export let oninput: (text: string) => void = () => undefined;

  $: span = stopWindow(start, value);
</script>

<div class="mt-1 flex items-center gap-2">
  <input {id} data-key="schedule.stop_after" class="input w-[112px] font-mono" type="text" inputmode="numeric" placeholder="07:30" {value} readonly={locked} aria-readonly={locked} aria-describedby={`${id}-note`} on:input={(event) => oninput(event.currentTarget.value)}>
  {#if span?.nextDay}<span data-next-day title="The next day" class="rounded-full border border-accent/50 bg-accent/10 px-2 py-0.5 font-mono text-[12px] font-semibold text-accent">+1<span class="sr-only"> (the next day)</span></span>{/if}
</div>
<p id={`${id}-note`} class={`help mt-1 ${span?.empty ? 'text-warn' : ''}`} data-note>{span ? span.text : 'Use the 24-hour clock, like 07:30.'}</p>
