<script lang="ts">
  import { nightly } from '../../../lib/format';
  import type { RunChoice } from './form';

  export let rerun = false;
  export let value: RunChoice = 'schedule';
  export let nextStart = '';
  export let timezone = '';
  export let activeRun = '';
  export let statusRead = true;
  export let waitExplanation = '';
  export let onchange: (choice: RunChoice) => void = () => undefined;

  $: choices = [
    ...(rerun ? [{
      value: 'immediate' as const,
      label: 'Run immediately',
      explanation: activeRun ? `Starts as soon as run ${activeRun} finishes.` : 'Starts now as its own run.'
    }] : []),
    {
      value: 'schedule' as const,
      label: 'Next nightly run',
      explanation: nextStart ? `Starts in the next nightly run, ${nightly(nextStart, { timeZone: timezone })}.` : ''
    },
    {
      value: 'wait' as const,
      label: 'Keep it waiting',
      explanation: waitExplanation || (rerun ? 'Puts the kept copy back as a waiting file.' : 'Stays as a waiting file until you schedule it.')
    }
  ];
</script>

<section class="panel mt-4" aria-labelledby="add-when">
  <header class="flex items-center gap-2 border-b border-line px-4 py-3">
    <span class="grid size-5 place-items-center rounded-full bg-ink-700 font-mono text-[11px]">2</span>
    <h3 id="add-when" class="text-[13px] font-semibold">When it runs</h3>
  </header>
  <fieldset class="divide-y divide-line/60" role="radiogroup" aria-labelledby="add-when">
    <legend class="sr-only">When it runs</legend>
    {#each choices as choice}
      {@const id = `run-choice-${choice.value}`}
      <div class="relative flex cursor-pointer items-start gap-3 px-4 py-3">
        <input
          id={`${id}-input`}
          class="field-radio relative z-10 mt-0.5"
          type="radio"
          name="run-choice"
          value={choice.value}
          checked={value === choice.value}
          aria-describedby={id}
          on:change={() => onchange(choice.value)}
        />
        <span class="min-w-0">
          <label class="block cursor-pointer text-[13px] font-medium after:absolute after:inset-0" for={`${id}-input`}>{choice.label}</label>
          <span id={id} class="mt-0.5 block text-[12px] text-muted">
            {#if choice.value === 'schedule' && !statusRead}
              The next nightly run could not be read.
            {:else if choice.value === 'schedule' && !nextStart}
              No nightly run scheduled. It waits in the queue until you press Run now. <a class="relative z-10 text-accent hover:underline" href="#settings">Set a schedule</a>
            {:else}{choice.explanation}{/if}
          </span>
        </span>
      </div>
    {/each}
  </fieldset>
</section>
