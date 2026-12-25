<script lang="ts">
  import { notify, resolve, resolveLoadsOnDestroy } from '../notices';
  import Icon from '../ui/Icon.svelte';
  import type { Run } from '../timeline/run-data';
  import { startNow, startProblem, type Fetcher, type StartState } from './index';
  import StartReason from './StartReason.svelte';

  export let state: StartState | undefined = undefined;
  export let fetcher: Fetcher | undefined = undefined;
  export let variant: 'primary' | 'outline' = 'primary';
  // name is the accessible name where the two words on the button say too little.
  export let name = '';
  export let onstarted: (run: Run) => void | Promise<void> = () => undefined;

  const pageActive = resolveLoadsOnDestroy();
  let busy = false;

  async function start() {
    busy = true;
    try {
      let run: Run;
      try { run = await startNow(fetcher); }
      catch (caught) {
        notify({ tone: 'error', text: startProblem(caught).text, key: 'start-run' });
        return;
      }
      resolve('start-run');
      if (pageActive()) await onstarted(run);
    } finally { busy = false; }
  }
</script>

<StartReason {state} />
<button type="button" class={variant === 'primary' ? 'btn-primary' : 'btn'} aria-label={name || undefined} disabled={busy || state?.ok === false} on:click={start}><Icon name="play" />Run now</button>
