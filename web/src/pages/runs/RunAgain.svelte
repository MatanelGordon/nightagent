<script lang="ts">
  import { runsHash } from '../../lib/router';
  import type { Run } from '../../lib/timeline/run-data';
  import Menu from '../../lib/ui/Menu.svelte';
  import { chooseRunTiming, historyRemovedReason, runAgainHash } from '../run/presentation';

  // Run again for one run: on its page and in its row of the Runs list.
  export let run: Run;
  // In a table row the words under the button would make every row higher.
  export let hint = true;

  $: removed = !!historyRemovedReason(run);
  $: failedAndSkipped = run.steps.filter((step) => ['failed', 'skipped', 'not_started'].includes(step.status));
  $: items = [
    { value: 'all', label: 'All prompts', disabled: removed || !run.steps.length },
    { value: 'failed', label: 'Failed and skipped', disabled: removed || !failedAndSkipped.length },
    { value: 'choose', label: 'Choose…', disabled: removed }
  ];

  function select(choice: string) {
    window.location.hash = choice === 'choose'
      ? runsHash({ view: 'prompts', in: run.id })
      : runAgainHash(run, choice === 'failed' ? failedAndSkipped : run.steps);
  }
</script>

<Menu label="Run again" hint={hint ? chooseRunTiming : ''} {items} onselect={select} />
