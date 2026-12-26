<script lang="ts">
  import { changeNotes, hasError, nameOf } from './folder-utils';
  import type { FoldersView } from './types';

  export let view: FoldersView;
  // The draft changed since, and its plan is on the way.
  export let checking = false;

  $: own = view.changes.filter((change) => !change.follows);
  $: along = view.changes.filter((change) => change.follows);
  $: made = along.filter((change) => change.creates).length;
  $: bad = view.folders.filter((report) => hasError(report) && view.changes.some((change) => change.key === report.key));
  $: moved = own.find((change) => change.key === 'share') ?? own.find((change) => change.key === 'results');
  // Also when an earlier save, which waits for the restart, moved it.
  $: resultsMove = !!view.folders.find((report) => report.key === 'results')?.in_use;
  $: names = bad.map((report) => nameOf(report.key)).join(', ');
</script>

<h3 id="folders-plan" tabindex="-1" class="mt-8 scroll-mt-20 text-[15px] font-semibold outline-none">What Save does</h3>
<section class={`panel mt-3 px-4 py-1 ${checking ? 'opacity-50' : ''}`} aria-labelledby="folders-plan" aria-busy={checking}>
  <ul class="divide-y divide-line/60">
    {#each own as change (change.key)}<li class="py-3"><p class="font-semibold">{nameOf(change.key)}</p>
      <p class="mt-1 font-mono text-[12.5px] [overflow-wrap:anywhere]"><span class="text-faint">{change.from || 'No folder'}</span><br><span aria-hidden="true">→</span><span class="sr-only">to</span>{' '}{change.to || 'No folder'}</p>
      {#each changeNotes(change, resultsMove) as note}<p class="help mt-1">{note}</p>{/each}</li>{/each}
    {#if along.length}<li class="py-3"><p class="font-semibold">The folders inside it</p><p class="help mt-1">{along.map((change) => nameOf(change.key)).join(', ')} {along.length === 1 ? 'is' : 'are'} then in the new Data folder.{made ? ` Save creates ${made === 1 ? 'the one that is' : `the ${made} that are`} missing.` : ''}</p></li>{/if}
  </ul>
  {#if moved}<p class="mb-3 rounded-ctl border border-warn/40 bg-warn/10 px-3 py-2 text-[12px] text-warn">NightAgent does not move files. {moved.key === 'share' ? 'Runs, schedules and history stay in the old Data folder' : 'Runs, the queue and the list of past prompts stay in the old Results folder'} and no longer show here. To keep them, stop NightAgent, copy the folder, then start it again.</p>{/if}
  {#if view.problem}<p class="mb-3 rounded-ctl border border-bad/40 bg-bad/10 px-3 py-2 text-[12px] text-bad">{view.problem}</p>{/if}
  {#if bad.length}<p class="mb-3 rounded-ctl border border-bad/40 bg-bad/10 px-3 py-2 text-[12px] text-bad">Save is off until this is solved: {names}.</p>
  {:else if own.some((change) => change.key !== 'context')}<p class="help pb-3">New paths are used after a restart{#if view.restart}: <code class="break-all rounded-tight bg-ink-950 px-1.5 py-0.5 font-mono text-fg">{view.restart}</code>{:else}.{/if}</p>{/if}
</section>
