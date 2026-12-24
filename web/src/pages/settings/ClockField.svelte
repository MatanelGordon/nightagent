<script lang="ts">
  import { minutesOf, stopWindow, timeFromInput, timeInputValue } from './schedule-window';

  export let id: string;
  export let invalid = false;
  export let key: string;
  /** The label of the setting, for the Clear button. */
  export let label = 'the time';
  export let value: string;
  /** The Start time, to say whether this time is on the next day. Leave out for Start itself. */
  export let start: unknown = undefined;
  export let locked = false;
  /** Whether an empty time is allowed, as for Stop after and the cutoff. */
  export let optional = false;
  export let verb = 'Stops';
  export let length = true;
  export let emptyNote = 'No time is set.';
  export let oninput: (text: string) => void = () => undefined;

  $: shown = timeInputValue(value);
  $: invalid = value !== '' && minutesOf(value) === null;
  $: span = start === undefined || invalid ? null : stopWindow(start, value, { verb, length });
  function typed(event: Event & { currentTarget: HTMLInputElement }) { oninput(timeFromInput(event.currentTarget.value)); }
</script>

<div class="mt-1 flex flex-wrap items-center gap-2">
  <input {id} aria-invalid={invalid ? 'true' : undefined} data-key={key} class="input w-[132px] font-mono" type="time" step="60" value={shown} readonly={locked} aria-readonly={locked} aria-describedby={`${id}-note`} on:input={typed}>
  {#if span?.nextDay}<span data-next-day title="The next day" class="rounded-full border border-accent/50 bg-accent/10 px-2 py-0.5 font-mono text-[12px] font-semibold text-accent">+1<span class="sr-only"> (the next day)</span></span>{/if}
  {#if optional && value !== '' && !locked}<button type="button" class="btn-quiet" data-clear aria-label={`Clear ${label}`} on:click={() => oninput('')}>Clear</button>{/if}
</div>
{#if invalid || value === '' || span}
  <p id={`${id}-note`} class={`help mt-1 ${span?.empty && length || invalid ? 'text-warn' : ''}`} data-note>
    {#if invalid}“{value}” is not a time on the 24-hour clock. Pick a time{optional ? ' or clear it' : ''}.
    {:else if value === ''}{optional ? emptyNote : 'Pick a time.'}
    {:else if span}{span.text}
    {/if}
  </p>
{/if}
