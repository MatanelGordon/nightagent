<script lang="ts">
  // The When of a schedule in a card and in the table. It shows what describeWhen found.
  import Icon from '../../../lib/ui/Icon.svelte';
  import DayStrip from './DayStrip.svelte';
  import type { WhenView } from './describe';

  export let view: WhenView;
  // The id of the error, so that the switch and the link of the schedule can be described by it.
  export let errorId = '';
  // In a table the sentence of a day line is only for a screen reader: the letters and the time show it.
  export let compact = false;
  // The name of the zone: beside the offset on a card, whose link covers every title, and the title of the offset in a table.
  export let zone = '';

  const letters = ['S', 'M', 'T', 'W', 'T', 'F', 'S'];
  $: dayLine = (view.kind === 'daily' || view.kind === 'weekly') && !!view.days;
  $: sentenceShown = view.sentence && !(dayLine && compact);
</script>

<div class="min-w-0 max-w-full text-sm" data-when={view.kind}>
  {#if view.sentence}<p class={sentenceShown ? 'break-words text-muted' : 'sr-only'}>{view.sentence}</p>{/if}
  {#if dayLine && view.days}
    <p class="flex items-center gap-2" aria-hidden="true">
      <span class="flex gap-0.5">{#each letters as letter, index}<span class={`grid size-5 place-items-center rounded-ctl text-xs ${view.days[index] ? 'bg-accent/16 font-bold text-accent' : 'font-normal text-faint'}`} data-on={view.days[index]}>{letter}</span>{/each}</span>
      {#if view.time}<span class="font-mono text-xs">{view.time}</span>{/if}
    </p>
  {:else if view.kind === 'interval' && (view.strip?.length || view.dense)}
    <div class="mt-1"><DayStrip marks={view.strip ?? []} dense={view.dense} /></div>
  {:else if view.kind === 'cron' && view.code}
    <code class="mt-1 block max-w-full break-all rounded-ctl bg-ink-800 px-1.5 py-0.5 font-mono text-xs">{view.code}</code>
  {:else if view.kind === 'script'}
    <code class="mt-1 block font-mono text-xs">next.js</code>
  {:else if view.kind === 'unknown' && !view.sentence}<span class="text-faint">—</span>
  {/if}
  {#if view.offset}<span class="mt-1 inline-block max-w-full break-words rounded-ctl border border-line px-1.5 text-xs text-muted" title={zone || undefined}>{compact || !zone ? view.offset : `${zone} · ${view.offset}`}</span>{/if}
  {#if view.error}
    <p id={errorId || undefined} class="mt-1 flex items-start gap-1.5 rounded-ctl border border-bad/60 px-2 py-1 text-xs text-fg [overflow-wrap:anywhere]"><span class="mt-px flex-none text-bad"><Icon name="warn" /></span><span><span class="sr-only">Problem:</span>{" "}{view.error}</span></p>
  {/if}
</div>
