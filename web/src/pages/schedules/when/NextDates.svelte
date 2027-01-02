<script lang="ts">
  // The next five dates of the saved definition, as the editor shows them before saving.
  import { tick } from 'svelte';
  import { nightly, plural, relative } from '../../../lib/format';
  import { previewDates, type ScheduleDefinition } from '../api';

  export let definition: ScheduleDefinition;
  // The state of the schedule: an invalid one has no dates to ask for.
  export let state = '';

  let dates: Array<{ at: string }> = [];
  let warnings: Array<{ message: string }> = [];
  let phase: 'idle' | 'working' | 'done' | 'failed' = 'idle';
  let problem = '';
  let request = 0;
  let askedFor = '';
  // After a failure the dates can be asked for again.
  let failed = false;
  let heading: HTMLElement;
  let button: HTMLElement | undefined;

  $: settings = definition.settings;
  $: shown = !!settings && state !== 'invalid';
  $: isScript = settings?.schedule.type === 'script';
  // A changed definition asks again, and an answer for an older one is dropped.
  $: key = JSON.stringify([settings, definition.script]);
  $: if (key !== askedFor) restart(shown && !isScript);

  function restart(ask: boolean) {
    askedFor = key;
    request += 1;
    dates = [];
    warnings = [];
    problem = '';
    phase = 'idle';
    failed = false;
    if (ask) void load();
  }

  async function load() {
    if (!settings || phase === 'working') return;
    const mine = ++request;
    phase = 'working';
    try {
      const answer = await previewDates(settings.timezone, settings.schedule, definition.script);
      if (mine !== request) return;
      dates = answer.occurrences ?? [];
      warnings = answer.warnings ?? [];
      phase = 'done';
      const focused = !!button && document.activeElement === button;
      failed = false;
      await tick();
      // Try again goes when it worked. The focus must not go with it.
      if (focused && !button) heading?.focus();
    } catch (reason) {
      if (mine !== request) return;
      problem = reason instanceof Error ? reason.message : String(reason);
      phase = 'failed';
      failed = true;
    }
  }

</script>

{#if shown && settings}
  <section class="panel mt-5 p-4" aria-labelledby="next-dates-title" data-next-dates>
    <h2 bind:this={heading} id="next-dates-title" class="heading" tabindex="-1">Next 5 dates</h2>
    {#if !settings.enabled}<p class="mt-2 text-muted">This schedule is disabled, so nothing runs on these dates until you enable it.</p>{/if}
    {#if isScript}<p class="mt-2 text-muted">These dates come from next.js, which runs when you ask for them.</p>{/if}
    <!-- The line is always there, so that a screen reader hears each change of it. -->
    <p class={phase === 'idle' || phase === 'done' ? 'sr-only' : 'mt-2 text-muted [overflow-wrap:anywhere]'} role="status">{#if phase === 'working'}Working out the dates…{:else if phase === 'failed'}The next dates could not be shown: {problem}{:else if phase === 'done'}{plural(dates.length, 'date')}{/if}</p>
    <!-- The button stays while it works, so that the focus stays on it. -->
    {#if isScript || failed}<button bind:this={button} class="btn mt-3" type="button" aria-disabled={phase === 'working'} on:click={load}>{failed ? 'Try again' : 'Show next 5 dates'}</button>{/if}
    {#if phase === 'done'}
      <ol class="mt-2 divide-y divide-line" aria-label="Next dates">
        {#each dates as date}<li class="flex flex-wrap items-baseline gap-x-3 py-1.5"><span class="font-mono text-sm">{nightly(date.at, { timeZone: settings.timezone })}</span><span class="text-xs text-muted">{relative(date.at)}</span></li>{/each}
      </ol>
      {#each warnings as warning}<p class="mt-2 text-warn">{warning.message}</p>{/each}
    {/if}
  </section>
{/if}
