<script lang="ts">
  import { keepsAnswers } from '../../lib/queue';
  import type { Source } from '../../lib/sources';
  import Dialog from '../../lib/ui/Dialog.svelte';
  import QueuedNames from './QueuedNames.svelte';
  import { plural } from './source-utils';

  export let source: Source;
  // queued is null when the queue could not be read.
  export let queued: string[] | null;
  // note says what changed elsewhere since the question was asked before.
  export let note = '';
  export let onclose: () => void;
  export let onconfirm: () => void;

  $: copies = source.status.copies_waiting;
  $: gaveUp = source.status.copies_failed ?? 0;
</script>

<Dialog title={`Switch off ${source.name}?`} {onclose}>
  {#if note}<p class="mt-3 break-words rounded-panel border border-bad/40 bg-bad/10 p-3 text-bad" role="alert">{note}</p>{/if}
  <p class="mt-2 text-muted">Its files are no longer listed or taken. Nothing there is deleted.</p>
  {#if queued === null}<p class="mt-3 text-warn">The queue could not be read. Prompts of this source that are in it, if any, still run.</p>
  {:else if queued.length}<p class="mt-3 font-semibold">In the queue from it; they still run</p><QueuedNames names={queued} />{/if}
  <p class="mt-3 text-muted">{keepsAnswers(source) ? 'Answers are held in NightAgent and copied back when it is on again.' : 'Its answers stay in NightAgent, as always.'}{#if copies}{' '}{plural(copies, 'answer')} {copies === 1 ? 'waits' : 'wait'} now.{/if}{#if source.status.publishing}{' '}A copy that is running now can finish.{/if}{#if gaveUp}{' '}{plural(gaveUp, 'answer')} that NightAgent stopped trying to copy {gaveUp === 1 ? 'is' : 'are'} not copied by themselves: switch it on, then use Copy now on {gaveUp === 1 ? 'it' : 'each'}.{/if}</p>
  <svelte:fragment slot="actions"><button type="button" class="btn" data-autofocus on:click={onclose}>Keep it on</button><button type="button" class="btn-primary" on:click={onconfirm}>Switch off</button></svelte:fragment>
</Dialog>
