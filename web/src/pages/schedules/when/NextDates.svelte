<script lang="ts">
  // The next five dates of the saved definition, as the editor shows them before saving.
  import { onDestroy } from 'svelte';
  import { nightly, relative } from '../../../lib/format';
  import { previewDates, type ScheduleDefinition } from '../api';

  export let definition: ScheduleDefinition;
  // The state of the schedule: an invalid one has no dates to ask for.
  export let state = '';

  let dates: Array<{ at: string }> = [];
  let warnings: Array<{ message: string }> = [];
  let phase: 'idle' | 'working' | 'done' | 'failed' = 'idle';
  let problem = '';
  let request = 0;
  let alive = true;
  let askedFor = '';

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
    if (ask) void load();
  }

  async function load() {
    const mine = ++request;
    phase = 'working';
    try {
      const answer = await previewDates(definition);
      if (!alive || mine !== request) return;
      dates = answer.occurrences ?? [];
      warnings = answer.warnings ?? [];
      phase = 'done';
    } catch (reason) {
      if (!alive || mine !== request) return;
      problem = reason instanceof Error ? reason.message : String(reason);
      phase = 'failed';
    }
  }

  onDestroy(() => { alive = false; });
</script>

{#if shown && settings}
  <section class="panel mt-5 p-4" aria-labelledby="next-dates-title" data-next-dates>
    <h2 id="next-dates-title" class="heading">Next 5 dates</h2>
    {#if !settings.enabled}<p class="mt-2 text-muted">This schedule is disabled, so nothing runs on these dates until you enable it.</p>{/if}
    {#if phase === 'idle' && isScript}
      <p class="mt-2 text-muted">These dates come from next.js, which runs when you ask for them.</p>
      <button class="btn mt-3" type="button" on:click={load}>Show next 5 dates</button>
    {:else if phase === 'working' || phase === 'idle'}<p class="mt-2 text-muted" role="status">Working out the dates…</p>
    {:else if phase === 'failed'}<p class="mt-2 text-muted" role="status">The next dates could not be shown: {problem}</p>
    {:else}
      <ol class="mt-2 divide-y divide-line" aria-label="Next dates">
        {#each dates as date}<li class="flex flex-wrap items-baseline gap-x-3 py-1.5"><span class="font-mono text-sm">{nightly(date.at, { timeZone: settings.timezone })}</span><span class="text-xs text-muted">{relative(date.at)}</span></li>{/each}
      </ol>
      {#each warnings as warning}<p class="mt-2 text-warn">{warning.message}</p>{/each}
    {/if}
  </section>
{/if}
