<script lang="ts">
  import { nothingRuns } from '../drafts';

  export let number = 3;
  export let sentence: string;
  export let ready = false;
  export let outside = false;
  export let noHours = false;
  export let runNowHint = '';
  export let draftReason = '';
  export let draftPlace = '';
  export let timing: 'draft' | 'immediate' | '' = '';
  export let addLabel: string;
  export let valid = false;
</script>

<section class="panel mt-4" aria-labelledby="add-when">
  <header class="flex items-center gap-2 border-b border-line px-4 py-3">
    <span class="grid size-5 place-items-center rounded-full bg-ink-700 font-mono text-xs">{number}</span>
    <h3 id="add-when" class="text-sm font-semibold">When it runs</h3>
  </header>
  <div role="radiogroup" aria-labelledby="add-when" class="space-y-3 px-4 py-3">
    {#if ready && outside}
      <div>
        <label class="flex min-h-11 items-center gap-2 tab:min-h-0"><input type="radio" name="prompt-timing" value="immediate" bind:group={timing} aria-describedby="run-now-hint" />Run now</label>
        <p id="run-now-hint" class="ml-6 text-xs text-muted">{runNowHint}</p>
      </div>
    {/if}
    <div>
      <label class="flex min-h-11 items-center gap-2 tab:min-h-0"><input type="radio" name="prompt-timing" value="" bind:group={timing} disabled={!ready || !valid} aria-describedby="add-start-hint" />{addLabel}</label>
      <p id="add-start-hint" class="ml-6 text-sm" class:text-muted={!ready} class:text-warn={noHours} role="status" aria-label="When it starts">{sentence}{#if noHours}{' '}<a class="text-link hover:underline" href="#settings">Open settings</a>{/if}</p>
    </div>
    <div>
      <label class="flex min-h-11 items-center gap-2 tab:min-h-0"><input type="radio" name="prompt-timing" value="draft" bind:group={timing} disabled={!ready || !!draftReason} aria-describedby="draft-hint" />Save draft</label>
      <p id="draft-hint" class="ml-6 text-xs text-muted">{draftReason || [nothingRuns(), draftPlace].filter(Boolean).join(' ')}</p>
    </div>
  </div>
</section>
