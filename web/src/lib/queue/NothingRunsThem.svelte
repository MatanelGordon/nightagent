<script lang="ts">
  // Queued prompts that nothing will run: why, and what can be done about it. The slot is the page's own action.
  // What fails is said right here: a dialog covers the notices at the edge of the page.
  import { plural } from '../format';
  import { actionErrorDetail, resolveLoadsOnDestroy } from '../notices';
  import type { StartState } from '../runs';
  import RunNow from '../runs/RunNow.svelte';
  import type { Run } from '../timeline/run-data';
  import { moveToDrafts, QueueClientError, type QueueState } from './index';

  export let queue: QueueState;
  export let reason: string;
  export let start: StartState | undefined;
  export let onstarted: (run: Run) => void | Promise<void>;
  export let onmoved: () => void | Promise<void>;

  const pageActive = resolveLoadsOnDestroy();
  let asking = false;
  let moving = false;
  let error = '';

  $: prompts = plural(queue.entries.length, 'prompt');
  $: single = queue.entries.length === 1;
  $: originals = queue.entries.flatMap(({ file, source, detached }) =>
    file && !detached ? [source ? `${source}/${file}` : file] : []);

  function problem(caught: unknown) {
    if (caught instanceof QueueClientError && caught.code === 'queue_changed') return 'Nothing was moved: the queue changed meanwhile. Look at it and try again.';
    return `Nothing was moved. ${actionErrorDetail(caught) ?? 'Try again or check the Logs page.'}`;
  }

  function ask(open: boolean) {
    asking = open;
    error = '';
  }

  async function move() {
    moving = true;
    error = '';
    try {
      try { await moveToDrafts(queue); }
      catch (caught) { error = problem(caught); return; }
      asking = false;
      if (pageActive()) await onmoved();
    } finally { moving = false; }
  }
</script>

<div class="max-tab:[&_.btn]:min-h-11 max-tab:[&_.btn-primary]:min-h-11">
  <p>{prompts} {single ? 'is' : 'are'} waiting and nothing will run {single ? 'it' : 'them'}. {reason}</p>
  <div class="mt-3 flex flex-wrap items-center gap-2">
    <RunNow state={start} onstarted={(run) => { error = ''; return onstarted(run); }} onproblem={(text) => error = text} />
    <slot />
    <button type="button" class="btn" disabled={moving} on:click={() => single && !originals.length ? move() : ask(true)}>Move to drafts</button>
  </div>
  {#if asking}
    <div class="float mt-4 p-4 text-fg" role="alertdialog" aria-label="Move queued prompts to drafts">
      <h3 class="font-semibold">Move {prompts} to drafts?</h3>
      {#if !single}<p class="mt-2 text-muted">The order between prompts is lost.</p>{/if}
      {#if originals.length}
        <p class="mt-2 text-muted">Unchanged files keep their names in their sources. Those that match the source’s schedule still run by name.</p>
        <ul class="mt-2 font-mono text-[12px] [overflow-wrap:anywhere]">{#each originals as file}<li>{file}</li>{/each}</ul>
      {/if}
      <div class="mt-4 flex flex-wrap justify-end gap-2"><button type="button" class="btn" disabled={moving} on:click={() => ask(false)}>Keep queued</button><button type="button" class="btn-primary" disabled={moving} on:click={move}>Move prompts</button></div>
    </div>
  {/if}
  {#if error}<p class="mt-3 text-bad" role="alert">{error}</p>{/if}
</div>
