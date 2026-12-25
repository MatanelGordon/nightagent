<script lang="ts">
  // Queued prompts that no start will take, and what can be done about it. The slot holds an action of the page.
  import { resolveLoadsOnDestroy } from '../notices';
  import { startNow, startProblem, type StartState } from '../runs';
  import StartReason from '../runs/StartReason.svelte';
  import type { Run } from '../timeline/run-data';
  import Button from '../ui/Button.svelte';
  import Icon from '../ui/Icon.svelte';
  import { moveToDrafts, QueueClientError, type QueueState } from './index';

  export let queue: QueueState | null;
  export let count: number;
  export let reason: string;
  export let start: StartState | undefined;
  export let onstarted: (run: Run) => void | Promise<void>;
  export let onmoved: () => void | Promise<void>;

  const pageActive = resolveLoadsOnDestroy();
  let busy = false;
  let error = '';

  async function act<T>(action: () => Promise<T>, problem: (caught: unknown) => string, done: (result: T) => void | Promise<void>) {
    busy = true;
    error = '';
    try {
      let result: T;
      try { result = await action(); }
      catch (caught) { error = problem(caught); return; }
      if (pageActive()) await done(result);
    } finally { busy = false; }
  }
  const run = () => act(() => startNow(), (caught) => startProblem(caught).text, onstarted);
  const move = (from: QueueState) => act(() => moveToDrafts(from), moveProblem, () => onmoved());
  function moveProblem(caught: unknown) {
    return caught instanceof QueueClientError && caught.code ? caught.message : 'The prompts could not be moved. Try again or check the Logs page.';
  }
</script>

<p class="font-semibold">{count === 1 ? '1 prompt is waiting and nothing will run it' : `${count} prompts are waiting and nothing will run them`}</p>
<p class="mt-1 text-muted">{reason}</p>
{#if error}<p class="mt-3 rounded-panel border border-bad/40 bg-bad/10 p-3 text-bad" role="alert">{error}</p>{/if}
<div class="mt-3 flex flex-wrap items-center gap-2">
  <Button label="Run now" variant="primary" disabled={busy || start?.ok === false} onclick={run}><Icon name="play" /></Button>
  <slot />
  <Button label="Move to drafts" disabled={busy || !queue} onclick={() => queue && move(queue)} />
  <StartReason state={start} />
</div>
