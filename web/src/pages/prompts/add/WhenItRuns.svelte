<script lang="ts">
  import { nightly } from '../../../lib/format';
  import type { RunChoice } from './form';

  export let rerun = false;
  export let value: RunChoice = 'schedule';
  export let nextStart = '';
  export let timezone = '';
  export let activeRun = '';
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
      <label class="flex cursor-pointer items-start gap-3 px-4 py-3">
        <input
          class="mt-0.5 size-4 accent-accent"
          type="radio"
          name="run-choice"
          value={choice.value}
          checked={value === choice.value}
          aria-describedby={id}
          on:change={() => onchange(choice.value)}
        />
        <span class="min-w-0">
          <span class="block text-[13px] font-medium">{choice.label}</span>
          <span id={id} class="mt-0.5 block text-[12px] text-muted">
            {#if choice.value === 'schedule' && !nextStart}
              No nightly run scheduled. It waits in the queue until you press Run now. <a class="text-accent hover:underline" href="#settings">Set a schedule</a>
            {:else}{choice.explanation}{/if}
          </span>
        </span>
      </label>
    {/each}
  </fieldset>
</section>
