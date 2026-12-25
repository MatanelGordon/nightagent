<script lang="ts">
  import { notify, resolve, resolveLoadsOnDestroy } from '../notices';
  import Button from '../ui/Button.svelte';
  import Icon from '../ui/Icon.svelte';
  import type { Run } from '../timeline/run-data';
  import { startNow, startProblem, type Fetcher, type StartState } from './index';
  import StartReason from './StartReason.svelte';

  export let state: StartState | undefined = undefined;
  export let fetcher: Fetcher | undefined = undefined;
  export let variant: 'primary' | 'outline' = 'primary';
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
<Button label="Run now" {variant} disabled={busy || state?.ok === false} onclick={start}><Icon name="play" /></Button>
