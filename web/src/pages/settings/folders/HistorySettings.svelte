<script lang="ts">
  import { bytes } from '../../prompts/history/format';
  import type { HistoryStorage } from './types';

  export let days: unknown;
  export let environment = '';
  export let storage: HistoryStorage | null = null;
  export let problem = '';
  export let ondays: (value: string) => void;

  $: usage = storage
    ? `Now: ${storage.partial ? 'more than ' : ''}${storage.prompts} ${storage.prompts === 1 ? 'prompt' : 'prompts'} from ${storage.runs} ${storage.runs === 1 ? 'run' : 'runs'}, ${bytes(storage.bytes)}.`
    : '';
</script>

<h3 id="folders-history" class="mt-8 scroll-mt-20 text-[15px] font-semibold">History</h3>
<p class="mt-0.5 text-[13px] text-muted">An exact copy of every prompt that ran, so you can run it again or put it back in the inbox.</p>
<section class="panel mt-3" aria-labelledby="folders-history">
  <div class="px-4 py-3" role="radiogroup" aria-labelledby="history-target"><p id="history-target" class="label mb-1">Where past prompts are kept</p>
    <label class="flex min-h-8 items-center gap-2.5"><input type="radio" name="history-target" value="folder" checked><span class="font-medium">On this machine</span></label>
    <label class="flex min-h-8 items-start gap-2.5 text-faint"><input class="mt-0.5" type="radio" name="history-target" value="bucket" disabled><span><span class="font-medium">In a bucket (S3 or MinIO)</span><span class="help block">Not available yet.</span></span></label>
  </div>
  <div class="border-t border-line/60 px-4 py-3"><slot /></div>
  <div class="border-t border-line/60 px-4 py-3">
    <label class="label" for="setting-history-keep_days">How long</label>
    <div class="mt-1 flex items-center gap-2"><input id="setting-history-keep_days" data-key="history.keep_days" class="input !w-[88px] flex-none font-mono" type="number" min="0" max="3650" value={days} readonly={!!environment} aria-readonly={!!environment} aria-invalid={problem ? 'true' : undefined} aria-describedby="history-days-help" on:input={(event) => ondays(event.currentTarget.value)}><span id="history-days-help" class="text-[13px] text-muted">days after the run ends. 0 keeps them forever.</span></div>
    {#if problem}<p class="mt-1 break-words text-[12px] text-bad" role="alert">{problem}</p>{/if}
    {#if environment}<p class="help mt-1">Set by <span class="font-mono">{environment}</span>. Change it where NightAgent’s environment is set.</p>{/if}
    <p class="mt-2 text-[13px] text-muted">Then the copy of the prompt is removed. Answers and reports stay.</p>
    {#if usage}<p class="help mt-1">{usage}</p>{/if}
  </div>
</section>
