<script lang="ts">
  import { hasNextRun, noRunReason, willRun, type NextRun } from '../../../lib/runs/nightly';
  import { nothingRuns } from '../drafts';
  import type { RunChoice } from './form';

  export let value: RunChoice | '';
  export let next: NextRun;
  export let activeRun = '';
  // takenByName: a start takes the chosen file by its name, so it cannot be a draft.
  export let takenByName = false;
  // draftPlace says where a draft is kept, when that is not obvious.
  export let draftPlace = '';
  export let onchange: (choice: RunChoice) => void;

  $: noRun = noRunReason(next);
  $: choices = [
    {
      value: 'immediate' as const,
      label: 'Run now',
      explanation: activeRun ? `Starts as soon as run ${activeRun} finishes.` : 'Starts now as its own run.',
      disabled: false
    },
    {
      value: 'schedule' as const,
      label: 'Add to the next scheduled run',
      explanation: hasNextRun(next) ? `${willRun(next)}.` : noRun || 'The next run could not be read. NightAgent tries again in a few seconds.',
      disabled: !hasNextRun(next)
    },
    {
      value: 'draft' as const,
      label: 'Keep it as a draft',
      explanation: !takenByName ? `${nothingRuns()} ${draftPlace}`
        : noRun ? 'Files here run by their names. This one waits because no run is scheduled.'
          : 'Files here run by their names, so the next run takes it anyway.',
      disabled: takenByName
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
      <div class="relative flex items-start gap-3 px-4 py-3">
        <input
          id={`${id}-input`}
          class="field-radio relative z-10 mt-0.5 disabled:opacity-50"
          type="radio"
          name="run-choice"
          value={choice.value}
          checked={value === choice.value}
          disabled={choice.disabled}
          aria-describedby={id}
          on:change={() => onchange(choice.value)}
        />
        <span class="min-w-0">
          <label class={`block text-[13px] font-medium after:absolute after:inset-0 ${choice.disabled ? 'cursor-not-allowed text-muted' : 'cursor-pointer'}`} for={`${id}-input`}>{choice.label}</label>
          <span id={id} class="mt-0.5 block text-[12px] text-muted">
            {choice.explanation}
            {#if choice.value === 'schedule' && choice.disabled}<a class="relative z-10 text-accent hover:underline" href="#settings">Open schedule</a>{/if}
          </span>
        </span>
      </div>
    {/each}
  </fieldset>
</section>
