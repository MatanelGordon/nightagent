<script lang="ts">
  // When the prompt starts once it is added, in the one sentence NightAgent gives, and the two things a person
  // can do in place of adding it: start it now, outside the working hours, or keep it as a draft.
  import Icon from '../../../lib/ui/Icon.svelte';
  import { nothingRuns } from '../drafts';

  export let sentence: string;
  // ready: a file is chosen. outside: it would not start by itself right away, so Run now changes something
  // and is possible.
  export let ready = false;
  export let outside = false;
  // noHours: nothing starts it because no weekday is chosen.
  export let noHours = false;
  export let runNowHint = '';
  export let draftReason = '';
  // draftPlace says where a draft is kept, when that is not obvious.
  export let draftPlace = '';
  export let onrun: () => void;
  export let ondraft: () => void;
</script>

<section class="panel mt-4 max-tab:[&_button]:min-h-11" aria-labelledby="add-when">
  <header class="flex items-center gap-2 border-b border-line px-4 py-3">
    <span class="grid size-5 place-items-center rounded-full bg-ink-700 font-mono text-[11px]">3</span>
    <h3 id="add-when" class="text-[13px] font-semibold">When it runs</h3>
  </header>
  <div class="flex flex-col gap-3 px-4 py-3 tab:flex-row tab:items-start">
    <p class="min-w-0 flex-1 text-[13px]" class:text-muted={!ready} class:text-warn={noHours} role="status" aria-label="When it starts">{sentence}{#if noHours}{' '}<a class="text-accent hover:underline" href="#settings">Open settings</a>{/if}</p>
    {#if ready && outside}
      <div class="flex flex-col gap-1 tab:items-end">
        <button type="button" class="btn" aria-describedby="run-now-hint" on:click={onrun}><Icon name="play" />Run now instead</button>
        <p id="run-now-hint" class="text-[12px] text-muted tab:text-right">{runNowHint}</p>
      </div>
    {/if}
  </div>
  <div class="flex flex-col gap-1 border-t border-line/60 px-4 py-2 tab:flex-row tab:items-center tab:gap-3">
    <button type="button" class="btn-quiet -ml-2.5 self-start" disabled={!ready || !!draftReason} aria-describedby="draft-hint" on:click={ondraft}>Keep as a draft</button>
    <p id="draft-hint" class="min-w-0 text-[12px] text-muted">{draftReason || [nothingRuns(), draftPlace].filter(Boolean).join(' ')}</p>
  </div>
</section>
